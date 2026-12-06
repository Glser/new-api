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
		if key.second <= now-3600 {
			delete(pendingGroupRates, key)
			continue
		}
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
			if err := model.DB.Where("bucket_ts <= ?", now.Unix()-3600).Delete(&model.GroupPerfSecond{}).Error; err != nil {
				common.SysError(common.LogText("failed to expire group rates: %s", err.Error()))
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
