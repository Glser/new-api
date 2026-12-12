package model

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PerfMetric stores aggregated relay performance metrics for the model square.
type PerfMetric struct {
	Id              int    `json:"id" gorm:"primaryKey"`
	ModelName       string `json:"model_name" gorm:"size:128;uniqueIndex:idx_perf_model_group_bucket,priority:1"`
	Group           string `json:"group" gorm:"column:group;size:64;uniqueIndex:idx_perf_model_group_bucket,priority:2"`
	BucketTs        int64  `json:"bucket_ts" gorm:"uniqueIndex:idx_perf_model_group_bucket,priority:3;index:idx_perf_bucket_ts"`
	RequestCount    int64  `json:"-" gorm:"default:0"`
	SuccessCount    int64  `json:"-" gorm:"default:0"`
	TotalLatencyMs  int64  `json:"-" gorm:"default:0"`
	TtftSumMs       int64  `json:"-" gorm:"default:0"`
	TtftCount       int64  `json:"-" gorm:"default:0"`
	InputTokens     int64  `json:"-" gorm:"default:0"`
	CacheReadTokens int64  `json:"-" gorm:"default:0"`
	OutputTokens    int64  `json:"-" gorm:"default:0"`
	GenerationMs    int64  `json:"-" gorm:"default:0"`
}

func (PerfMetric) TableName() string {
	return "perf_metrics"
}

func UpsertPerfMetric(metric *PerfMetric) error {
	if metric == nil || metric.RequestCount == 0 {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "model_name"},
			{Name: "group"},
			{Name: "bucket_ts"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count":     gorm.Expr("perf_metrics.request_count + ?", metric.RequestCount),
			"success_count":     gorm.Expr("perf_metrics.success_count + ?", metric.SuccessCount),
			"total_latency_ms":  gorm.Expr("perf_metrics.total_latency_ms + ?", metric.TotalLatencyMs),
			"ttft_sum_ms":       gorm.Expr("perf_metrics.ttft_sum_ms + ?", metric.TtftSumMs),
			"ttft_count":        gorm.Expr("perf_metrics.ttft_count + ?", metric.TtftCount),
			"input_tokens":      gorm.Expr("perf_metrics.input_tokens + ?", metric.InputTokens),
			"cache_read_tokens": gorm.Expr("perf_metrics.cache_read_tokens + ?", metric.CacheReadTokens),
			"output_tokens":     gorm.Expr("perf_metrics.output_tokens + ?", metric.OutputTokens),
			"generation_ms":     gorm.Expr("perf_metrics.generation_ms + ?", metric.GenerationMs),
		}),
	}).Create(metric).Error
}

// GroupPerfSecond stores one process's channel-status counters for a group
// and completion second. Per-writer absolute totals make a flush retry idempotent.
type GroupPerfSecond struct {
	BucketTs        int64  `gorm:"primaryKey;autoIncrement:false"`
	Group           string `gorm:"primaryKey;size:64"`
	Writer          string `gorm:"primaryKey;size:36"`
	RequestCount    int64
	SuccessCount    int64
	HitInputTokens  int64
	CacheReadTokens int64
	// OutputTokens and GenerationMs are summed over the same requests, so
	// their quotient is the group's tokens per second over the second.
	OutputTokens int64
	GenerationMs int64
	// TtftSumMs and TtftCount are summed over the requests that reported a
	// first-token time, so their quotient is the mean first-token time.
	TtftSumMs int64
	TtftCount int64
}

func SaveGroupPerfSeconds(rows []GroupPerfSecond) error {
	if len(rows) == 0 {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "bucket_ts"}, {Name: "group"}, {Name: "writer"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"request_count", "success_count", "hit_input_tokens", "cache_read_tokens",
			"output_tokens", "generation_ms", "ttft_sum_ms", "ttft_count",
		}),
	}).CreateInBatches(rows, 100).Error
}

type GroupPerfTotals struct {
	Group           string
	RequestCount    int64
	SuccessCount    int64
	HitInputTokens  int64
	CacheReadTokens int64
}

func GetGroupPerfTotals(groups []string, startExclusive, endInclusive int64) ([]GroupPerfTotals, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	var rows []GroupPerfTotals
	groupColumn := clause.Column{Name: "group"}
	err := DB.Model(&GroupPerfSecond{}).
		Select("?, SUM(request_count) AS request_count, SUM(success_count) AS success_count, SUM(hit_input_tokens) AS hit_input_tokens, SUM(cache_read_tokens) AS cache_read_tokens", groupColumn).
		Where("? IN ? AND bucket_ts > ? AND bucket_ts <= ?", groupColumn, groups, startExclusive, endInclusive).
		Group("group").Scan(&rows).Error
	return rows, err
}

// GroupPerfSlice is one measured slice of a group: when the slice begins and
// the sums the four figures are worked out from.
type GroupPerfSlice struct {
	Group           string
	SliceStart      int64
	RequestCount    int64
	SuccessCount    int64
	HitInputTokens  int64
	CacheReadTokens int64
	OutputTokens    int64
	GenerationMs    int64
	TtftSumMs       int64
	TtftCount       int64
}

// sliceStartOf is the start of the slice a second lies in: the second taken
// down to the nearest multiple of the slice's length.
func sliceStartOf(sliceSeconds int64) clause.Expr {
	return clause.Expr{SQL: "(bucket_ts - (bucket_ts % ?))", Vars: []interface{}{sliceSeconds}}
}

// GetLatestGroupPerfSlices returns, for each group asked for, its newest
// `keep` slices that hold a request, oldest first. A slice is the whole of
// `sliceSeconds` from one multiple of it, so a slice always runs from one
// whole slice's start to the next. Slices with no request are not returned
// and do not count: a group that was quiet for a day shows the slices from
// before that day, and nothing in between. A group with no request ever has
// no rows.
//
// A group is read on its own, in two plain steps: the starts of its newest
// `keep` slices, then the sums of the slices that start then or later. There
// are a few groups on a board, and a grouped query cannot limit each group
// by itself without a query inside a query.
func GetLatestGroupPerfSlices(groups []string, sliceSeconds int64, keep int) ([]GroupPerfSlice, error) {
	var rows []GroupPerfSlice
	if len(groups) == 0 || sliceSeconds <= 0 || keep <= 0 {
		return rows, nil
	}
	groupColumn := clause.Column{Name: "group"}
	for _, group := range groups {
		// The starts of the group's newest `keep` slices that hold a row.
		// Grouping by the name the start is listed under is plain text, and
		// every database supported here accepts it.
		var starts []int64
		err := DB.Model(&GroupPerfSecond{}).
			Select("? AS slice_start", sliceStartOf(sliceSeconds)).
			Where("? = ?", groupColumn, group).
			Group("slice_start").
			Order("slice_start desc").
			Limit(keep).
			Pluck("slice_start", &starts).Error
		if err != nil {
			return nil, err
		}
		if len(starts) == 0 {
			continue
		}
		oldest := starts[len(starts)-1]
		// The sums of those slices. The group is known here, so it is not
		// read back: writing its column by hand would need each database's
		// own quoting.
		var sums []struct {
			SliceStart      int64
			RequestCount    int64
			SuccessCount    int64
			HitInputTokens  int64
			CacheReadTokens int64
			OutputTokens    int64
			GenerationMs    int64
			TtftSumMs       int64
			TtftCount       int64
		}
		err = DB.Model(&GroupPerfSecond{}).
			Select("? AS slice_start, "+
				"SUM(request_count) AS request_count, SUM(success_count) AS success_count, "+
				"SUM(hit_input_tokens) AS hit_input_tokens, SUM(cache_read_tokens) AS cache_read_tokens, "+
				"SUM(output_tokens) AS output_tokens, SUM(generation_ms) AS generation_ms, "+
				"SUM(ttft_sum_ms) AS ttft_sum_ms, SUM(ttft_count) AS ttft_count",
				sliceStartOf(sliceSeconds)).
			Group("slice_start").
			Where("? = ? AND bucket_ts >= ?", groupColumn, group, oldest).
			Order("slice_start asc").
			Find(&sums).Error
		if err != nil {
			return nil, err
		}
		for _, sum := range sums {
			rows = append(rows, GroupPerfSlice{
				Group: group, SliceStart: sum.SliceStart,
				RequestCount: sum.RequestCount, SuccessCount: sum.SuccessCount,
				HitInputTokens: sum.HitInputTokens, CacheReadTokens: sum.CacheReadTokens,
				OutputTokens: sum.OutputTokens, GenerationMs: sum.GenerationMs,
				TtftSumMs: sum.TtftSumMs, TtftCount: sum.TtftCount,
			})
		}
	}
	return rows, nil
}

// GroupPerfGroups lists every group that has a row, so that a cleanup can
// be run for each of them.
func GroupPerfGroups() ([]string, error) {
	var groups []string
	groupColumn := clause.Column{Name: "group"}
	err := DB.Model(&GroupPerfSecond{}).
		Distinct().
		Where("? IS NOT NULL AND ? <> ''", groupColumn, groupColumn).
		Order(clause.Column{Name: "group"}).
		Pluck("group", &groups).Error
	return groups, err
}

// PruneGroupPerfSlices is the cleanup that goes with GetLatestGroupPerfSlices.
// For each group asked for it removes every row that lies before the start of
// its `keep`-th newest slice, and leaves the rest. So a group keeps its newest
// `keep` slices however long ago they were, quiet stretches in between
// included, and loses an older one only when a newer one has taken its place.
// The slice that is under way counts towards the `keep` and is never removed,
// as it is the newest. A group with fewer than `keep` slices loses nothing.
// It returns how many rows were removed.
func PruneGroupPerfSlices(groups []string, sliceSeconds int64, keep int) (int64, error) {
	if len(groups) == 0 || sliceSeconds <= 0 || keep <= 0 {
		return 0, nil
	}
	groupColumn := clause.Column{Name: "group"}
	var removed int64
	for _, group := range groups {
		var starts []int64
		err := DB.Model(&GroupPerfSecond{}).
			Select("? AS slice_start", sliceStartOf(sliceSeconds)).
			Where("? = ?", groupColumn, group).
			Group("slice_start").
			Order("slice_start desc").
			Offset(keep-1).
			Limit(1).
			Pluck("slice_start", &starts).Error
		if err != nil {
			return removed, err
		}
		if len(starts) == 0 {
			continue
		}
		result := DB.Where("? = ? AND bucket_ts < ?", groupColumn, group, starts[0]).
			Delete(&GroupPerfSecond{})
		if result.Error != nil {
			return removed, result.Error
		}
		removed += result.RowsAffected
	}
	return removed, nil
}

// GroupPerfBucketTotals is what one slice of an hour holds for one group: the
// same sums as GroupPerfTotals, plus the ones the speed figures come from. A
// group with no request in the slice has no row.
type GroupPerfBucketTotals struct {
	Group           string
	BucketIndex     int
	RequestCount    int64
	SuccessCount    int64
	HitInputTokens  int64
	CacheReadTokens int64
	OutputTokens    int64
	GenerationMs    int64
	TtftSumMs       int64
	TtftCount       int64
}

// GetGroupPerfBucketTotals sums an hour for each group in bucketCount
// consecutive slices of bucketSeconds, the first starting at startTs. The
// window is [startTs, startTs + bucketCount*bucketSeconds): a second on a
// slice's start belongs to that slice, and a second on its end to the next,
// so the slices neither overlap nor leave a second out. A row is keyed by its
// slice's position from 0 (oldest) to bucketCount-1 (newest), so a caller
// lays the slices out without working out any time edge. A group with no
// request in a slice has no row.
func GetGroupPerfBucketTotals(groups []string, startTs int64, bucketSeconds int64, bucketCount int) ([]GroupPerfBucketTotals, error) {
	var rows []GroupPerfBucketTotals
	if len(groups) == 0 || bucketSeconds <= 0 || bucketCount <= 0 {
		return rows, nil
	}
	// The group column is passed as a column, so the database's own quoting
	// is used wherever this runs. The slices are grouped by the name the slice
	// number is listed under, which the databases supported here all accept.
	groupColumn := clause.Column{Name: "group"}
	err := DB.Model(&GroupPerfSecond{}).
		Select("?, (bucket_ts - ?) / ? AS bucket_index, "+
			"SUM(request_count) AS request_count, SUM(success_count) AS success_count, "+
			"SUM(hit_input_tokens) AS hit_input_tokens, SUM(cache_read_tokens) AS cache_read_tokens, "+
			"SUM(output_tokens) AS output_tokens, SUM(generation_ms) AS generation_ms, "+
			"SUM(ttft_sum_ms) AS ttft_sum_ms, SUM(ttft_count) AS ttft_count",
			groupColumn, startTs, bucketSeconds).
		Clauses(clause.GroupBy{Columns: []clause.Column{groupColumn, {Name: "bucket_index"}}}).
		Where("? IN ? AND bucket_ts >= ? AND bucket_ts < ?",
			groupColumn, groups, startTs, startTs+bucketSeconds*int64(bucketCount)).
		Find(&rows).Error
	return rows, err
}

func GetPerfMetrics(modelName string, group string, startTs int64, endTs int64) ([]PerfMetric, error) {
	var metrics []PerfMetric
	query := DB.Model(&PerfMetric{}).
		Where("model_name = ? AND bucket_ts >= ? AND bucket_ts <= ?", modelName, startTs, endTs)
	if group != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	err := query.Order("bucket_ts ASC").Find(&metrics).Error
	return metrics, err
}

type PerfMetricSummary struct {
	ModelName      string `json:"model_name"`
	RequestCount   int64  `json:"request_count"`
	SuccessCount   int64  `json:"success_count"`
	TotalLatencyMs int64  `json:"total_latency_ms"`
	OutputTokens   int64  `json:"output_tokens"`
	GenerationMs   int64  `json:"generation_ms"`
}

type PerfMetricSummaryBucket struct {
	ModelName      string `json:"model_name"`
	BucketTs       int64  `json:"bucket_ts"`
	RequestCount   int64  `json:"request_count"`
	SuccessCount   int64  `json:"success_count"`
	TotalLatencyMs int64  `json:"total_latency_ms"`
	OutputTokens   int64  `json:"output_tokens"`
	GenerationMs   int64  `json:"generation_ms"`
}

func GetPerfMetricsSummaryAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummary, error) {
	var summaries []PerfMetricSummary
	query := DB.Model(&PerfMetric{}).
		Select("model_name, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms").
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name").
		Having("SUM(request_count) > 0").
		Find(&summaries).Error
	return summaries, err
}

func GetPerfMetricsSummaryBucketsAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummaryBucket, error) {
	var summaries []PerfMetricSummaryBucket
	query := DB.Model(&PerfMetric{}).
		Select("model_name, bucket_ts, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms").
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name, bucket_ts").
		Having("SUM(request_count) > 0").
		Order("bucket_ts ASC").
		Find(&summaries).Error
	return summaries, err
}

// GetRecentPerfMetricSuccessBuckets reads the latest nonempty hours within
// the supplied history window, independently of the summary's reporting window.
func GetRecentPerfMetricSuccessBuckets(modelName string, startTs int64, endTs int64, groups []string, limit int) ([]PerfMetricSummaryBucket, error) {
	if modelName == "" || limit <= 0 || (groups != nil && len(groups) == 0) {
		return nil, nil
	}
	const hourBucket = "bucket_ts - (bucket_ts % 3600)"
	query := DB.Model(&PerfMetric{}).
		Select("model_name, "+hourBucket+" AS bucket_ts, SUM(request_count) AS request_count, SUM(success_count) AS success_count").
		Where("model_name = ? AND bucket_ts >= ? AND bucket_ts <= ? AND request_count > 0", modelName, startTs, endTs)
	if groups != nil {
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	var buckets []PerfMetricSummaryBucket
	err := query.Group("model_name, " + hourBucket).
		Order("bucket_ts DESC").Limit(limit).Find(&buckets).Error
	return buckets, err
}

func DeletePerfMetricsBefore(cutoffTs int64) error {
	if cutoffTs <= 0 {
		return nil
	}
	return DB.Where("bucket_ts < ?", cutoffTs).Delete(&PerfMetric{}).Error
}

func PerfMetricStartTime(hours int) int64 {
	if hours <= 0 {
		hours = 24
	}
	return time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
}
