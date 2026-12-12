package model

import (
	"os"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// useGroupPerfSlicesDB points DB at a fresh group_perf_seconds table on
// dialect. MySQL and PostgreSQL run only when their DSN is configured.
func useGroupPerfSlicesDB(t *testing.T, dialect string) *gorm.DB {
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
	db, err := gorm.Open(dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "group_perf_slices_test_"}})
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

const (
	sliceLen  int64 = 300
	sliceMark int64 = 1_700_020_800 // noon in Beijing, on a five-minute mark
)

// put writes one row of `requests` requests for a group at a second.
func put(t *testing.T, db *gorm.DB, group string, second, requests int64, good int64) {
	t.Helper()
	require.NoError(t, db.Create(&GroupPerfSecond{
		BucketTs: second, Group: group, Writer: "t1", RequestCount: requests, SuccessCount: good,
		HitInputTokens: 10 * requests, CacheReadTokens: 5 * requests,
		OutputTokens: 100 * requests, GenerationMs: 1000 * requests, TtftSumMs: 50 * requests, TtftCount: requests,
	}).Error)
}

func starts(rows []GroupPerfSlice) []int64 {
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.SliceStart)
	}
	return out
}

func TestGetLatestGroupPerfSlicesSkipsQuietSlices(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useGroupPerfSlicesDB(t, dialect)
			// Busy at 12:00, quiet for half an hour, then busy at 12:30 and 12:35.
			put(t, db, "alpha", sliceMark+10, 4, 3)
			put(t, db, "alpha", sliceMark+1800+5, 6, 6)
			put(t, db, "alpha", sliceMark+2100+1, 2, 1)

			got, err := GetLatestGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
			require.NoError(t, err)
			// Three slices, not five: the quiet ones are left out and do not count.
			assert.Equal(t, []int64{sliceMark, sliceMark + 1800, sliceMark + 2100}, starts(got), "oldest first, with the quiet half hour skipped")
			assert.Equal(t, int64(4), got[0].RequestCount)
			assert.Equal(t, int64(3), got[0].SuccessCount)
		})
	}
}

func TestGetLatestGroupPerfSlicesKeepsTheNewest(t *testing.T) {
	db := useGroupPerfSlicesDB(t, "sqlite")
	// Busy in twenty slices in a row, one request each.
	for index := int64(0); index < 20; index++ {
		put(t, db, "alpha", sliceMark+index*sliceLen+7, 1, 1)
	}
	got, err := GetLatestGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	require.Len(t, got, 18, "the newest eighteen slices")
	assert.Equal(t, sliceMark+2*sliceLen, got[0].SliceStart, "the two oldest have dropped off the front")
	assert.Equal(t, sliceMark+19*sliceLen, got[17].SliceStart)
}

func TestGetLatestGroupPerfSlicesGroupsSecondsOfOneSlice(t *testing.T) {
	db := useGroupPerfSlicesDB(t, "sqlite")
	// Three seconds inside one slice, and one on its very last second.
	for _, second := range []int64{sliceMark, sliceMark + 1, sliceMark + 120, sliceMark + sliceLen - 1} {
		put(t, db, "alpha", second, 2, 1)
	}
	got, err := GetLatestGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	require.Len(t, got, 1, "they are all one slice")
	assert.Equal(t, int64(8), got[0].RequestCount)
	assert.Equal(t, int64(4), got[0].SuccessCount)
	assert.Equal(t, int64(800), got[0].OutputTokens)
	assert.Equal(t, int64(80), got[0].HitInputTokens, "10 a request over 8 requests")
}

func TestGetLatestGroupPerfSlicesPerGroupAndOnlyAskedGroups(t *testing.T) {
	db := useGroupPerfSlicesDB(t, "sqlite")
	put(t, db, "alpha", sliceMark+1, 1, 1)
	put(t, db, "beta", sliceMark+600+1, 5, 5)
	put(t, db, "gamma", sliceMark+2, 9, 9)

	got, err := GetLatestGroupPerfSlices([]string{"alpha", "beta", "idle"}, sliceLen, 18)
	require.NoError(t, err)
	require.Len(t, got, 2, "one slice for alpha, one for beta, none for idle; gamma was not asked for")
	byGroup := map[string][]GroupPerfSlice{}
	for _, row := range got {
		byGroup[row.Group] = append(byGroup[row.Group], row)
	}
	assert.Equal(t, []int64{sliceMark}, starts(byGroup["alpha"]))
	assert.Equal(t, []int64{sliceMark + 600}, starts(byGroup["beta"]))
	assert.Equal(t, int64(5), byGroup["beta"][0].RequestCount)
}

func TestGetLatestGroupPerfSlicesBadInput(t *testing.T) {
	useGroupPerfSlicesDB(t, "sqlite")
	for _, c := range []struct {
		name   string
		groups []string
		secs   int64
		keep   int
	}{
		{name: "no group", groups: nil, secs: sliceLen, keep: 18},
		{name: "no length", groups: []string{"a"}, secs: 0, keep: 18},
		{name: "keep nothing", groups: []string{"a"}, secs: sliceLen, keep: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := GetLatestGroupPerfSlices(c.groups, c.secs, c.keep)
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	}
}

// PruneGroupPerfSlices is the cleanup that goes with the query above: a group
// keeps the rows of its newest `keep` slices and loses the rest.
func TestPruneGroupPerfSlicesKeepsTheNewestAndDropsTheRest(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useGroupPerfSlicesDB(t, dialect)
			// Twenty busy slices in a row, and one long before them.
			put(t, db, "alpha", sliceMark-3600*6, 100, 100)
			for index := int64(0); index < 20; index++ {
				put(t, db, "alpha", sliceMark+index*sliceLen+7, 1, 1)
			}
			// Another group with a single, much older slice, which is its newest.
			put(t, db, "beta", sliceMark-3600*48, 3, 3)

			deleted, err := PruneGroupPerfSlices([]string{"alpha", "beta"}, sliceLen, 18)
			require.NoError(t, err)
			assert.Equal(t, int64(3), deleted, "the long-old slice and the two that fell off the front of the twenty")

			got, err := GetLatestGroupPerfSlices([]string{"alpha", "beta"}, sliceLen, 18)
			require.NoError(t, err)
			var alpha, beta []int64
			for _, row := range got {
				if row.Group == "alpha" {
					alpha = append(alpha, row.SliceStart)
				} else {
					beta = append(beta, row.SliceStart)
				}
			}
			assert.Len(t, alpha, 18)
			assert.Equal(t, sliceMark+2*sliceLen, alpha[0])
			assert.Equal(t, []int64{sliceMark - 3600*48}, beta, "a group's only slice is its newest, however old")
		})
	}
}

func TestPruneGroupPerfSlicesSparesTheSliceUnderWay(t *testing.T) {
	db := useGroupPerfSlicesDB(t, "sqlite")
	// Eighteen finished slices and the one that is under way.
	for index := int64(0); index < 19; index++ {
		put(t, db, "alpha", sliceMark+index*sliceLen+7, 1, 1)
	}
	deleted, err := PruneGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted, "the slice under way counts towards the eighteen and is kept")
	got, err := GetLatestGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	assert.Equal(t, sliceMark+18*sliceLen, got[len(got)-1].SliceStart)
}

func TestPruneGroupPerfSlicesIsIdempotent(t *testing.T) {
	db := useGroupPerfSlicesDB(t, "sqlite")
	for index := int64(0); index < 25; index++ {
		put(t, db, "alpha", sliceMark+index*sliceLen+7, 1, 1)
	}
	first, err := PruneGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	second, err := PruneGroupPerfSlices([]string{"alpha"}, sliceLen, 18)
	require.NoError(t, err)
	assert.Equal(t, int64(7), first)
	assert.Zero(t, second, "a second run finds nothing to remove")
	var left int64
	require.NoError(t, db.Model(&GroupPerfSecond{}).Where(map[string]any{"group": "alpha"}).Count(&left).Error)
	assert.Equal(t, int64(18), left)
}
