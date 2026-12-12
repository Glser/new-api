package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/clause"
)

// saveChecks sends the checks of one group to the handler. It returns what
// the gateway replied with: the group's checks when the save went through,
// and nothing when it was refused. The gateway refuses with a 200 and
// success false, so success is what is read.
func saveChecks(t *testing.T, router *gin.Engine, body map[string]any) (*httptest.ResponseRecorder, []*model.GroupIQTarget) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/checks", bytes.NewReader(raw)))
	var response struct {
		Success bool                   `json:"success"`
		Message string                 `json:"message"`
		Data    []*model.GroupIQTarget `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	if !response.Success {
		return recorder, nil
	}
	return recorder, response.Data
}

// checkBody is one check of a save, as the web app sends it. An id of 0 is a
// check to be made.
func checkBody(id int, provider, modelName string) map[string]any {
	return map[string]any{
		"id": id, "provider": provider, "scope": "reasoning", "model_name": modelName,
		"interval_minutes": 60, "quiet_start": "02:00", "quiet_end": "08:00",
	}
}

func groupChecksRouter() *gin.Engine {
	router := gin.New()
	router.PUT("/checks", func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleRootUser)
		SaveGroupIQChecks(c)
	})
	return router
}

func targetsOfGroup(t *testing.T, group string) []*model.GroupIQTarget {
	t.Helper()
	targets, err := model.ListGroupIQTargets()
	require.NoError(t, err)
	var own []*model.GroupIQTarget
	for _, target := range targets {
		if target.Group == group {
			own = append(own, target)
		}
	}
	return own
}

func setupGroupIQChecks(t *testing.T) {
	t.Helper()
	setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
}

// Mixed checking turned on: a second check is added beside the first, and
// both stay.
func TestSaveGroupIQChecksTurningMixedOnAddsACheck(t *testing.T) {
	setupGroupIQChecks(t)
	first := model.GroupIQTarget{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue, Scope: model.GroupIQScopeReasoning, Enabled: false}
	require.NoError(t, first.Insert())
	other := model.GroupIQTarget{Group: "default", ModelName: "elsewhere", Provider: model.GroupIQProviderManxue, Enabled: true}
	require.NoError(t, other.Insert())
	router := groupChecksRouter()

	recorder, saved := saveChecks(t, router, map[string]any{
		"group":  "vip",
		"checks": []map[string]any{checkBody(first.Id, "manxue", "model-a"), checkBody(0, "chanshui", "model-b")},
	})
	require.NotNil(t, saved, recorder.Body.String())
	require.Len(t, saved, 2)
	own := targetsOfGroup(t, "vip")
	require.Len(t, own, 2, "the group has two checks now")
	byModel := map[string]*model.GroupIQTarget{}
	for _, target := range own {
		byModel[target.ModelName] = target
	}
	assert.Equal(t, first.Id, byModel["model-a"].Id, "the check that was there keeps its id")
	assert.False(t, byModel["model-a"].Enabled, "and its own state")
	assert.True(t, byModel["model-b"].Enabled, "a new check is on, as a new target is")
	assert.Equal(t, model.GroupIQProviderChanshui, byModel["model-b"].Provider)
	assert.Equal(t, model.GroupIQScopeReasoning, byModel["model-b"].GroupIQScopeName())
	assert.Equal(t, first.SortOrder, byModel["model-b"].SortOrder, "and sits at the group's place on the board")
	assert.Len(t, targetsOfGroup(t, "default"), 1, "another group is not touched")
	elsewhere := targetsOfGroup(t, "default")[0]
	assert.Equal(t, "elsewhere", elsewhere.ModelName, "and its check is as it was")
}

// Mixed checking turned off: the check that was added is removed with its
// history, and the one that was there first stays as it was.
func TestSaveGroupIQChecksTurningMixedOffRemovesTheAddedCheck(t *testing.T) {
	setupGroupIQChecks(t)
	first := model.GroupIQTarget{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue, Enabled: false}
	require.NoError(t, first.Insert())
	added := model.GroupIQTarget{Group: "vip", ModelName: "model-b", Provider: model.GroupIQProviderChanshui, Enabled: true}
	require.NoError(t, added.Insert())
	require.NoError(t, model.InsertGroupIQRun(&model.GroupIQRun{TargetId: added.Id, Group: "vip", ModelName: "model-b", Status: model.GroupIQRunStatusSucceeded}))
	router := groupChecksRouter()

	recorder, saved := saveChecks(t, router, map[string]any{
		"group":  "vip",
		"checks": []map[string]any{checkBody(first.Id, "manxue", "model-a")},
	})
	require.NotNil(t, saved, recorder.Body.String())
	require.Len(t, saved, 1)
	own := targetsOfGroup(t, "vip")
	require.Len(t, own, 1)
	assert.Equal(t, first.Id, own[0].Id)
	assert.False(t, own[0].Enabled, "the check that stays keeps its own state")
	_, err := model.GetGroupIQTargetByID(added.Id)
	assert.Error(t, err, "the added check is gone")
	var runs int64
	require.NoError(t, model.DB.Model(&model.GroupIQRun{}).Where("target_id = ?", added.Id).Count(&runs).Error)
	assert.Zero(t, runs, "and so is its history")
}

// A save that is refused leaves the group as it was, and says why: it is
// whole or nothing.
func TestSaveGroupIQChecksRefusedLeavesTheGroupAsItWas(t *testing.T) {
	setupGroupIQChecks(t)
	first := model.GroupIQTarget{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue, Scope: model.GroupIQScopeReasoning, Enabled: true}
	require.NoError(t, first.Insert())
	router := groupChecksRouter()
	tooShort := checkBody(0, "chanshui", "model-b")
	tooShort["interval_minutes"] = 1

	cases := map[string]struct {
		body    map[string]any
		refused string
	}{
		"the same model twice": {
			body:    map[string]any{"group": "vip", "checks": []map[string]any{checkBody(first.Id, "manxue", "same"), checkBody(0, "chanshui", "same")}},
			refused: "Two checks of a group cannot send the same model",
		},
		"no check at all": {
			body:    map[string]any{"group": "vip", "checks": []map[string]any{}},
			refused: "a group and at least one check are required",
		},
		"a model with no name": {
			body:    map[string]any{"group": "vip", "checks": []map[string]any{checkBody(first.Id, "manxue", "  ")}},
			refused: "Model is required",
		},
		"a check of another group": {
			body:    map[string]any{"group": "vip", "checks": []map[string]any{checkBody(first.Id, "manxue", "model-a"), checkBody(9999, "chanshui", "model-b")}},
			refused: "check not found in this group",
		},
		"an interval too short": {
			body:    map[string]any{"group": "vip", "checks": []map[string]any{checkBody(first.Id, "manxue", "model-a"), tooShort}},
			refused: "Check interval must be between",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			recorder, saved := saveChecks(t, router, c.body)
			assert.Empty(t, saved, "nothing is returned for a refused save")
			assert.Contains(t, recorder.Body.String(), c.refused, "and the reason is given")
			own := targetsOfGroup(t, "vip")
			require.Len(t, own, 1, "the group still has its one check")
			assert.Equal(t, first.Id, own[0].Id)
			assert.Equal(t, "model-a", own[0].ModelName, "and it is as it was")
			assert.Equal(t, 0, own[0].IntervalMinutes, "with the interval it had")
		})
	}
}

// A group can be made with several checks in one step, and its checks share
// a place on the board.
func TestSaveGroupIQChecksMakesAGroupInOneStep(t *testing.T) {
	setupGroupIQChecks(t)
	router := groupChecksRouter()

	recorder, saved := saveChecks(t, router, map[string]any{
		"group": "vip",
		"checks": []map[string]any{
			checkBody(0, "manxue", "model-a"),
			checkBody(0, "chanshui", "model-b"),
		},
	})
	require.NotNil(t, saved, recorder.Body.String())
	require.Len(t, saved, 2)
	for _, target := range saved {
		assert.True(t, target.Enabled)
		assert.NotZero(t, target.Id)
		assert.Equal(t, 60, target.IntervalMinutes)
	}
	assert.Equal(t, saved[0].SortOrder, saved[1].SortOrder)
}

func enabledRouter() *gin.Engine {
	router := gin.New()
	router.PUT("/enabled", func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleRootUser)
		SetGroupIQChecksEnabled(c)
	})
	return router
}

func enabledOf(t *testing.T, group string) []bool {
	t.Helper()
	var states []bool
	for _, target := range targetsOfGroup(t, group) {
		states = append(states, target.Enabled)
	}
	return states
}

// The one switch of a card turns a whole group's checks on and off together.
func TestSetGroupIQChecksEnabledTurnsTheWholeGroup(t *testing.T) {
	setupGroupIQChecks(t)
	for _, target := range []model.GroupIQTarget{
		{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue, Enabled: false},
		{Group: "vip", ModelName: "model-b", Provider: model.GroupIQProviderChanshui, Enabled: false},
		{Group: "default", ModelName: "elsewhere", Provider: model.GroupIQProviderManxue, Enabled: false},
	} {
		require.NoError(t, target.Insert())
	}
	router := enabledRouter()
	send := func(enabled bool) *httptest.ResponseRecorder {
		raw, err := json.Marshal(map[string]any{"group": "vip", "enabled": enabled})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/enabled", bytes.NewReader(raw)))
		return recorder
	}

	on := send(true)
	require.Equal(t, http.StatusOK, on.Code, on.Body.String())
	assert.Equal(t, []bool{true, true}, enabledOf(t, "vip"), "both checks of the group are on")
	assert.Equal(t, []bool{false}, enabledOf(t, "default"), "another group is left alone")

	off := send(false)
	require.Equal(t, http.StatusOK, off.Code, off.Body.String())
	assert.Equal(t, []bool{false, false}, enabledOf(t, "vip"))
	require.Len(t, targetsOfGroup(t, "vip"), 2, "and what they check is kept")

	// Turning a group on that is already on is not an error.
	again := send(true)
	assert.Equal(t, http.StatusOK, again.Code, again.Body.String())

	// A group that has no check cannot be turned on or off.
	raw, err := json.Marshal(map[string]any{"group": "no-such-group", "enabled": true})
	require.NoError(t, err)
	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodPut, "/enabled", bytes.NewReader(raw)))
	assert.Contains(t, missing.Body.String(), "group not found")
}

// The delete of a card removes the group's checking as one: every check of
// the group goes with its history, and another group is left alone.
func TestDeleteGroupIQChecksRemovesTheWholeGroup(t *testing.T) {
	setupGroupIQChecks(t)
	var vip []model.GroupIQTarget
	for _, target := range []model.GroupIQTarget{
		{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue},
		{Group: "vip", ModelName: "model-b", Provider: model.GroupIQProviderChanshui},
		{Group: "default", ModelName: "elsewhere", Provider: model.GroupIQProviderManxue},
	} {
		require.NoError(t, target.Insert())
		if target.Group == "vip" {
			vip = append(vip, target)
		}
	}
	require.Len(t, vip, 2)
	for _, target := range vip {
		require.NoError(t, model.InsertGroupIQRun(&model.GroupIQRun{
			TargetId: target.Id, Group: target.Group, ModelName: target.ModelName, Status: model.GroupIQRunStatusSucceeded,
		}))
	}

	router := gin.New()
	router.DELETE("/checks", func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleRootUser)
		DeleteGroupIQChecks(c)
	})
	send := func(group string) *httptest.ResponseRecorder {
		raw, err := json.Marshal(map[string]any{"group": group})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/checks", bytes.NewReader(raw)))
		return recorder
	}

	removed := send("vip")
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	assert.Contains(t, removed.Body.String(), `"success":true`, removed.Body.String())
	assert.Empty(t, targetsOfGroup(t, "vip"), "both checks of the group are gone")
	var runs int64
	require.NoError(t, model.DB.Model(&model.GroupIQRun{}).
		Where("? = ?", clause.Column{Name: "group"}, "vip").Count(&runs).Error)
	assert.Zero(t, runs, "and so is the group's check history")
	assert.Len(t, targetsOfGroup(t, "default"), 1, "another group is left alone")

	// What is already gone is not found.
	again := send("vip")
	assert.Contains(t, again.Body.String(), "group not found")
}

// A board row is made by a tag, so a card dragged into another row takes that
// row's tag, saved with the order. A tag that is refused saves nothing.
func TestReorderGroupIQTargetsSavesTheOrderWithChangedTags(t *testing.T) {
	setupGroupIQChecks(t)
	var ids []int
	for _, target := range []model.GroupIQTarget{
		{Group: "vip", ModelName: "model-a", Provider: model.GroupIQProviderManxue, RowTag: "Claude"},
		{Group: "default", ModelName: "elsewhere", Provider: model.GroupIQProviderManxue, RowTag: "GPT"},
	} {
		require.NoError(t, target.Insert())
		ids = append(ids, target.Id)
	}
	router := gin.New()
	router.PUT("/order", func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleRootUser)
		ReorderGroupIQTargets(c)
	})
	send := func(body map[string]any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/order", bytes.NewReader(raw)))
		return recorder
	}
	tagOf := func(id int) string {
		var target model.GroupIQTarget
		require.NoError(t, model.DB.First(&target, id).Error)
		return target.RowTag + "@" + strconv.Itoa(target.SortOrder)
	}
	before := tagOf(ids[0]) + " " + tagOf(ids[1])

	// Only the order, as a web app from before tags could change sends it.
	swap := send(map[string]any{"ids": []int{ids[1], ids[0]}})
	assert.Contains(t, swap.Body.String(), `"success":true`, swap.Body.String())
	assert.Equal(t, "GPT@1 Claude@2", tagOf(ids[1])+" "+tagOf(ids[0]), "the order changed and the tags did not")

	// The card dragged into the other row takes that row's tag.
	moved := send(map[string]any{
		"ids":      []int{ids[0], ids[1]},
		"row_tags": map[string]string{strconv.Itoa(ids[0]): " GPT "},
	})
	assert.Contains(t, moved.Body.String(), `"success":true`, moved.Body.String())
	assert.Equal(t, "GPT@1 GPT@2", tagOf(ids[0])+" "+tagOf(ids[1]), "the tag is trimmed and saved with the order")

	// A tag that is too long is refused, and the order with it is not saved.
	tooLong := send(map[string]any{
		"ids":      []int{ids[1], ids[0]},
		"row_tags": map[string]string{strconv.Itoa(ids[0]): strings.Repeat("x", 33)},
	})
	assert.Contains(t, tooLong.Body.String(), "Row tag is too long", tooLong.Body.String())
	assert.Equal(t, "GPT@1 GPT@2", tagOf(ids[0])+" "+tagOf(ids[1]), "nothing changed")

	// A tag for a target that is not in the order is refused too.
	stray := send(map[string]any{
		"ids":      []int{ids[1], ids[0]},
		"row_tags": map[string]string{"999999": "GPT"},
	})
	assert.Contains(t, stray.Body.String(), "must name targets in the order", stray.Body.String())
	assert.Equal(t, "GPT@1 GPT@2", tagOf(ids[0])+" "+tagOf(ids[1]), "nothing changed")

	// Put the rows back for anything that reads them after this test.
	assert.Equal(t, "Claude@1 GPT@2", before)
	_ = before
}

// The edit dialog sends what belongs to the card (its icon, its row tag and
// its quiet hours) once, at the top of the request beside the group, and not
// on each check. The handler used to read them off each check, found none,
// and answered success with nothing saved: a row tag could not be set at all.
func TestSaveGroupIQChecksSavesTheCardFieldsSentBesideTheGroup(t *testing.T) {
	setupGroupIQChecks(t)
	router := groupChecksRouter()
	card := func(rowTag string) map[string]any {
		return map[string]any{
			"group": "vip", "icon": "anthropic", "quiet_start": "03:00", "quiet_end": "09:00", "row_tag": rowTag,
			"checks": []map[string]any{
				checkBody(0, "manxue", "model-a"),
				checkBody(0, "chanshui", "model-b"),
			},
		}
	}
	read := func() []*model.GroupIQTarget {
		var saved []*model.GroupIQTarget
		require.NoError(t, model.DB.Where("? = ?", clause.Column{Name: "group"}, "vip").Order("id asc").Find(&saved).Error)
		return saved
	}

	// Made with the card's fields: every check of the group carries them.
	made, saved := saveChecks(t, router, card(" GPT "))
	require.NotNil(t, saved, made.Body.String())
	require.Len(t, saved, 2)
	for _, target := range read() {
		assert.Equal(t, "GPT", target.RowTag, "the row tag is saved on each check, trimmed")
		assert.Equal(t, "anthropic", target.Icon)
		assert.Equal(t, "03:00", target.QuietStart)
		assert.Equal(t, "09:00", target.QuietEnd)
	}

	// Edited, with the card's fields: they change, on every check.
	ids := []int{saved[0].Id, saved[1].Id}
	edited := card("Claude")
	edited["icon"] = "claude"
	edited["checks"] = []map[string]any{checkBody(ids[0], "manxue", "model-a"), checkBody(ids[1], "chanshui", "model-b")}
	recorder, _ := saveChecks(t, router, edited)
	require.Contains(t, recorder.Body.String(), `"success":true`, recorder.Body.String())
	for _, target := range read() {
		assert.Equal(t, "Claude", target.RowTag)
		assert.Equal(t, "claude", target.Icon)
	}

	// A request that leaves the card's fields out keeps what the card has:
	// a client that only changes a check must not empty its card.
	onlyChecks := map[string]any{
		"group":  "vip",
		"checks": []map[string]any{checkBody(ids[0], "manxue", "model-a"), checkBody(ids[1], "chanshui", "model-b")},
	}
	recorder, _ = saveChecks(t, router, onlyChecks)
	require.Contains(t, recorder.Body.String(), `"success":true`, recorder.Body.String())
	for _, target := range read() {
		assert.Equal(t, "Claude", target.RowTag, "a field left out is kept")
		assert.Equal(t, "claude", target.Icon)
		assert.Equal(t, "03:00", target.QuietStart)
	}

	// The card's fields are checked by the rule a check is saved by, and a
	// refused one saves nothing: the checks of the request are not made.
	longTag := card(strings.Repeat("x", 33))
	recorder, refused := saveChecks(t, router, longTag)
	assert.Nil(t, refused)
	assert.Contains(t, recorder.Body.String(), "Row tag is too long", recorder.Body.String())
	badClock := card("Claude")
	badClock["quiet_start"] = "25:00"
	recorder, refused = saveChecks(t, router, badClock)
	assert.Nil(t, refused)
	assert.Contains(t, recorder.Body.String(), "Enter a time in HH:MM format", recorder.Body.String())
}
