package perfmetrics

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useGroupRateSlicesDB gives the package a database with the group's tables,
// set up the way TestPerformanceAggregationAndFlush sets up its own. It is
// SQLite unless TEST_PERF_POSTGRES_DSN or TEST_PERF_MYSQL_DSN names another.
func useGroupRateSlicesDB(t *testing.T) {
	t.Helper()
	oldDB, oldPath, oldMaster, oldRedis := model.DB, common.SQLitePath, common.IsMasterNode, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SQLitePath, common.IsMasterNode, common.RedisEnabled = filepath.Join(t.TempDir(), "rates.db"), false, false
	t.Cleanup(func() {
		model.DB, common.SQLitePath, common.IsMasterNode, common.RedisEnabled = oldDB, oldPath, oldMaster, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
	})
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	// InitDB creates every table of the program; start these two empty.
	require.NoError(t, db.Migrator().DropTable(&model.GroupPerfSecond{}))
	require.NoError(t, db.Migrator().DropTable(&model.PerfMetric{}))
	require.NoError(t, db.AutoMigrate(&model.GroupPerfSecond{}))
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))
}

// mark is noon in Beijing on a five-minute mark, outside the quiet hours.
var mark = time.Unix(1_700_020_800, 0)

func putRows(t *testing.T, rows ...model.GroupPerfSecond) {
	t.Helper()
	for i := range rows {
		rows[i].Writer = "t1"
		if rows[i].HitInputTokens == 0 && rows[i].RequestCount > 0 {
			rows[i].HitInputTokens = 10 * rows[i].RequestCount
		}
	}
	require.NoError(t, model.SaveGroupPerfSeconds(rows))
}

func starts(slices []GroupRateSlice) []int64 {
	out := make([]int64, 0, len(slices))
	for _, s := range slices {
		out = append(out, s.StartTs)
	}
	return out
}

// A group busy at 12:00, quiet for half an hour, busy again at 12:30 and
// 12:35. The strip shows those three slices and nothing between: a quiet
// stretch does not take a place, so the strip stays where it last had data.
func TestQueryGroupRateSlicesSkipsQuietSlices(t *testing.T) {
	useGroupRateSlicesDB(t)
	base := mark.Unix()
	putRows(t,
		model.GroupPerfSecond{Group: "alpha", BucketTs: base + 10, RequestCount: 4, SuccessCount: 3},
		model.GroupPerfSecond{Group: "alpha", BucketTs: base + 1800 + 5, RequestCount: 6, SuccessCount: 6},
		model.GroupPerfSecond{Group: "alpha", BucketTs: base + 2100 + 1, RequestCount: 2, SuccessCount: 1, HitInputTokens: 200, CacheReadTokens: 200},
		model.GroupPerfSecond{Group: "beta", BucketTs: base + 600, RequestCount: 5, SuccessCount: 5},
	)

	slicesByGroup, wholeByGroup, err := QueryGroupRateSlices([]string{"alpha", "beta", "idle"})
	require.NoError(t, err)
	assert.Equal(t, []int64{base, base + 1800, base + 2100}, starts(slicesByGroup["alpha"]), "oldest first, the quiet half hour left out")
	require.NotNil(t, slicesByGroup["alpha"][0].Availability)
	assert.InDelta(t, 75.0, *slicesByGroup["alpha"][0].Availability, 1e-9)
	assert.Equal(t, []int64{base + 600}, starts(slicesByGroup["beta"]))
	assert.Empty(t, slicesByGroup["idle"], "a group with no request has no slices")

	// The whole rests on the same rows: 12 requests, 10 good.
	whole := wholeByGroup["alpha"]
	assert.Equal(t, int64(12), whole.Requests)
	require.NotNil(t, whole.Availability)
	assert.InDelta(t, 10*100.0/12, *whole.Availability, 1e-9)
	// The cache hit rate over every slice the strip keeps is the hits of all
	// of them over the input of all of them, weighted by request and not an
	// average of slices. The first two slices read 0% on their own and the
	// newest 100%, so the newest alone swings from one slice to the next; the
	// whole reads 200 of (40 + 60 + 200).
	require.NotNil(t, slicesByGroup["alpha"][2].CacheHitRate)
	assert.InDelta(t, 100.0, *slicesByGroup["alpha"][2].CacheHitRate, 1e-9)
	require.NotNil(t, whole.CacheHitRate)
	assert.InDelta(t, 200*100.0/300, *whole.CacheHitRate, 1e-9)
	assert.Equal(t, GroupFigures{}, wholeByGroup["idle"])
}

// Only the newest slices are kept, however many there are.
func TestQueryGroupRateSlicesKeepsTheNewest(t *testing.T) {
	useGroupRateSlicesDB(t)
	base := mark.Unix()
	var rows []model.GroupPerfSecond
	for index := int64(0); index < 20; index++ {
		rows = append(rows, model.GroupPerfSecond{Group: "alpha", BucketTs: base + index*GroupRateSliceSeconds + 7, RequestCount: 1, SuccessCount: 1})
	}
	putRows(t, rows...)

	slicesByGroup, _, err := QueryGroupRateSlices([]string{"alpha"})
	require.NoError(t, err)
	require.Len(t, slicesByGroup["alpha"], GroupRateSliceCount)
	assert.Equal(t, base+2*GroupRateSliceSeconds, slicesByGroup["alpha"][0].StartTs, "the two oldest have gone")
	assert.Equal(t, base+19*GroupRateSliceSeconds, slicesByGroup["alpha"][GroupRateSliceCount-1].StartTs)
}

// A group is named once for each of its targets that is on the board. It is
// still read once: its slices are the group's, and naming it twice must not
// double them.
func TestQueryGroupRateSlicesReadsAGroupNamedTwiceOnce(t *testing.T) {
	useGroupRateSlicesDB(t)
	base := mark.Unix()
	putRows(t,
		model.GroupPerfSecond{Group: "alpha", BucketTs: base + 1, RequestCount: 4, SuccessCount: 4},
		model.GroupPerfSecond{Group: "alpha", BucketTs: base + 300 + 1, RequestCount: 6, SuccessCount: 3},
	)

	slicesByGroup, wholeByGroup, err := QueryGroupRateSlices([]string{"alpha", "alpha", "alpha"})
	require.NoError(t, err)
	assert.Equal(t, []int64{base, base + 300}, starts(slicesByGroup["alpha"]), "two slices, not six")
	assert.Equal(t, int64(10), wholeByGroup["alpha"].Requests, "and the whole rests on them once")
}

func TestQueryGroupRateSlicesNothingAskedFor(t *testing.T) {
	useGroupRateSlicesDB(t)
	slicesByGroup, wholeByGroup, err := QueryGroupRateSlices(nil)
	require.NoError(t, err)
	assert.Empty(t, slicesByGroup)
	assert.Empty(t, wholeByGroup)
}

func TestGroupFiguresOf(t *testing.T) {
	t.Run("nothing measured", func(t *testing.T) {
		assert.Equal(t, GroupFigures{}, groupFiguresOf(0, 0, 0, 0, 0, 0, 0, 0))
	})
	t.Run("requests only", func(t *testing.T) {
		figures := groupFiguresOf(4, 3, 0, 0, 0, 0, 0, 0)
		require.NotNil(t, figures.Availability)
		assert.InDelta(t, 75.0, *figures.Availability, 1e-9)
		assert.Nil(t, figures.CacheHitRate)
		assert.Nil(t, figures.TokensPerSecond)
		assert.Nil(t, figures.FirstTokenMs)
		assert.Equal(t, int64(4), figures.Requests)
	})
	t.Run("a cache read is measured only on requests that had one", func(t *testing.T) {
		// 300 input tokens over requests that read a cache, 90 of them cached.
		figures := groupFiguresOf(10, 10, 300, 90, 0, 0, 0, 0)
		require.NotNil(t, figures.CacheHitRate)
		assert.InDelta(t, 30.0, *figures.CacheHitRate, 1e-9)
	})
	t.Run("speed needs both tokens and time", func(t *testing.T) {
		assert.Nil(t, groupFiguresOf(1, 1, 0, 0, 100, 0, 0, 0).TokensPerSecond, "tokens but no time")
		assert.Nil(t, groupFiguresOf(1, 1, 0, 0, 0, 1000, 0, 0).TokensPerSecond, "time but no tokens")
		figures := groupFiguresOf(1, 1, 0, 0, 450, 9000, 0, 0)
		require.NotNil(t, figures.TokensPerSecond)
		assert.InDelta(t, 50.0, *figures.TokensPerSecond, 1e-9)
	})
	t.Run("first token needs a reported time", func(t *testing.T) {
		assert.Nil(t, groupFiguresOf(1, 1, 0, 0, 0, 0, 900, 0).FirstTokenMs, "a sum with no count")
		figures := groupFiguresOf(1, 1, 0, 0, 0, 0, 2700, 6)
		require.NotNil(t, figures.FirstTokenMs)
		assert.InDelta(t, 450.0, *figures.FirstTokenMs, 1e-9)
	})
}
