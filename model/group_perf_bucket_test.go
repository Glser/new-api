package model

import (
	"os"
	"strconv"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// useGroupPerfMatrixDB points DB at a fresh group_perf_seconds table on
// dialect. MySQL and PostgreSQL run only when their DSN is configured, and
// are skipped otherwise.
func useGroupPerfMatrixDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector
	switch dialect {
	case "sqlite":
		dialector = sqlite.Open(":memory:")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		dialector = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		dialector = postgres.Open(dsn)
	default:
		t.Fatalf("unknown dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "group_perf_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		require.NoError(t, db.Migrator().DropTable(&GroupPerfSecond{}))
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&GroupPerfSecond{}))
	return db
}

// An hour in twelve slices of five minutes. The window is [start, end).
const (
	gbStart int64 = 1_700_000_100
	gbEnd   int64 = gbStart + 3600
	gbSlice int64 = 300
	gbCount       = 12
)

func gbRow(group string, second int64, requests int64) GroupPerfSecond {
	return GroupPerfSecond{
		BucketTs: second, Group: group, Writer: "w1",
		RequestCount: requests, SuccessCount: requests,
		HitInputTokens: 10 * requests, CacheReadTokens: 5 * requests,
		OutputTokens: 100 * requests, GenerationMs: 1000 * requests,
		TtftSumMs: 50 * requests, TtftCount: requests,
	}
}

func TestGetGroupPerfBucketTotals(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useGroupPerfMatrixDB(t, dialect)
			rows := []GroupPerfSecond{
				// The first second of the window: slice 0.
				gbRow("alpha", gbStart, 1),
				// One second before the first edge: still slice 0.
				gbRow("alpha", gbStart+gbSlice-1, 2),
				// Exactly on an edge: the later slice, because a slice holds its own start.
				gbRow("alpha", gbStart+gbSlice, 4),
				// The last second of the window: the last slice.
				gbRow("beta", gbEnd-1, 8),
				// One second before the window and one at its end: both are left out.
				gbRow("alpha", gbStart-1, 100),
				gbRow("alpha", gbEnd, 200),
				// A group that was not asked for.
				gbRow("gamma", gbStart+10, 50),
			}
			for i := range rows {
				require.NoError(t, db.Create(&rows[i]).Error)
			}

			got, err := GetGroupPerfBucketTotals([]string{"alpha", "beta"}, gbStart, gbSlice, gbCount)
			require.NoError(t, err)

			byKey := make(map[string]GroupPerfBucketTotals, len(got))
			for _, row := range got {
				byKey[row.Group+"/"+strconv.Itoa(row.BucketIndex)] = row
			}
			assert.Len(t, got, 3, "only slices with a request get a row: %+v", got)

			// alpha slice 0 holds 1 + 2 requests, alpha slice 1 holds 4, beta slice 11 holds 8.
			for key, requests := range map[string]int64{"alpha/0": 3, "alpha/1": 4, "beta/11": 8} {
				row, ok := byKey[key]
				if assert.True(t, ok, "%s is missing", key) {
					assert.Equal(t, requests, row.RequestCount, key)
					assert.Equal(t, requests, row.SuccessCount, key)
					assert.Equal(t, 10*requests, row.HitInputTokens, key)
					assert.Equal(t, 5*requests, row.CacheReadTokens, key)
					assert.Equal(t, 100*requests, row.OutputTokens, key)
					assert.Equal(t, 1000*requests, row.GenerationMs, key)
					assert.Equal(t, 50*requests, row.TtftSumMs, key)
					assert.Equal(t, requests, row.TtftCount, key)
				}
			}
		})
	}
}

// The slices add up to what the whole-window query reports for the same
// seconds, so a figure worked out from the slices equals the card's own
// figure. The whole-window query reads (start, end] and the slices read
// [start, end), so the comparison uses rows that are inside both.
func TestGetGroupPerfBucketTotalsMatchWholeWindow(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useGroupPerfMatrixDB(t, dialect)
			rows := []GroupPerfSecond{
				gbRow("alpha", gbStart+1, 1),
				gbRow("alpha", gbStart+gbSlice-1, 2),
				gbRow("alpha", gbStart+gbSlice, 4),
				gbRow("alpha", gbStart+gbSlice+1, 8),
				gbRow("alpha", gbStart+7*gbSlice+30, 16),
				gbRow("beta", gbStart+gbSlice*5, 32),
			}
			for i := range rows {
				require.NoError(t, db.Create(&rows[i]).Error)
			}

			got, err := GetGroupPerfBucketTotals([]string{"alpha", "beta"}, gbStart, gbSlice, gbCount)
			require.NoError(t, err)
			require.NotEmpty(t, got)

			// The whole-window figures for exactly the seconds the slices cover.
			whole := map[string]GroupPerfTotals{}
			{
				var totals []GroupPerfTotals
				totals, err = GetGroupPerfTotals([]string{"alpha", "beta"}, gbStart, gbEnd-1)
				require.NoError(t, err)
				for _, row := range totals {
					whole[row.Group] = row
				}
			}
			summed := map[string]GroupPerfBucketTotals{}
			for _, row := range got {
				total := summed[row.Group]
				total.RequestCount += row.RequestCount
				total.SuccessCount += row.SuccessCount
				total.HitInputTokens += row.HitInputTokens
				total.CacheReadTokens += row.CacheReadTokens
				total.OutputTokens += row.OutputTokens
				total.GenerationMs += row.GenerationMs
				total.TtftSumMs += row.TtftSumMs
				total.TtftCount += row.TtftCount
				summed[row.Group] = total
			}
			require.Len(t, whole, 2)
			for group, row := range whole {
				total := summed[group]
				assert.Equal(t, row.RequestCount, total.RequestCount, group+" requests")
				assert.Equal(t, row.SuccessCount, total.SuccessCount, group+" successes")
				assert.Equal(t, row.HitInputTokens, total.HitInputTokens, group+" hit input tokens")
				assert.Equal(t, row.CacheReadTokens, total.CacheReadTokens, group+" cache tokens")
			}
			assert.Equal(t, int64(31), summed["alpha"].RequestCount)
			assert.Equal(t, int64(31*100), summed["alpha"].OutputTokens)
			assert.Equal(t, int64(32), summed["beta"].RequestCount)
		})
	}
}

func TestGetGroupPerfBucketTotalsTwoWritersSameSecond(t *testing.T) {
	db := useGroupPerfMatrixDB(t, "sqlite")
	// Two processes each wrote their own row for the same group and second.
	for _, writer := range []string{"w1", "w2"} {
		row := gbRow("alpha", gbStart+1, 3)
		row.Writer = writer
		require.NoError(t, db.Create(&row).Error)
	}
	got, err := GetGroupPerfBucketTotals([]string{"alpha"}, gbStart, gbSlice, gbCount)
	require.NoError(t, err)
	if assert.Len(t, got, 1, "%+v", got) {
		assert.Equal(t, 0, got[0].BucketIndex)
		assert.Equal(t, int64(6), got[0].RequestCount)
		assert.Equal(t, int64(600), got[0].OutputTokens)
	}
}

func TestGetGroupPerfBucketTotalsBadInput(t *testing.T) {
	useGroupPerfMatrixDB(t, "sqlite")
	for _, c := range []struct {
		name   string
		groups []string
		slice  int64
		count  int
	}{
		{name: "nothing asked for", groups: nil, slice: gbSlice, count: gbCount},
		{name: "empty group list", groups: []string{}, slice: gbSlice, count: gbCount},
		{name: "zero slice", groups: []string{"alpha"}, slice: 0, count: gbCount},
		{name: "negative slice", groups: []string{"alpha"}, slice: -5, count: gbCount},
		{name: "zero count", groups: []string{"alpha"}, slice: gbSlice, count: 0},
		{name: "negative count", groups: []string{"alpha"}, slice: gbSlice, count: -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := GetGroupPerfBucketTotals(c.groups, gbStart, c.slice, c.count)
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	}
}

// A window whose slices are a whole number of minutes puts every second of a
// minute in the slice that minute starts in, which is what lets the board
// say "this slice is 14:05 to 14:10".
func TestGetGroupPerfBucketTotalsWholeMinutes(t *testing.T) {
	db := useGroupPerfMatrixDB(t, "sqlite")
	// 14:00:00 on a whole minute.
	start := int64(1_700_001_360)
	require.Zero(t, start%60)
	for minute := 0; minute < 60; minute++ {
		// One row at the first and one at the last second of every minute.
		for _, offset := range []int64{0, 59} {
			row := gbRow("alpha", start+int64(minute)*60+offset, 1)
			require.NoError(t, db.Create(&row).Error)
		}
	}
	got, err := GetGroupPerfBucketTotals([]string{"alpha"}, start, gbSlice, gbCount)
	require.NoError(t, err)
	require.Len(t, got, gbCount)
	for index, row := range got {
		assert.Equal(t, index, row.BucketIndex, "slice %d", index)
		assert.Equal(t, int64(10), row.RequestCount, "five minutes of two rows each in slice %d", index)
	}
}
