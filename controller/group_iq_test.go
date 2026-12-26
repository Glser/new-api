package controller

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// A fake detection service for the token-lifecycle tests: the chanshui fake
// with its submission held open until the test has read the token.
func startHeldChanshuiProvider(t *testing.T) (*fakeChanshuiProvider, chan struct{}) {
	t.Helper()
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	release := make(chan struct{})
	provider.holdSubmit = release
	return provider, release
}

// waitForChanshuiSubmit blocks until the gateway has submitted a check.
func waitForChanshuiSubmit(t *testing.T, provider *fakeChanshuiProvider) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if key := provider.submitKey.Load(); key != nil && *key != "" {
			return *key
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the gateway did not submit a check to the provider")
	return ""
}

func setupGroupIQTest(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	originalRatios := ratio_setting.GroupRatio2JSONString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalMonitor := *operation_setting.GetMonitorSetting()
	originalServerAddress := system_setting.ServerAddress
	t.Cleanup(func() {
		system_setting.GetFetchSetting().EnableSSRFProtection = true
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		*operation_setting.GetMonitorSetting() = originalMonitor
		system_setting.ServerAddress = originalServerAddress
	})
	service.InitHttpClient()

	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.User{}, &model.Vendor{}, &model.GroupIQTarget{}, &model.GroupIQRun{}, &model.PerfMetric{}, &model.GroupPerfSecond{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Group: "default"}).Error)
	return db
}

// groupIQTestTarget is a target checked by chanshui. providerEndpoint is
// where its fake is listening.
func groupIQTestTarget(providerEndpoint string) *model.GroupIQTarget {
	return &model.GroupIQTarget{
		Group: "vip", ModelName: "some-model-only-this-gateway-serves",
		IntervalMinutes: 60, ProviderEndpoint: providerEndpoint, Enabled: true,
		Provider: model.GroupIQProviderChanshui, Scope: model.GroupIQScopeReasoning,
	}
}

// ptrString copies a string into a fresh pointer, for request fields a nil of
// which means "leave the target as it is".
func ptrString(value string) *string {
	return &value
}

// groupIQTestRequest is a valid request for a chanshui target, as the console
// sends one. Tests change the field they are checking.
func groupIQTestRequest() groupIQTargetRequest {
	return groupIQTargetRequest{
		Group: "vip", Provider: model.GroupIQProviderChanshui, Scope: model.GroupIQScopeReasoning,
		ModelName: "some-model-only-this-gateway-serves", IntervalMinutes: 60, ProviderEndpoint: "https://chanshui.dev",
	}
}

// A key typed in for one check is handed to the provider as it was typed, and
// nothing about it reaches the database: no token row is created for it.
func TestGroupIQCheckRunsWithTypedInKeyAndStoresNothing(t *testing.T) {
	db := setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	target := groupIQTestTarget(provider.server.URL)
	require.NoError(t, target.Insert())

	const typedKey = "sk-typed-in-for-one-check-0123456789"
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Key: typedKey})

	require.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status)
	assert.Equal(t, typedKey, *provider.submitKey.Load(), "the provider is given the key that was typed in")
	var tokens int64
	require.NoError(t, db.Model(&model.Token{}).Count(&tokens).Error)
	assert.Zero(t, tokens, "a typed-in key creates no token, live or deleted")
}

// Without an issued token and without a typed-in key there is nothing to run a
// check with, and the provider must not be called.
func TestGroupIQCheckWithoutAnyKeyStopsBeforeTheProvider(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	target := groupIQTestTarget(provider.server.URL)
	require.NoError(t, target.Insert())

	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{})

	require.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	assert.ErrorIs(t, outcome.Err, service.ErrGroupIQNoCredential)
	assert.Nil(t, provider.submitKey.Load(), "no key exists, so nothing is submitted")
}

// The key typed in for a check waits in memory under an id the task names. Only
// the check it was typed for takes it, and only the request that parked it may
// drop it.
func TestGroupIQTypedInKeyIsTakenOnlyByItsOwnCheck(t *testing.T) {
	ref := service.GroupIQHoldManualKey("sk-first-0123456789")

	// Another check, or one queued without a key, finds nothing and leaves the
	// parked key where it is.
	key, ok := service.TakeGroupIQManualKey("some-other-check")
	assert.False(t, ok)
	assert.Empty(t, key)

	// A refused request cannot drop a key it did not park.
	service.GroupIQDropManualKey("some-other-check")
	key, ok = service.TakeGroupIQManualKey(ref)
	require.True(t, ok)
	assert.Equal(t, "sk-first-0123456789", key)

	// One key runs one check.
	_, ok = service.TakeGroupIQManualKey(ref)
	assert.False(t, ok)

	// A key whose task could not be created is dropped by the request that
	// parked it.
	service.GroupIQHoldManualKey("sk-refused-0123456789")
	service.GroupIQDropManualKey("not-the-id")
	_, ok = service.TakeGroupIQManualKey("not-the-id")
	assert.False(t, ok, "an unknown id never takes a key")
}

// What a typed-in key may look like: a gateway key, and nothing that could
// break a header or a request line.
func TestGroupIQTypedInKeyIsChecked(t *testing.T) {
	key, err := service.NormalizeGroupIQManualKey("  sk-abc_DEF.123  ")
	require.NoError(t, err)
	assert.Equal(t, "sk-abc_DEF.123", key, "surrounding whitespace is not part of the key")

	for _, bad := range []string{"", "   ", "has space", "line\nbreak", "sk:key", "键", strings.Repeat("k", service.GroupIQManualKeyMax+1)} {
		_, err := service.NormalizeGroupIQManualKey(bad)
		assert.ErrorIs(t, err, service.ErrGroupIQManualKeyInvalid, "%q", bad)
	}
}

// The task that runs a typed-in key names only the id of the parked key. The
// task row is stored and listed, so the key itself must never be in it.
func TestGroupIQTriggerStoresNoKeyInTheTask(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	target := groupIQTestTarget("https://chanshui.dev")
	require.NoError(t, target.Insert())

	router := gin.New()
	router.POST("/check/:id", func(c *gin.Context) {
		c.Params = append(c.Params, gin.Param{Key: "id", Value: strconv.Itoa(target.Id)})
		TriggerGroupIQCheck(c)
	})
	router.POST("/check", TriggerGroupIQCheck)

	const typedKey = "sk-typed-in-for-one-check-0123456789"
	body, _ := json.Marshal(map[string]string{"api_key": typedKey})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/check/"+strconv.Itoa(target.Id), bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), typedKey, "the response does not echo the key")

	var tasks []*model.SystemTask
	require.NoError(t, db.Find(&tasks).Error)
	require.Len(t, tasks, 1)
	var stored groupIQTaskPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &stored))
	assert.NotEmpty(t, stored.ManualKeyRef, "the task names the parked key by id")
	assert.NotContains(t, tasks[0].Payload, typedKey, "the stored task does not contain the key")

	// The parked key is the one that was typed in, and taking it empties the slot.
	key, ok := service.TakeGroupIQManualKey(stored.ManualKeyRef)
	require.True(t, ok)
	assert.Equal(t, typedKey, key)

	// A key is for one group: "check everything" with a key is refused before
	// a task is created, so it parks nothing either. A refusal is an ordinary
	// business error here: HTTP 200 with success false.
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/check", bytes.NewReader(body)))
	assert.Equal(t, http.StatusOK, recorder.Code)
	var refused struct {
		Success bool `json:"success"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &refused))
	assert.False(t, refused.Success, "a typed-in key cannot be used for every group at once")
	var taskCount int64
	require.NoError(t, db.Model(&model.SystemTask{}).Count(&taskCount).Error)
	assert.Equal(t, int64(1), taskCount)
	_, ok = service.TakeGroupIQManualKey(stored.ManualKeyRef)
	assert.False(t, ok, "the refused request left no key behind")
}

func TestGroupIQCheckIssuesAndDestroysScopedToken(t *testing.T) {
	db := setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	target := groupIQTestTarget(provider.server.URL)
	require.NoError(t, target.Insert())
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})

	require.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status)
	require.Equal(t, 3, outcome.Provider.OK)
	require.Equal(t, "aud_1", outcome.Provider.ProviderRecordID)

	// The token handed to the provider is scoped to one group and one model.
	submitted := *provider.submitKey.Load()
	require.NotEmpty(t, submitted)
	var token model.Token
	require.NoError(t, db.Unscoped().Order("id desc").First(&token).Error)
	assert.Equal(t, "group-iq:vip:some-model-only-this-gateway-serves", token.Name)
	assert.True(t, token.UnlimitedQuota)
	assert.True(t, token.ModelLimitsEnabled)
	assert.Equal(t, "some-model-only-this-gateway-serves", token.ModelLimits)
	assert.Equal(t, "vip", token.Group)
	assert.Equal(t, 1, token.UserId)
	assert.LessOrEqual(t, token.ExpiredTime, common.GetTimestamp(), "a destroyed token is already expired")
	assert.NotNil(t, token.DeletedAt.Time, "the detection token must be destroyed after the check")
	// Tokens are soft-deleted, so the row survives; its key must not.
	assert.NotEqual(t, submitted, token.Key, "the key must not survive in the soft-deleted row")
	var keyRows int64
	require.NoError(t, db.Unscoped().Model(&model.Token{}).Where("key = ?", submitted).Count(&keyRows).Error)
	assert.Zero(t, keyRows, "no row keeps the key that was handed to the provider")

	// The gateway root is what the provider was told to call back.
	assert.Equal(t, operation_setting.GroupIQDefaultGatewayAddress, (*provider.submitBody.Load())["base_url"])

	// No copy of the key is kept in a result row.
	var persisted int64
	require.NoError(t, db.Model(&model.GroupIQRun{}).Where("error_detail LIKE ?", "%"+submitted+"%").Count(&persisted).Error)
	assert.Zero(t, persisted)
}

func TestGroupIQCheckDestroysTokenWhenProviderRejects(t *testing.T) {
	db := setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	provider.submitStatus = http.StatusBadRequest
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	target := groupIQTestTarget(provider.server.URL)
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})

	require.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	assert.ErrorIs(t, outcome.Err, service.ErrGroupIQProviderRejected)

	// The provider refused the check, and the token issued for it is gone.
	submitted := *provider.submitKey.Load()
	require.NotEmpty(t, submitted)
	var live int64
	require.NoError(t, db.Unscoped().Model(&model.Token{}).Where("key = ? AND deleted_at IS NULL", submitted).Count(&live).Error)
	assert.Zero(t, live)
	var keyRows int64
	require.NoError(t, db.Unscoped().Model(&model.Token{}).Where("key = ?", submitted).Count(&keyRows).Error)
	assert.Zero(t, keyRows, "the key is wiped even when the provider refuses the check")
	// The provider's error text is dropped, because it can echo the key.
	assert.NotContains(t, outcome.Err.Error(), submitted)
}

// The lifetime bound is checked while the key is live: once the check ends the
// token is destroyed and its expiry is overwritten. The fake provider holds the
// submission open until the test has read the token.
func TestGroupIQIssuedTokenIsShortLivedAndScoped(t *testing.T) {
	db := setupGroupIQTest(t)
	provider, release := startHeldChanshuiProvider(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	target := groupIQTestTarget(provider.server.URL)
	require.NoError(t, target.Insert())
	before := common.GetTimestamp()
	done := make(chan service.GroupIQOutcome, 1)
	go func() {
		done <- service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})
	}()

	submitted := waitForChanshuiSubmit(t, provider)
	require.True(t, before <= common.GetTimestamp())
	var token model.Token
	// While the check runs the key is live, so a normal query finds it.
	require.NoError(t, db.Where("key = ?", submitted).First(&token).Error)
	assert.True(t, token.DeletedAt.Time.IsZero(), "the token is not deleted while the check runs")
	assert.Greater(t, token.ExpiredTime, before, "the key works for the check")
	assert.LessOrEqual(t, token.ExpiredTime, common.GetTimestamp()+int64((30*time.Minute).Seconds()), "and for at most 30 minutes in total")
	assert.True(t, token.UnlimitedQuota)
	assert.Equal(t, "vip", token.Group)
	assert.Equal(t, "some-model-only-this-gateway-serves", token.ModelLimits)

	close(release)
	outcome := <-done
	assert.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status)
	var live int64
	require.NoError(t, db.Model(&model.Token{}).Where("key = ?", submitted).Count(&live).Error)
	assert.Zero(t, live, "the key is gone once the check ends")
}

func TestGroupIQRefusesGroupTheRootUserCannotUse(t *testing.T) {
	setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"secret":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default"}`))

	assert.False(t, service.GroupIQGroupUsableByRoot("secret"))
	assert.True(t, service.GroupIQGroupUsableByRoot("default"))

	target := groupIQTestTarget("https://provider.invalid")
	target.Group = "secret"
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})
	assert.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Count(&count).Error)
	assert.Zero(t, count, "no token is issued for a group the root user cannot use")
}

func TestGroupIQScheduledPassLimitsAfterGrouping(t *testing.T) {
	db := setupGroupIQTest(t)
	addTarget := func(group, provider string) {
		t.Helper()
		target := groupIQTestTarget("https://provider.invalid")
		target.Group, target.Provider, target.ModelName = group, provider, provider+"-model"
		target.QuietStart, target.QuietEnd = "00:00", "00:00"
		require.NoError(t, db.Create(target).Error)
	}
	addTarget("vip", model.GroupIQProviderChanshui)
	addTarget("vip", model.GroupIQProviderManxue)

	targets, err := groupIqTargetsForPass(groupIQTaskPayload{})
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, model.GroupIQProviderChanshui, targets[0].Provider)

	// Multiple checks in the first group must only use one slot in the pass.
	for i := range groupIQMaxPerPass {
		addTarget("group-"+strconv.Itoa(i), model.GroupIQProviderChanshui)
	}
	targets, err = groupIqTargetsForPass(groupIQTaskPayload{})
	require.NoError(t, err)
	require.Len(t, targets, groupIQMaxPerPass)
	assert.Equal(t, "group-"+strconv.Itoa(groupIQMaxPerPass-2), targets[len(targets)-1].Group)
}

func TestGroupIqTargetsDueOnlyAfterOwnInterval(t *testing.T) {
	db := setupGroupIQTest(t)
	now := common.GetTimestamp()
	// A target is due once its interval has passed since its group was last
	// checked, which GroupRunAt records.
	early := &model.GroupIQTarget{Group: "a", ProviderModelID: "m", ModelName: "a", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true, GroupRunAt: now - 3601}
	recent := &model.GroupIQTarget{Group: "b", ProviderModelID: "m", ModelName: "b", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true, GroupRunAt: now - 60}
	never := &model.GroupIQTarget{Group: "c", ProviderModelID: "m", ModelName: "c", Effort: "high", Runs: 1, IntervalMinutes: 10, ProviderEndpoint: "https://p.invalid", Enabled: true}
	paused := &model.GroupIQTarget{Group: "d", ProviderModelID: "m", ModelName: "d", Effort: "high", Runs: 1, IntervalMinutes: 10, ProviderEndpoint: "https://p.invalid", Enabled: false}
	for _, target := range []*model.GroupIQTarget{early, recent, never, paused} {
		target.QuietStart, target.QuietEnd = "00:00", "00:00"
		require.NoError(t, db.Create(target).Error)
	}

	due, err := model.DueGroupIQTargets(now)
	require.NoError(t, err)
	groups := make([]string, 0, len(due))
	for _, target := range due {
		groups = append(groups, target.Group)
	}
	// Overdue and never-checked targets are due; recently checked and paused ones are not.
	assert.ElementsMatch(t, []string{"a", "c"}, groups)
	dueNow, err := model.HasDueGroupIQTargets(now)
	require.NoError(t, err)
	assert.True(t, dueNow)

	// Stamping a run start moves a target out of the due set for one interval.
	started, err := model.MarkGroupIQTargetRunStart(never, false, now)
	require.NoError(t, err)
	require.True(t, started)
	due, err = model.DueGroupIQTargets(now)
	require.NoError(t, err)
	assert.Len(t, due, 1)
	assert.Equal(t, "a", due[0].Group)

	// The scheduler only wakes the handler while something is due, so an idle
	// board creates no task rows.
	for _, target := range []*model.GroupIQTarget{early, never} {
		_, err = model.MarkGroupIQTargetRunStart(target, true, now)
		require.NoError(t, err)
	}
	dueNow, err = model.HasDueGroupIQTargets(now)
	require.NoError(t, err)
	assert.False(t, dueNow)
	assert.False(t, groupIQHandler{}.Enabled())
}

func TestGroupIQTargetValidation(t *testing.T) {
	setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"auto":1}`))

	request := groupIQTestRequest()
	require.NoError(t, validateGroupIQTarget(&request, ""))
	audit := groupIQTestRequest()
	audit.Scope = model.GroupIQScopeAudit
	require.NoError(t, validateGroupIQTarget(&audit, ""))

	// The address is the service's own. A request cannot send a key to an
	// address of its choosing, whatever it puts in the address field.
	changed := groupIQTestRequest()
	changed.ProviderEndpoint = "https://attacker.example"
	require.NoError(t, validateGroupIQTarget(&changed, ""))
	assert.Equal(t, "https://chanshui.dev", changed.ProviderEndpoint)

	// A row tag is trimmed, kept short, and a nil one leaves the target alone.
	tagged := groupIQTestRequest()
	tagged.RowTag = ptrString("  claude  ")
	require.NoError(t, validateGroupIQTarget(&tagged, ""))
	assert.Equal(t, "claude", *tagged.RowTag)
	tagged.RowTag = ptrString(strings.Repeat("x", 33))
	assert.Error(t, validateGroupIQTarget(&tagged, ""), "a row tag has to fit its column")
	untagged := groupIQTestRequest()
	untagged.RowTag = nil
	require.NoError(t, validateGroupIQTarget(&untagged, ""))

	cases := map[string]func(request *groupIQTargetRequest){
		"unknown group":      func(request *groupIQTargetRequest) { request.Group = "nope" },
		"auto group":         func(request *groupIQTargetRequest) { request.Group = "auto" },
		"no provider":        func(request *groupIQTargetRequest) { request.Provider = "" },
		"retired provider":   func(request *groupIQTargetRequest) { request.Provider = model.GroupIQProviderZtest },
		"unknown provider":   func(request *groupIQTargetRequest) { request.Provider = "https://some.other.example" },
		"no scope":           func(request *groupIQTargetRequest) { request.Scope = "" },
		"unknown scope":      func(request *groupIQTargetRequest) { request.Scope = "everything" },
		"model too long":     func(request *groupIQTargetRequest) { request.ModelName = strings.Repeat("m", 256) },
		"interval too short": func(request *groupIQTargetRequest) { request.IntervalMinutes = 1 },
		"interval too long":  func(request *groupIQTargetRequest) { request.IntervalMinutes = 60 * 24 * 31 },
		"chanshui without model": func(request *groupIQTargetRequest) {
			request.ModelName = ""
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			request := groupIQTestRequest()
			change(&request)
			assert.Error(t, validateGroupIQTarget(&request, ""))
		})
	}
}

// A group the root account cannot route through can never be checked, so it is
// refused when a target is added or moved to it. A target keeps its own group
// editable even after that group becomes unusable, or it could not be paused.
func TestGroupIQTargetRefusesGroupTheRootCannotUse(t *testing.T) {
	setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default"}`))
	request := groupIQTestRequest()
	request.Group = "vip"

	assert.Error(t, validateGroupIQTarget(&request, ""), "a new target cannot use an unusable group")
	assert.Error(t, validateGroupIQTarget(&request, "default"), "a target cannot move to an unusable group")
	assert.NoError(t, validateGroupIQTarget(&request, "vip"), "a target keeps its own group editable")

	// Once the root account can use the group, a new target is accepted.
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	assert.NoError(t, validateGroupIQTarget(&request, ""))
}

func TestGroupIQBoardHidesGroupsAUserCannotUse(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"secret":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	for _, group := range []string{"default", "vip", "secret"} {
		require.NoError(t, db.Create(&model.GroupIQTarget{Group: group, ModelName: "m", IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true}).Error)
	}

	// The same model has different traffic in each group. Cards must show the
	// rates for their own group even when both targets are visible together.
	second := time.Now().Unix() - 1
	require.NoError(t, model.SaveGroupPerfSeconds([]model.GroupPerfSecond{
		{Group: "default", Writer: "test", BucketTs: second, RequestCount: 10, SuccessCount: 9, HitInputTokens: 100, CacheReadTokens: 80},
		{Group: "vip", Writer: "test", BucketTs: second, RequestCount: 10, SuccessCount: 4, HitInputTokens: 100, CacheReadTokens: 20},
	}))

	router := gin.New()
	router.GET("/board", func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleCommonUser)
		c.Set("group", "default")
		GetGroupIQBoard(c)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/board", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	type slice struct {
		StartTs      int64    `json:"start_ts"`
		Availability *float64 `json:"availability"`
		CacheHitRate *float64 `json:"cache_hit_rate"`
		Requests     int64    `json:"requests"`
	}
	var response struct {
		Data struct {
			Targets []*model.GroupIQTarget `json:"targets"`
			Window  map[string]slice       `json:"window_figures"`
			Strip   map[string][]slice     `json:"strip"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	groups := make([]string, 0, len(response.Data.Targets))
	for _, target := range response.Data.Targets {
		groups = append(groups, target.Group)
	}
	assert.Equal(t, []string{"default", "vip"}, groups, "a regular user must not learn about groups they cannot use")

	require.Len(t, response.Data.Targets, 2)
	require.Len(t, response.Data.Window, 2)
	require.Len(t, response.Data.Strip, 2)
	for _, target := range response.Data.Targets {
		id := strconv.Itoa(target.Id)
		window, shown := response.Data.Window[id]
		require.True(t, shown, "group %s has the figures of its status window", target.Group)
		// A block is a slice that holds a request: one was written, so the
		// group's strip is one block long, not padded out to the full count.
		require.Len(t, response.Data.Strip[id], 1, "group %s has a block for each slice that holds a request", target.Group)
		// The card's state badge reads the window as a whole.
		require.NotNil(t, target.Availability)
		assert.Equal(t, window.Availability, target.Availability)
		switch target.Group {
		case "default":
			assert.Equal(t, 90.0, *target.Availability)
			assert.Equal(t, 80.0, *window.CacheHitRate)
		case "vip":
			assert.Equal(t, 40.0, *target.Availability)
			assert.Equal(t, 20.0, *window.CacheHitRate)
		}
		// The traffic was written one second ago, so it lies in the slice that
		// is under way, which is the strip's only and newest block.
		newest := response.Data.Strip[id][0]
		assert.Equal(t, int64(10), newest.Requests)
		require.NotNil(t, newest.Availability)
		assert.Equal(t, *target.Availability, *newest.Availability)
		assert.LessOrEqual(t, newest.StartTs, second, "the block began before the request that is in it")
		assert.Greater(t, newest.StartTs+perfmetrics.GroupRateSliceSeconds, second, "and ends after it")
	}
	assert.NotContains(t, response.Data.Window, "secret", "a group the user cannot use has no figures in the response")
	assert.NotContains(t, response.Data.Strip, "secret", "a group the user cannot use has no slices in the response")

	var hidden struct {
		Data struct {
			History map[string]json.RawMessage `json:"history"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &hidden))
	// "secret" is created last, so it is the third target.
	assert.NotContains(t, hidden.Data.History, "3", "the history of a hidden group must not be returned either")
}

func TestGroupIQReportVisibility(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	target := model.GroupIQTarget{Group: "default", ProviderModelID: "m"}
	require.NoError(t, db.Create(&target).Error)
	hidden := model.GroupIQTarget{Group: "private", ProviderModelID: "m"}
	require.NoError(t, db.Create(&hidden).Error)
	for _, group := range []string{"default", "private"} {
		require.NoError(t, db.Create(&model.GroupIQRun{TargetId: target.Id, Group: group}).Error)
	}
	router := gin.New()
	router.GET("/:id/runs", func(c *gin.Context) {
		c.Set("role", common.RoleCommonUser)
		c.Set("group", "default")
		GetGroupIQRuns(c)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+strconv.Itoa(target.Id)+"/runs", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var payload struct{ Data []model.GroupIQRun }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	require.Len(t, payload.Data, 1)
	require.Equal(t, "default", payload.Data[0].Group)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+strconv.Itoa(hidden.Id)+"/runs", nil))
	require.Equal(t, http.StatusNotFound, response.Code)
}

// The board cards draw a strip of a target's recent checks. It needs the newest
// checks oldest first, capped at the strip's width.
func TestGroupIQBoardReturnsRecentHistoryPerTarget(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	target := model.GroupIQTarget{Group: "default", ProviderModelID: "m", ModelName: "m", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true}
	require.NoError(t, db.Create(&target).Error)
	other := model.GroupIQTarget{Group: "vip", ProviderModelID: "m", ModelName: "m", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true}
	require.NoError(t, db.Create(&other).Error)
	for index := 0; index < model.GroupIQHistorySlots+4; index++ {
		run := model.GroupIQRun{TargetId: target.Id, Group: target.Group, ModelName: "m", Status: model.GroupIQRunStatusSucceeded, OK: 1, CreatedAt: int64(1000 + index)}
		if index == model.GroupIQHistorySlots+3 {
			// The newest check of all is still in progress.
			run.Status = model.GroupIQRunStatusRunning
		}
		require.NoError(t, db.Create(&run).Error)
	}
	require.NoError(t, db.Create(&model.GroupIQRun{TargetId: other.Id, Group: other.Group, ModelName: "m", Status: model.GroupIQRunStatusFailed, CreatedAt: 5}).Error)

	router := gin.New()
	router.GET("/board", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", common.RoleRootUser)
		GetGroupIQBoard(c)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/board", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	var response struct {
		Data struct {
			History map[int][]*model.GroupIQRun `json:"history"`
			Runs    []*model.GroupIQRun         `json:"runs"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))

	strips := response.Data.History[target.Id]
	require.Len(t, strips, model.GroupIQHistorySlots, "a strip holds the newest checks up to its width")
	for index := 1; index < len(strips); index++ {
		assert.Less(t, strips[index-1].CreatedAt, strips[index].CreatedAt, "the strip reads oldest to newest")
	}
	assert.Equal(t, model.GroupIQRunStatusRunning, strips[len(strips)-1].Status, "the newest check comes last")
	assert.Equal(t, int64(1004), strips[0].CreatedAt, "the four checks older than the strip are left out")
	require.Len(t, response.Data.History[other.Id], 1, "a target's history is its own, not shared with a target checked more often")
	assert.Len(t, response.Data.Runs, 2, "the latest result of every target is still returned on its own")
}

// The configuration form reads the options by key. A provider whose entry is
// missing a field the form needs could not be picked, so no target could ever
// be added for it.
func TestGroupIQQuietHours(t *testing.T) {
	db := setupGroupIQTest(t)
	target := model.GroupIQTarget{Group: "vip", ModelName: "m", Enabled: true}
	require.NoError(t, db.Create(&target).Error)
	assert.Equal(t, "02:00", target.QuietStart)
	assert.Equal(t, "08:00", target.QuietEnd)
	for _, tc := range []struct {
		start, end, utc string
		allowed         bool
	}{
		{"02:00", "08:00", "17:59", true}, {"02:00", "08:00", "18:00", false},
		{"02:00", "08:00", "23:59", false}, {"02:00", "08:00", "00:00", true},
		{"23:45", "06:15", "15:45", false}, {"23:45", "06:15", "22:14", false},
		{"23:45", "06:15", "22:15", true}, {"00:00", "00:00", "18:15", true},
	} {
		target.QuietStart, target.QuietEnd = tc.start, tc.end
		require.NoError(t, target.Update())
		now, err := time.Parse("2006-01-02 15:04", "2026-12-05 "+tc.utc)
		require.NoError(t, err)
		due, err := model.HasDueGroupIQTargets(now.Unix())
		require.NoError(t, err)
		assert.Equal(t, tc.allowed, due, tc)
	}
	// A manual check starts whatever the clock and the quiet hours say.
	lastCase, err := time.Parse("2006-01-02 15:04", "2026-12-05 18:15")
	require.NoError(t, err)
	started, err := model.MarkGroupIQTargetRunStart(&target, true, lastCase.Unix())
	require.NoError(t, err)
	require.True(t, started)
}

func TestGroupIQTargetsAllowDifferentCustomModelsWithinAGroup(t *testing.T) {
	setupGroupIQTest(t)
	for _, name := range []string{"custom-a", "custom-b"} {
		target := model.GroupIQTarget{Group: "vip", ModelName: name, Provider: model.GroupIQProviderChanshui}
		require.NoError(t, target.Insert())
	}
	duplicate := model.GroupIQTarget{Group: "vip", ModelName: "custom-a", Provider: model.GroupIQProviderChanshui}
	require.Error(t, duplicate.Insert())
}

func TestGroupIQOptionsMatchTheConsoleForm(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, db.AutoMigrate(&model.Ability{}))
	for _, a := range []model.Ability{
		{Group: "vip", Model: "custom-alias", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "custom-alias", ChannelId: 2, Enabled: true},
		{Group: "default", Model: "other-model", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "disabled", ChannelId: 3, Enabled: false},
	} {
		require.NoError(t, db.Create(&a).Error)
	}
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"svip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	router := gin.New()
	router.GET("/options", GetGroupIQOptions)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/options", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	var response struct {
		Success bool `json:"success"`
		Data    struct {
			ModelsByGroup   map[string][]string `json:"models_by_group"`
			DefaultProvider string              `json:"default_provider"`
			DefaultScope    string              `json:"default_scope"`
			Providers       []map[string]any    `json:"providers"`
			Gateway         string              `json:"gateway_address"`
			MinInterval     int                 `json:"min_interval"`
			MaxInterval     int                 `json:"max_interval"`
			Checkable       map[string]bool     `json:"checkable"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)

	assert.Equal(t, map[string][]string{"vip": {"custom-alias"}, "default": {"other-model"}}, response.Data.ModelsByGroup)

	// Every service a target can name is offered, and nothing else is.
	require.Len(t, response.Data.Providers, 2, "ztest is retired; chanshui and manxue are the services offered")
	byName := make(map[string]map[string]any, len(response.Data.Providers))
	for _, provider := range response.Data.Providers {
		byName[provider["name"].(string)] = provider
	}
	chanshui := byName[model.GroupIQProviderChanshui]
	require.NotNil(t, chanshui)
	assert.Equal(t, service.GroupIQProviderAddress(model.GroupIQProviderChanshui), chanshui["address"], "the form shows where the service lives")
	chanshuiModels, _ := chanshui["models"].([]any)
	assert.Empty(t, chanshuiModels, "chanshui takes any model name, so the form offers a free text field")
	chanshuiScopes, _ := chanshui["scopes"].([]any)
	assert.Len(t, chanshuiScopes, 2, "chanshui measures reasoning alone or a whole audit")

	manxue := byName[model.GroupIQProviderManxue]
	require.NotNil(t, manxue)
	assert.Equal(t, service.GroupIQProviderAddress(model.GroupIQProviderManxue), manxue["address"])
	manxueScopes, _ := manxue["scopes"].([]any)
	assert.Len(t, manxueScopes, 1, "manxue measures reasoning only")
	manxueModels, _ := manxue["models"].([]any)
	assert.Empty(t, manxueModels, "manxue takes any model name the gateway serves")

	assert.Equal(t, model.GroupIQProviderChanshui, response.Data.DefaultProvider)
	assert.Equal(t, model.GroupIQScopeReasoning, response.Data.DefaultScope)

	assert.Equal(t, groupIQMinIntervalMinutes, response.Data.MinInterval)
	assert.Equal(t, groupIQMaxIntervalMinutes, response.Data.MaxInterval)
	assert.Equal(t, operation_setting.GroupIQDefaultGatewayAddress, response.Data.Gateway)
	assert.True(t, response.Data.Checkable["vip"], "a group the root account can use is checkable")
	assert.False(t, response.Data.Checkable["svip"], "a group the root account cannot use is not")
}

// Renaming and deleting a group rewrite every table that names the group. That
// code quotes the reserved column name per database, so it needs the real
// bootstrap rather than the hand-opened database of setupGroupIQTest.
func TestGroupRenameAndDeleteCarryDetectionTargets(t *testing.T) {
	setupGroupIQTest(t)
	t.Setenv("SQL_DSN", "local")
	sqlitePath := t.TempDir() + "/group-iq.db"
	previousSQLitePath := common.SQLitePath
	common.SQLitePath = sqlitePath
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	t.Cleanup(func() {
		require.NoError(t, model.CloseDB())
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousMaster
	})

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"svip":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip","svip":"svip"}`))
	model.InitOptionMap()
	// The option map loader overwrites the in-memory ratios with whatever is
	// stored, so the groups under test are created after it.
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"svip":1,"vip":1}`))
	// Restore the option map afterwards: other tests in this package read it.
	t.Cleanup(func() { common.OptionMap = map[string]string{} })

	target := &model.GroupIQTarget{Group: "vip", ProviderModelID: "m", ModelName: "m", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true}
	require.NoError(t, db.Create(target).Error)
	require.NoError(t, db.Create(&model.GroupIQRun{TargetId: target.Id, Group: "vip", ModelName: "m", ProviderModelID: "m", Effort: "high", Status: model.GroupIQRunStatusSucceeded, Trigger: "manual", Planned: 1, OK: 1}).Error)

	originalRecovery := model_setting.GetGeminiSettings().AntiTruncationGroups
	originalClaudeRecovery := model_setting.GetClaudeSettings().AntiTruncationGroups
	t.Cleanup(func() { model_setting.GetGeminiSettings().AntiTruncationGroups = originalRecovery })
	t.Cleanup(func() { model_setting.GetClaudeSettings().AntiTruncationGroups = originalClaudeRecovery })
	require.NoError(t, model.UpdateOption(model_setting.GeminiAntiTruncationGroupsOption, `["vip","svip"]`))
	require.NoError(t, model.UpdateOption(model_setting.ClaudeAntiTruncationGroupsOption, `["vip","svip"]`))
	require.NoError(t, model.RenameManagedGroup("vip", "premium"))
	assert.Equal(t, []string{"premium", "svip"}, model_setting.GetGeminiSettings().AntiTruncationGroups)
	assert.Equal(t, []string{"premium", "svip"}, model_setting.GetClaudeSettings().AntiTruncationGroups)
	var renamed model.GroupIQTarget
	require.NoError(t, db.First(&renamed, target.Id).Error)
	assert.Equal(t, "premium", renamed.Group)
	var stale int64
	require.NoError(t, db.Model(&model.GroupIQTarget{}).Where(&model.GroupIQTarget{Group: "vip"}).Count(&stale).Error)
	assert.Zero(t, stale)

	_, err := model.DeleteManagedGroup("premium", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"svip"}, model_setting.GetGeminiSettings().AntiTruncationGroups)
	assert.Equal(t, []string{"svip"}, model_setting.GetClaudeSettings().AntiTruncationGroups)
	var targets, runs int64
	require.NoError(t, db.Model(&model.GroupIQTarget{}).Where(&model.GroupIQTarget{Group: "premium"}).Count(&targets).Error)
	require.NoError(t, db.Model(&model.GroupIQRun{}).Where(&model.GroupIQRun{Group: "premium"}).Count(&runs).Error)
	assert.Zero(t, targets)
	assert.Zero(t, runs)
}

func TestGroupIQRetentionKeepsNewestRunPerTarget(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, db.Create(&model.GroupIQTarget{Group: "vip", ProviderModelID: "m", ModelName: "m", Effort: "high", Runs: 1, IntervalMinutes: 60, ProviderEndpoint: "https://p.invalid", Enabled: true}).Error)
	var target model.GroupIQTarget
	require.NoError(t, db.First(&target).Error)
	now := common.GetTimestamp()
	for _, createdAt := range []int64{now - 100, now - 50, now - 10} {
		require.NoError(t, db.Create(&model.GroupIQRun{TargetId: target.Id, Group: "vip", ModelName: "m", ProviderModelID: "m", Effort: "high", Status: model.GroupIQRunStatusSucceeded, Planned: 1, OK: 1, CreatedAt: createdAt}).Error)
	}

	deleted, err := model.DeleteGroupIQRunsOlderThan(now - 20)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted)
	var remaining int64
	require.NoError(t, db.Model(&model.GroupIQRun{}).Count(&remaining).Error)
	assert.Equal(t, int64(1), remaining, "a target never loses its latest result")
}

// A gateway that stops mid-check leaves its token behind. The next scheduler
// wake destroys it, unless a check is still running somewhere: that check owns
// a live token, possibly on another instance.
func TestGroupIQDestroysTokensLeftByAnInterruptedCheck(t *testing.T) {
	db := setupGroupIQTest(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	stray := &model.Token{
		UserId: 1, Name: "group-iq:vip:left-behind", Key: "sk-left-behind-000000",
		CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(),
		ExpiredTime: common.GetTimestamp() + 1800, UnlimitedQuota: true,
		ModelLimitsEnabled: true, ModelLimits: "m", Group: "vip",
	}
	require.NoError(t, db.Create(stray).Error)

	// While a check is queued, the token may be in use and is left alone.
	active := &model.SystemTask{TaskID: "iq-active", Type: model.SystemTaskTypeGroupIQ, Status: model.SystemTaskStatusRunning}
	require.NoError(t, db.Create(active).Error)
	assert.Zero(t, service.GroupIQDestroyStrayTokens())
	var live int64
	require.NoError(t, db.Model(&model.Token{}).Count(&live).Error)
	assert.Equal(t, int64(1), live, "a token is not destroyed while a check may be using it")

	// The check is over, so the token belongs to nobody.
	require.NoError(t, db.Model(&model.SystemTask{}).Where("id = ?", active.ID).Update("status", model.SystemTaskStatusFailed).Error)
	assert.Equal(t, int64(1), service.GroupIQDestroyStrayTokens())
	require.NoError(t, db.Model(&model.Token{}).Count(&live).Error)
	assert.Zero(t, live)
	var row model.Token
	require.NoError(t, db.Unscoped().First(&row, stray.Id).Error)
	assert.NotEqual(t, "sk-left-behind-000000", row.Key, "the key is wiped from the soft-deleted row")

	// A token an administrator made by hand is not a detection token.
	manual := &model.Token{UserId: 1, Name: "my key", Key: "sk-manual-0000000000000", CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(), ExpiredTime: -1}
	require.NoError(t, db.Create(manual).Error)
	service.GroupIQDestroyStrayTokens()
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", manual.Id).Count(&live).Error)
	assert.Equal(t, int64(1), live, "only detection tokens are swept")

	// A quiet gateway sweeps nothing: a row whose key is already wiped is not
	// reported again, so the log does not repeat itself every wake.
	assert.Zero(t, service.GroupIQDestroyStrayTokens())

	// A row soft-deleted before keys were wiped still holds a working key.
	old := &model.Token{UserId: 1, Name: "group-iq:vip:old", Key: "sk-old-soft-deleted-0000", CreatedTime: 1, AccessedTime: 1, ExpiredTime: common.GetTimestamp() + 1800}
	require.NoError(t, db.Create(old).Error)
	require.NoError(t, db.Delete(old).Error)
	assert.Equal(t, int64(1), service.GroupIQDestroyStrayTokens())
	var oldRow model.Token
	require.NoError(t, db.Unscoped().First(&oldRow, old.Id).Error)
	assert.True(t, strings.HasPrefix(oldRow.Key, "group-iq-destroyed-"), "the old key is wiped")
	var leftover int64
	require.NoError(t, db.Unscoped().Model(&model.Token{}).Where("name LIKE ? AND key LIKE ?", "group-iq:%", "sk-%").Count(&leftover).Error)
	assert.Zero(t, leftover, "no detection key is left anywhere in the table")
}

func TestGroupIQSettings(t *testing.T) {
	setupGroupIQTest(t)
	require.Error(t, operation_setting.ValidateGroupIQRetentionDays("0"))
	require.NoError(t, operation_setting.ValidateGroupIQRetentionDays("30"))

	// The detection services are third parties; the gateway is this site.
	assert.Equal(t, "https://api.oioi.lat", operation_setting.GroupIQDefaultGatewayAddress)
	// Each detection service is reached at its own built-in address. There is
	// no setting for them any more: a service speaks one API, so an address
	// an administrator could type could not be called.
	assert.Equal(t, "https://chanshui.dev", service.GroupIQProviderAddress(model.GroupIQProviderChanshui))
	assert.Equal(t, "", service.GroupIQProviderAddress("unknown"))
	assert.Equal(t, "", service.GroupIQProviderAddress(model.GroupIQProviderZtest), "ztest is retired and has no address any more")
	// A new target starts on the first service of the list.
	assert.Equal(t, model.GroupIQProviderChanshui, model.GroupIQProviders[0])
}

func TestGroupIQGatewayAddressResolution(t *testing.T) {
	setupGroupIQTest(t)
	monitor := operation_setting.GetMonitorSetting()

	// A dedicated detection address wins, and an OpenAI-style "/v1" suffix is dropped.
	system_setting.ServerAddress = "https://system.example"
	monitor.GroupIQGatewayAddress = "https://gateway.example/v1/"
	assert.Equal(t, "https://gateway.example", operation_setting.GroupIQGatewayAddress())

	// Leaving it empty falls back to the system server address.
	monitor.GroupIQGatewayAddress = ""
	assert.Equal(t, "https://system.example", operation_setting.GroupIQGatewayAddress())

	// Nothing configured means no check can run; the token must not be issued.
	system_setting.ServerAddress = ""
	assert.Equal(t, "", operation_setting.GroupIQGatewayAddress())
	target := groupIQTestTarget("https://provider.invalid")
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})
	assert.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	assert.ErrorIs(t, outcome.Err, service.ErrGroupIQNoGatewayAddress)
	var tokens int64
	require.NoError(t, model.DB.Model(&model.Token{}).Count(&tokens).Error)
	assert.Zero(t, tokens)

	// An unreadable dedicated address is ignored rather than sent to the provider.
	system_setting.ServerAddress = "https://system.example"
	monitor.GroupIQGatewayAddress = "not a url"
	assert.Equal(t, "https://system.example", operation_setting.GroupIQGatewayAddress())
	assert.Error(t, operation_setting.ValidateGroupIQGatewayAddress("not a url"))
	assert.NoError(t, operation_setting.ValidateGroupIQGatewayAddress(""))
	assert.NoError(t, operation_setting.ValidateGroupIQGatewayAddress("https://gateway.example/v1"))
}

// A detection service address the outbound policy rejects fails the check
// before any key is issued. The address is a reserved documentation domain,
// which the policy refuses and which routes nowhere, so the check never leaves
// this machine whatever the code under test does.
func TestGroupIQUnreachableProviderIssuesNoToken(t *testing.T) {
	db := setupGroupIQTest(t)
	// With SSRF protection on, a reserved documentation domain is refused.
	system_setting.GetFetchSetting().EnableSSRFProtection = true
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	target := groupIQTestTarget("https://provider.invalid")
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Issued: true})
	assert.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	require.Error(t, outcome.Err)
	assert.Contains(t, outcome.Err.Error(), "detection provider address rejected")

	var tokens int64
	require.NoError(t, db.Model(&model.Token{}).Count(&tokens).Error)
	assert.Zero(t, tokens, "no key is created for a check that cannot be submitted")
}

// A fake chanshui.dev: it records what the gateway submitted, answers a submit
// with 202 and an id, and answers the first poll with a check still running
// and the second with a finished report.
type fakeChanshuiProvider struct {
	server     *httptest.Server
	submitBody atomic.Pointer[map[string]any]
	submitKey  atomic.Pointer[string]
	polls      atomic.Int32
	// submitStatus, when not 202, is what a submit is refused with.
	submitStatus int
	// holdSubmit, when set, keeps the submission open until it is closed, so a
	// test can look at the token while its key is still live.
	holdSubmit chan struct{}
}

// fakeChanshuiReport is a finished reasoning paper as chanshui reports one.
// Three questions were answered and one call failed; the figures are chosen
// so the medians and the score can be asserted exactly.
func fakeChanshuiReport(scope string) string {
	paper := `"complete":false,"done_count":3,"max":100,"paper_max":100,"score":75,"total_questions":4,
		"per_question":[
			{"id":"Q1","max":10,"earned":10,"ms":9000,"metrics":{"Status":200,"Err":"","ThinkingTokens":300,"InputTokens":400,"OutputTokens":900}},
			{"id":"Q2","max":10,"earned":10,"ms":30000,"metrics":{"Status":200,"Err":"","ThinkingTokens":900,"InputTokens":400,"OutputTokens":900}},
			{"id":"Q3","max":10,"earned":5,"ms":15000,"metrics":{"Status":200,"Err":"","ThinkingTokens":600,"InputTokens":400,"OutputTokens":900}},
			{"id":"Q4","max":10,"earned":0,"ms":12,"metrics":{"Status":401,"Err":"HTTP 401 invalid api key","ThinkingTokens":0,"InputTokens":0,"OutputTokens":0}}
		]`
	if scope == model.GroupIQScopeAudit {
		return `{"status":"done","verdict":{"total":{"score":67},"iq":{` + paper + `},"usage":{"total_tokens":34252,"requests":49}}}`
	}
	return `{"status":"done","verdict":{"total":{"score":75},"iq":{` + paper + `},"usage":{"total_tokens":15000,"requests":4}}}`
}

func startFakeChanshuiProvider(t *testing.T, scope string) *fakeChanshuiProvider {
	t.Helper()
	provider := &fakeChanshuiProvider{}
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	spki, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	require.NoError(t, err)
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/seal":
			_ = json.NewEncoder(w).Encode(map[string]any{"spki": spki})
		case r.Method == http.MethodPost && r.URL.Path == "/api/detect":
			var envelope struct {
				V          int
				EK, IV, CT []byte
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&envelope))
			require.Equal(t, 1, envelope.V)
			key, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, privateKey, envelope.EK, nil)
			require.NoError(t, err)
			cipherBlock, err := aes.NewCipher(key)
			require.NoError(t, err)
			gcm, err := cipher.NewGCM(cipherBlock)
			require.NoError(t, err)
			plain, err := gcm.Open(nil, envelope.IV, envelope.CT, nil)
			require.NoError(t, err)
			var body map[string]any
			require.NoError(t, json.Unmarshal(plain, &body))
			provider.submitBody.Store(&body)
			if key, ok := body["key"].(string); ok {
				provider.submitKey.Store(&key)
			}
			if provider.holdSubmit != nil {
				<-provider.holdSubmit
			}
			if provider.submitStatus != 0 && provider.submitStatus != http.StatusAccepted {
				w.Header().Set("Retry-After", "37")
				w.WriteHeader(provider.submitStatus)
				_, _ = w.Write([]byte(`{"error":"rate limited","echo":"` + body["key"].(string) + `"}`))
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"task_id":"aud_1","report_id":"0123456789abcdef0123456789abcdef","expires_at":1796212800}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/detect/aud_1":
			if provider.polls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"id":"aud_1","status":"running","probes":[],"verdict":null}`))
				return
			}
			_, _ = w.Write([]byte(fakeChanshuiReport(scope)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

// groupIQChanshuiTarget is a target checked by chanshui for reasoning alone.
func groupIQChanshuiTarget(providerEndpoint string) *model.GroupIQTarget {
	return &model.GroupIQTarget{
		Group: "vip", ModelName: "some-model-only-this-gateway-serves",
		IntervalMinutes: 60, Runs: 0, ProviderEndpoint: providerEndpoint, Enabled: true,
		Provider: model.GroupIQProviderChanshui, Scope: model.GroupIQScopeReasoning,
	}
}

// A check by chanshui asks for the reasoning paper alone, sends the gateway
// address and the model name as given, and turns the paper into the figures
// the console shows. The attempt count is not sent: chanshui decides it.
func TestGroupIQChanshuiRunsTheReasoningPaper(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	outcome := service.RunGroupIQCheck(context.Background(), groupIQChanshuiTarget(provider.server.URL), service.GroupIQCredential{Key: "typed-in-key"})

	require.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status, "the error was: %v", outcome.Err)
	result := outcome.Provider
	require.NotNil(t, result)
	assert.Equal(t, "aud_1", result.ProviderRecordID)
	assert.Equal(t, 75, result.Score, "the paper score is the score of a reasoning check")
	// Three questions were answered: two in full and one for half, which
	// counts as answered correctly; the failed call is an error, not a wrong
	// answer.
	assert.Equal(t, 3, result.Planned)
	assert.Equal(t, 3, result.OK)
	assert.Equal(t, 0, result.Wrong)
	assert.Equal(t, 1, result.Errors)
	// The medians of the answered questions: 600 thinking tokens, 15000 ms.
	assert.Equal(t, 600, result.ReasoningTokens)
	assert.Equal(t, int64(15000), result.LatencyMs)
	assert.Equal(t, 15000, result.Tokens)
	assert.False(t, result.AllFailed, "a paper with answered questions is a measurement")

	submitted := provider.submitBody.Load()
	require.NotNil(t, submitted)
	assert.Equal(t, "typed-in-key", (*submitted)["key"])
	assert.Equal(t, "some-model-only-this-gateway-serves", (*submitted)["model"], "the model name is sent as given")
	assert.Equal(t, operation_setting.GroupIQDefaultGatewayAddress, (*submitted)["base_url"])
	assert.Equal(t, "auto", (*submitted)["protocol"])
	assert.Equal(t, true, (*submitted)["iq_vision_only"])
	_, sentRuns := (*submitted)["planned"]
	assert.False(t, sentRuns, "chanshui has no attempt count")
	_, sentEffort := (*submitted)["effort"]
	assert.False(t, sentEffort, "chanshui has no reasoning-effort setting")
}

// A whole audit by chanshui leaves the sections out, which the service takes
// as every section, and reports the audit's total as the score.
func TestGroupIQChanshuiRunsTheWholeAudit(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeAudit)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	target := groupIQChanshuiTarget(provider.server.URL)
	target.Scope = model.GroupIQScopeAudit
	outcome := service.RunGroupIQCheck(context.Background(), target, service.GroupIQCredential{Key: "typed-in-key"})

	require.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status, "the error was: %v", outcome.Err)
	require.NotNil(t, outcome.Provider)
	assert.Equal(t, 67, outcome.Provider.Score, "the audit's total is the score of an audit")
	assert.Equal(t, 34252, outcome.Provider.Tokens)
	submitted := provider.submitBody.Load()
	require.NotNil(t, submitted)
	assert.Equal(t, false, (*submitted)["iq_vision_only"])
}

// fakeManxueProvider stands in for manxue.ai: it answers a create with a test
// id and a poll with a finished test, and keeps the body of the create.
type fakeManxueProvider struct {
	server     *httptest.Server
	submitBody atomic.Pointer[map[string]any]
}

func startFakeManxueProvider(t *testing.T) *fakeManxueProvider {
	t.Helper()
	provider := &fakeManxueProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tests":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			provider.submitBody.Store(&body)
			_, _ = w.Write([]byte(`{"id":"t1","benchmark":"pelican","status":"running","phase":"generating"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tests/t1":
			_, _ = w.Write([]byte(`{"id":"t1","benchmark":"pelican","status":"succeeded","phase":"complete",
				"assessment":{"quality":"normal","label":"正常","reason":"分类结果为正常"},
				"result":{"html":"<svg>pelican</svg>","duration_ms":87218,"input_tokens":113,"output_tokens":4073}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

// groupIQManxueTarget is a target checked by manxue for reasoning.
func groupIQManxueTarget(providerEndpoint string) *model.GroupIQTarget {
	return &model.GroupIQTarget{
		Group: "vip", ModelName: "some-model-only-this-gateway-serves",
		IntervalMinutes: 60, ProviderEndpoint: providerEndpoint, Enabled: true,
		Provider: model.GroupIQProviderManxue, Scope: model.GroupIQScopeReasoning,
	}
}

// A check by manxue hands the service the gateway address ending in "/v1".
// The service appends "/responses" to the address as it stands, so without
// that suffix it asked for the site root's "/responses", which this gateway
// answers with its front page, and every check failed with "a web page
// instead of an API response" (27 of 27 on production between 2026-12-12
// and 2026-12-15). chanshui is handed the address without the suffix, as it
// appends the protocol path of its own choosing, and that is what the
// chanshui tests above still read.
func TestGroupIQManxueIsHandedTheGatewayAddressEndingInV1(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeManxueProvider(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	outcome := service.RunGroupIQCheck(context.Background(), groupIQManxueTarget(provider.server.URL), service.GroupIQCredential{Key: "typed-in-key"})

	require.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status, "the error was: %v", outcome.Err)
	require.NotNil(t, outcome.Provider)
	assert.Equal(t, 100, outcome.Provider.Score, "a normal classification is a perfect score")

	submitted := provider.submitBody.Load()
	require.NotNil(t, submitted)
	assert.Equal(t, "pelican", (*submitted)["benchmark"])
	assert.Equal(t, "some-model-only-this-gateway-serves", (*submitted)["model"], "the model name is sent as given")
	assert.Equal(t, "typed-in-key", (*submitted)["api_key"])
	baseURL, _ := (*submitted)["base_url"].(string)
	assert.True(t, strings.HasSuffix(baseURL, "/v1"),
		"the service appends /responses to the address as it stands, got %q", baseURL)
	assert.False(t, strings.HasSuffix(baseURL, "/v1/v1"), "the suffix is added once, got %q", baseURL)
}

// chanshui refuses a create with 429 when this address has made one in the
// last minute. That is reported as the service being full, and nothing the
// service said is repeated: its answer can echo the key that was submitted.
func TestGroupIQChanshuiRateLimitIsQuotaAndEchoesNothing(t *testing.T) {
	setupGroupIQTest(t)
	for status, expected := range map[int]error{
		http.StatusTooManyRequests:    service.ErrGroupIQProviderQuota,
		http.StatusServiceUnavailable: service.ErrGroupIQProviderQuota,
	} {
		provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
		provider.submitStatus = status
		outcome := service.RunGroupIQCheck(context.Background(), groupIQChanshuiTarget(provider.server.URL), service.GroupIQCredential{Key: "sk-secret-typed-in-key"})
		assert.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
		require.Error(t, outcome.Err)
		assert.ErrorIs(t, outcome.Err, expected)
		assert.NotContains(t, outcome.Err.Error(), "sk-secret-typed-in-key", "the service's answer is not repeated")
		assert.NotContains(t, outcome.Err.Error(), "rate limited")
	}

	// Any other refusal is a rejected request, and is just as silent.
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	provider.submitStatus = http.StatusBadRequest
	outcome := service.RunGroupIQCheck(context.Background(), groupIQChanshuiTarget(provider.server.URL), service.GroupIQCredential{Key: "sk-secret-typed-in-key"})
	assert.Equal(t, model.GroupIQRunStatusFailed, outcome.Status)
	require.Error(t, outcome.Err)
	assert.ErrorIs(t, outcome.Err, service.ErrGroupIQProviderRejected)
	assert.NotContains(t, outcome.Err.Error(), "sk-secret-typed-in-key")
}

// A target saved before a check could name its detection service has none, and
// one saved while ztest existed may still name it. Both are retired shapes:
// they are read as chanshui, and their check goes through the chanshui adapter
// with the address the row already has.
func TestGroupIQTargetWithoutProviderIsCheckedByChanshui(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))

	// A row from before the field existed: no service, no scope, but the
	// address it was saved with. (The address here is the fake's, so the
	// check never reaches the real service and uses none of its allowance.)
	legacy := groupIQTestTarget(provider.server.URL)
	legacy.Provider = ""
	legacy.Scope = ""
	assert.Equal(t, model.GroupIQProviderChanshui, legacy.GroupIQProviderName())
	assert.Equal(t, model.GroupIQScopeReasoning, legacy.GroupIQScopeName())
	// A row that still names the retired service reads as chanshui too.
	ztestRow := groupIQTestTarget(provider.server.URL)
	ztestRow.Provider = model.GroupIQProviderZtest
	assert.Equal(t, model.GroupIQProviderChanshui, ztestRow.GroupIQProviderName())

	outcome := service.RunGroupIQCheck(context.Background(), legacy, service.GroupIQCredential{Key: "typed-in-key"})

	assert.Equal(t, model.GroupIQRunStatusSucceeded, outcome.Status, "the error was: %v", outcome.Err)
	require.NotNil(t, provider.submitBody.Load())
	assert.Equal(t, "typed-in-key", (*provider.submitBody.Load())["key"], "the check went through the chanshui adapter")
}

// A check is recorded with the service that ran it, what it measured, and the
// figures that service gave: the score and the tokens of a chanshui check,
// which ztest never reports.
func TestGroupIQChanshuiCheckIsRecordedWithItsService(t *testing.T) {
	db := setupGroupIQTest(t)
	provider := startFakeChanshuiProvider(t, model.GroupIQScopeReasoning)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	target := groupIQChanshuiTarget(provider.server.URL)
	require.NoError(t, db.Create(target).Error)

	status := checkGroupIQTarget(context.Background(), target, true, "typed-in-key")

	assert.Equal(t, model.GroupIQRunStatusSucceeded, status)
	var runs []*model.GroupIQRun
	require.NoError(t, db.Find(&runs).Error)
	require.Len(t, runs, 1)
	run := runs[0]
	assert.Equal(t, model.GroupIQProviderChanshui, run.Provider)
	assert.Equal(t, model.GroupIQScopeReasoning, run.Scope)
	assert.Equal(t, "aud_1", run.ProviderRecordID)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", run.ProviderReportID)
	assert.EqualValues(t, 1796212800, run.ReportExpiresAt)
	assert.Equal(t, 75, run.Score)
	assert.Equal(t, 15000, run.Tokens)
	assert.Equal(t, 3, run.OK)
	assert.Equal(t, "manual", run.Trigger)
	assert.True(t, run.ManualKey, "the run records that a typed-in key was used")
	var stored string
	require.NoError(t, db.Model(&model.GroupIQRun{}).Select("error_detail").Where("id = ?", run.Id).Scan(&stored).Error)
	assert.NotContains(t, stored, "typed-in-key", "the key is nowhere in the record")
}

func TestGroupIQPelicanAnimationVisibility(t *testing.T) {
	db := setupGroupIQTest(t)
	provider := startFakeManxueProvider(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	target := groupIQManxueTarget(provider.server.URL)
	require.NoError(t, db.Create(target).Error)
	require.Equal(t, model.GroupIQRunStatusSucceeded, checkGroupIQTarget(context.Background(), target, true, "typed-in-key"))
	runs, err := model.ListGroupIQRuns(model.GroupIQRunFilter{Target: target.Id})
	require.NoError(t, err)
	require.Len(t, runs, 1)
	run := runs[0]
	require.True(t, run.HasPelicanAnimation)
	require.Empty(t, run.PelicanHTML)
	router := gin.New()
	router.GET("/:id/runs/:run_id/animation", func(c *gin.Context) {
		c.Set("role", common.RoleCommonUser)
		c.Set("group", "default")
		GetGroupIQPelicanAnimation(c)
	})
	fetch := func(id int, runID int64) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+strconv.Itoa(id)+"/runs/"+strconv.FormatInt(runID, 10)+"/animation", nil))
		return response
	}
	response := fetch(target.Id, run.Id)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Header().Get("Content-Type"), "application/json")
	var payload struct{ Data struct{ HTML string } }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	assert.Equal(t, "<svg>pelican</svg>", payload.Data.HTML)
	other := model.GroupIQTarget{Group: "default", ModelName: "other"}
	require.NoError(t, db.Create(&other).Error)
	assert.Equal(t, http.StatusNotFound, fetch(other.Id, run.Id).Code)
	require.NoError(t, db.Model(run).Update("group", "private").Error)
	assert.Equal(t, http.StatusNotFound, fetch(target.Id, run.Id).Code)
	require.NoError(t, db.Model(target).Update("group", "private").Error)
	assert.Equal(t, http.StatusNotFound, fetch(target.Id, run.Id).Code)
}

func TestGroupIQManxueDiscardsArtworkEchoingKey(t *testing.T) {
	setupGroupIQTest(t)
	provider := startFakeManxueProvider(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","vip":"vip"}`))
	outcome := service.RunGroupIQCheck(context.Background(), groupIQManxueTarget(provider.server.URL), service.GroupIQCredential{Key: "sk-pelican"})
	require.NotNil(t, outcome.Provider)
	assert.Empty(t, outcome.Provider.PelicanHTML)
	assert.Equal(t, 100, outcome.Provider.Score)
}
