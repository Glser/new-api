package perfmetrics

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/google/uuid"
)

type groupSecondKey struct {
	group  string
	second int64
}

var groupRateWriter = uuid.NewString()
var groupRateMu sync.Mutex
var pendingGroupRates = make(map[groupSecondKey]model.GroupPerfSecond)
var groupFlushMu sync.Mutex

func recordGroupRate(sample Sample) {
	groupRateMu.Lock()
	defer groupRateMu.Unlock()
	key := groupSecondKey{sample.Group, time.Now().Unix()}
	row := pendingGroupRates[key]
	row.RequestCount++
	if sample.Success {
		row.SuccessCount++
		if sample.CacheReadTokens > 0 && sample.CacheReadTokens <= sample.InputTokens {
			row.HitInputTokens += sample.InputTokens
			row.CacheReadTokens += sample.CacheReadTokens
		}
	}
	// Speed is kept apart from success, the way the model square keeps it: a
	// request counts towards tokens per second when it produced tokens, and
	// towards the first-token time when it reported one, whether or not it
	// then ended well.
	if sample.OutputTokens > 0 && sample.GenerationMs >= SpeedFloorMs {
		row.OutputTokens += sample.OutputTokens
		row.GenerationMs += sample.GenerationMs
	}
	if sample.HasTtft && sample.TtftMs >= 0 {
		row.TtftSumMs += sample.TtftMs
		row.TtftCount++
	}
	pendingGroupRates[key] = row
}

// FlushGroupRates saves absolute snapshots. Subtracting nothing until a successful
// write also lets a concurrent sample for the same second be included next time.
func FlushGroupRates() {
	groupFlushMu.Lock()
	defer groupFlushMu.Unlock()
	now := time.Now().Unix()
	groupRateMu.Lock()
	rows := make([]model.GroupPerfSecond, 0, len(pendingGroupRates))
	for key, row := range pendingGroupRates {
		row.Group = key.group
		row.BucketTs = key.second
		row.Writer = groupRateWriter
		rows = append(rows, row)
	}
	groupRateMu.Unlock()
	if len(rows) == 0 {
		return
	}
	if err := model.SaveGroupPerfSeconds(rows); err != nil {
		common.SysError(common.LogText("failed to flush group rates: %s", err.Error()))
		return
	}
	groupRateMu.Lock()
	defer groupRateMu.Unlock()
	for _, row := range rows {
		key := groupSecondKey{row.Group, row.BucketTs}
		if row.BucketTs < now && pendingGroupRates[key].RequestCount == row.RequestCount {
			delete(pendingGroupRates, key)
		}
	}
}

func flushGroupRatesLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastCleanup := time.Time{}
	for now := range ticker.C {
		FlushGroupRates()
		if now.Sub(lastCleanup) >= 5*time.Minute {
			lastCleanup = now
			groups, err := model.GroupPerfGroups()
			if err != nil {
				common.SysError(common.LogText("failed to list groups for the slice cleanup: %s", err.Error()))
				continue
			}
			if _, err := model.PruneGroupPerfSlices(groups, GroupRateSliceSeconds, GroupRateSliceCount); err != nil {
				common.SysError(common.LogText("failed to prune group slices: %s", err.Error()))
			}
		}
	}
}

type GroupRates struct {
	Availability *float64
	CacheHitRate *float64
}

func QueryGroupRates(groups []string) (map[string]GroupRates, error) {
	return queryGroupRatesAt(groups, time.Now())
}

func queryGroupRatesAt(groups []string, now time.Time) (map[string]GroupRates, error) {
	rows, err := model.GetGroupPerfTotals(groups, now.Add(-time.Hour).Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	rates := make(map[string]GroupRates, len(rows))
	for _, row := range rows {
		var rate GroupRates
		if row.RequestCount > 0 {
			value := float64(row.SuccessCount) * 100 / float64(row.RequestCount)
			rate.Availability = &value
		}
		if row.HitInputTokens > 0 {
			value := float64(row.CacheReadTokens) * 100 / float64(row.HitInputTokens)
			rate.CacheHitRate = &value
		}
		rates[row.Group] = rate
	}
	return rates, nil
}

// How many slices the channel status strip is drawn in, and how long each
// one is. Eighteen of five minutes make the ninety minutes the strip shows.
const (
	GroupRateSliceSeconds int64 = 300
	GroupRateSliceCount         = 18
)

// SpeedFloorMs is how long a request has to generate for its speed to be
// measured. A request whose whole answer arrived within a few hundred
// milliseconds of its first token reads as thousands of tokens a second,
// whatever the model: the time is too short to divide by, and the answer
// often came in one piece after a long wait. Such a request still counts
// towards availability, cache and first-token time; only its speed is left
// out.
const SpeedFloorMs int64 = 500

// GroupFigures are the four figures a channel's status is read from. Each one
// is nil when nothing in its window could measure it: no request, no cache
// read, no tokens, or no reported first-token time.
type GroupFigures struct {
	// Availability is successful requests as a share of all requests, in percent.
	Availability *float64 `json:"availability"`
	// CacheHitRate is cached tokens as a share of the input tokens of the
	// requests that read a cache, in percent.
	CacheHitRate *float64 `json:"cache_hit_rate"`
	// TokensPerSecond is output tokens per second of generation.
	TokensPerSecond *float64 `json:"tokens_per_second"`
	// FirstTokenMs is the mean time to the first token of a streamed answer.
	FirstTokenMs *float64 `json:"first_token_ms"`
	// Requests is how many requests ended in the window; it is what tells a
	// thin slice from an idle one.
	Requests int64 `json:"requests"`
}

// GroupRateSlice is one slice of the hour: where it starts, and its figures.
type GroupRateSlice struct {
	StartTs int64 `json:"start_ts"`
	GroupFigures
}

// groupFiguresOf works the figures out of sums. The slices of the strip and
// the whole hour both come through here, so they cannot drift apart.
func groupFiguresOf(requests, successes, hitInputTokens, cacheReadTokens, outputTokens, generationMs, ttftSumMs, ttftCount int64) GroupFigures {
	figures := GroupFigures{Requests: requests}
	if requests > 0 {
		value := float64(successes) * 100 / float64(requests)
		figures.Availability = &value
	}
	if hitInputTokens > 0 {
		value := float64(cacheReadTokens) * 100 / float64(hitInputTokens)
		figures.CacheHitRate = &value
	}
	if outputTokens > 0 && generationMs > 0 {
		value := float64(outputTokens) / (float64(generationMs) / 1000)
		figures.TokensPerSecond = &value
	}
	if ttftCount > 0 {
		value := float64(ttftSumMs) / float64(ttftCount)
		figures.FirstTokenMs = &value
	}
	return figures
}

// QueryGroupRateSlices returns, for each group asked for, the strip's slices
// and the figures of the strip as a whole. A slice is one of the group's
// newest GroupRateSliceCount five-minute slices that hold a request, oldest
// first. A slice with no request is not there and does not count, so a group
// that has been quiet keeps the slices it had and the strip does not move on
// to an empty one: a gap of hours simply does not appear. A group that has
// never had a request has no slices. The whole is worked out from the sums of
// the same rows, so it rests on the same seconds as the slices.
func QueryGroupRateSlices(groups []string) (map[string][]GroupRateSlice, map[string]GroupFigures, error) {
	// A group is read once, however many of its targets are on the board: the
	// caller names a group for each of its targets, and a slice is the
	// group's, not the target's.
	distinct := make([]string, 0, len(groups))
	named := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		if _, ok := named[group]; ok {
			continue
		}
		named[group] = struct{}{}
		distinct = append(distinct, group)
	}
	rows, err := model.GetLatestGroupPerfSlices(distinct, GroupRateSliceSeconds, GroupRateSliceCount)
	if err != nil {
		return nil, nil, err
	}
	slicesByGroup := make(map[string][]GroupRateSlice, len(distinct))
	sumsByGroup := make(map[string]model.GroupPerfSlice, len(distinct))
	for _, group := range distinct {
		slicesByGroup[group] = []GroupRateSlice{}
		sumsByGroup[group] = model.GroupPerfSlice{Group: group}
	}
	for _, row := range rows {
		if _, ok := sumsByGroup[row.Group]; !ok {
			continue
		}
		slicesByGroup[row.Group] = append(slicesByGroup[row.Group], GroupRateSlice{
			StartTs: row.SliceStart,
			GroupFigures: groupFiguresOf(
				row.RequestCount, row.SuccessCount, row.HitInputTokens, row.CacheReadTokens,
				row.OutputTokens, row.GenerationMs, row.TtftSumMs, row.TtftCount,
			),
		})
		sums := sumsByGroup[row.Group]
		sums.RequestCount += row.RequestCount
		sums.SuccessCount += row.SuccessCount
		sums.HitInputTokens += row.HitInputTokens
		sums.CacheReadTokens += row.CacheReadTokens
		sums.OutputTokens += row.OutputTokens
		sums.GenerationMs += row.GenerationMs
		sums.TtftSumMs += row.TtftSumMs
		sums.TtftCount += row.TtftCount
		sumsByGroup[row.Group] = sums
	}
	wholeByGroup := make(map[string]GroupFigures, len(groups))
	for group, sums := range sumsByGroup {
		wholeByGroup[group] = groupFiguresOf(
			sums.RequestCount, sums.SuccessCount, sums.HitInputTokens, sums.CacheReadTokens,
			sums.OutputTokens, sums.GenerationMs, sums.TtftSumMs, sums.TtftCount,
		)
	}
	return slicesByGroup, wholeByGroup, nil
}
