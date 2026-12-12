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

// useGroupIqTurnDB points DB at a fresh group_iq_targets table on dialect.
// MySQL and PostgreSQL run only when their DSN is configured.
func useGroupIqTurnDB(t *testing.T, dialect string) *gorm.DB {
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
	db, err := gorm.Open(dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "group_iq_turn_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		require.NoError(t, db.Migrator().DropTable(&GroupIQTarget{}))
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&GroupIQTarget{}))
	return db
}

// turnHour is noon in Beijing, outside the quiet hours 02:00-08:00 that every
// target in these tests has, so that only the clock decides what is due.
const turnHour int64 = 1_700_020_800

func turnTarget(id int, group, model string) GroupIQTarget {
	return GroupIQTarget{
		Id: id, Group: group, ModelName: model, IntervalMinutes: 60,
		QuietStart: "02:00", QuietEnd: "08:00", Enabled: true,
	}
}

// turnRow reads a target back from the table, as the scheduler would see it.
func turnRow(t *testing.T, id int) GroupIQTarget {
	t.Helper()
	var row GroupIQTarget
	require.NoError(t, DB.Where("id = ?", id).First(&row).Error)
	return row
}

// runTurn is one scheduled pass at startedAt, through the scheduler's own
// functions: the targets found due are kept one per group, and each kept one
// has its check started and ended. It returns the ids that ran.
func runTurn(t *testing.T, startedAt int64) []int {
	t.Helper()
	due, err := DueGroupIQTargets(startedAt)
	require.NoError(t, err)
	ran := []int{}
	for _, target := range OneDueTargetPerGroup(due) {
		started, err := MarkGroupIQTargetRunStart(target, false, startedAt)
		require.NoError(t, err)
		if !started {
			continue
		}
		ran = append(ran, target.Id)
		require.NoError(t, MarkGroupIQRunEnd(target, GroupIQRunStatusSucceeded))
	}
	return ran
}

func TestGroupIqChecksOfAGroupTakeTurns(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useGroupIqTurnDB(t, dialect)
			// Two checks of one group, and a group with one check.
			for _, target := range []GroupIQTarget{
				turnTarget(1, "alpha", "model-a"),
				turnTarget(2, "alpha", "model-b"),
				turnTarget(3, "beta", "model-c"),
			} {
				require.NoError(t, db.Create(&target).Error)
			}

			hour := int64(3600)
			// Each hour the group is checked once, by its checks in turn.
			assert.ElementsMatch(t, []int{1, 3}, runTurn(t, turnHour), "a group is checked once an interval, however many checks it has")
			assert.ElementsMatch(t, []int{2, 3}, runTurn(t, turnHour+hour), "the second hour is the other check's turn")
			assert.ElementsMatch(t, []int{1, 3}, runTurn(t, turnHour+2*hour), "and then the first again")
			assert.ElementsMatch(t, []int{2, 3}, runTurn(t, turnHour+3*hour))

			// Both checks of alpha carry the group's clock: the last time the
			// group was checked, whichever of them ran.
			for _, id := range []int{1, 2} {
				assert.Equal(t, turnHour+3*hour, turnRow(t, id).GroupRunAt, "target %d carries the group's clock", id)
			}
			// Each keeps the time of its own last run, which is what the turn rests on.
			assert.Equal(t, turnHour+2*hour, turnRow(t, 1).LastRunAt, "target 1 last ran in the third hour")
			assert.Equal(t, turnHour+3*hour, turnRow(t, 2).LastRunAt, "target 2 last ran in the fourth hour")
			assert.Equal(t, GroupIQRunStatusSucceeded, turnRow(t, 2).LastRunStatus)
		})
	}
}

func TestGroupIqNothingIsDueBetweenTurns(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	for _, target := range []GroupIQTarget{
		turnTarget(1, "alpha", "model-a"),
		turnTarget(2, "alpha", "model-b"),
	} {
		require.NoError(t, db.Create(&target).Error)
	}
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour))
	// The scheduler wakes every minute. For the rest of the hour nothing is
	// due: the group's other check does not run straight after the first.
	for minute := int64(60); minute < 3600; minute += 60 {
		due, err := HasDueGroupIQTargets(turnHour + minute)
		require.NoError(t, err)
		assert.False(t, due, "nothing is due %d minutes after the check", minute/60)
	}
	due, err := HasDueGroupIQTargets(turnHour + 3600)
	require.NoError(t, err)
	assert.True(t, due, "and the group is due again when the interval is up")
}

func TestGroupIqThreeChecksGoRoundInOrder(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	for _, target := range []GroupIQTarget{
		turnTarget(1, "alpha", "model-a"),
		turnTarget(2, "alpha", "model-b"),
		turnTarget(3, "alpha", "model-c"),
	} {
		require.NoError(t, db.Create(&target).Error)
	}
	var order []int
	for turn := 0; turn < 7; turn++ {
		order = append(order, runTurn(t, turnHour+int64(turn)*3600)...)
	}
	assert.Equal(t, []int{1, 2, 3, 1, 2, 3, 1}, order, "the checks of a group run in the order they were made, round and round")
}

func TestGroupIqPausedCheckIsLeftOutOfTheTurn(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	second := turnTarget(2, "alpha", "model-b")
	second.Enabled = false
	for _, target := range []GroupIQTarget{turnTarget(1, "alpha", "model-a"), second} {
		require.NoError(t, db.Create(&target).Error)
	}
	// With its other check paused, the group's one check runs every interval.
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour))
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour+3600))
	assert.Zero(t, turnRow(t, 2).LastRunAt, "a paused check does not run")
	// Switched back on, it has never run, so the next turn is its own.
	require.NoError(t, db.Model(&GroupIQTarget{}).Where("id = ?", 2).Update("enabled", true).Error)
	assert.ElementsMatch(t, []int{2}, runTurn(t, turnHour+7200), "and it is not skipped for having been paused")
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour+10800))
}

func TestGroupIqGroupIsCheckedOnItsShortestInterval(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	hourly := turnTarget(1, "alpha", "model-a")
	twoHourly := turnTarget(2, "alpha", "model-b")
	twoHourly.IntervalMinutes = 120
	for _, target := range []GroupIQTarget{hourly, twoHourly} {
		require.NoError(t, db.Create(&target).Error)
	}
	// Both are due at the first hour, and two that have never run are tied: the
	// lower id runs. After it the group's clock is at the first hour, so at the
	// second hour only the hourly check is due, and it is the other one's turn.
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour))
	assert.ElementsMatch(t, []int{1}, runTurn(t, turnHour+3600), "the two-hourly check is not due yet, and the hourly one takes every turn until it is")
}

func TestGroupIqFailedCheckStillHandsTheTurnOn(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	for _, target := range []GroupIQTarget{
		turnTarget(1, "alpha", "model-a"),
		turnTarget(2, "alpha", "model-b"),
	} {
		require.NoError(t, db.Create(&target).Error)
	}
	// The first check fails.
	due, err := DueGroupIQTargets(turnHour)
	require.NoError(t, err)
	first := OneDueTargetPerGroup(due)
	require.Len(t, first, 1)
	started, err := MarkGroupIQTargetRunStart(first[0], false, turnHour)
	require.NoError(t, err)
	require.True(t, started)
	require.NoError(t, MarkGroupIQRunEnd(first[0], GroupIQRunStatusFailed))
	// The next interval is still the other check's turn: a check that failed
	// has had its turn, and the group is not left trying the same one again.
	assert.ElementsMatch(t, []int{2}, runTurn(t, turnHour+3600))
	assert.Equal(t, GroupIQRunStatusFailed, turnRow(t, 1).LastRunStatus, "and the failed one keeps the status of its run")
}

func TestInitializeGroupRunAt(t *testing.T) {
	db := useGroupIqTurnDB(t, "sqlite")
	ran := turnTarget(1, "alpha", "model-a")
	ran.LastRunAt = 500
	never := turnTarget(2, "beta", "model-b")
	for _, target := range []GroupIQTarget{ran, never} {
		require.NoError(t, db.Create(&target).Error)
	}
	require.NoError(t, InitializeGroupRunAt())
	assert.Equal(t, int64(500), turnRow(t, 1).GroupRunAt, "a target that has run gets the time of its last run")
	assert.Zero(t, turnRow(t, 2).GroupRunAt, "one that never has stays due at once")
	// A later check moves the clock, and a second start must not pull it back.
	require.NoError(t, MoveGroupIQRunClock(&ran, 900))
	require.NoError(t, InitializeGroupRunAt())
	assert.Equal(t, int64(900), turnRow(t, 1).GroupRunAt, "running it again leaves a clock that is already set alone")
}

func TestOneDueTargetPerGroupKeepsTheLongestWaiting(t *testing.T) {
	older := &GroupIQTarget{Id: 1, Group: "alpha", LastRunAt: 10}
	newer := &GroupIQTarget{Id: 2, Group: "alpha", LastRunAt: 20}
	other := &GroupIQTarget{Id: 3, Group: "beta", LastRunAt: 30}
	kept := OneDueTargetPerGroup([]*GroupIQTarget{older, newer, other})
	assert.Equal(t, []*GroupIQTarget{older, other}, kept, "the first of each group in the given order is kept")
	assert.Empty(t, OneDueTargetPerGroup(nil))
}
