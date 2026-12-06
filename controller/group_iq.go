package controller

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	groupIQMinIntervalMinutes = 10
	groupIQMaxIntervalMinutes = 60 * 24 * 30
)

// groupIQRunChoiceLabels spells the accepted attempt counts for messages.
func groupIQRunChoiceLabels() []string {
	labels := make([]string, 0, len(service.GroupIQRunChoices))
	for _, runs := range service.GroupIQRunChoices {
		labels = append(labels, strconv.Itoa(runs))
	}
	return labels
}

// groupIQTargetRequest is the body of a create or update.
type groupIQTargetRequest struct {
	Icon             *string `json:"icon" binding:"omitempty,max=128"`
	Group            string  `json:"group"`
	Provider         string  `json:"provider"`
	Scope            string  `json:"scope"`
	ProviderModelID  string  `json:"provider_model_id"`
	ModelName        string  `json:"model_name"`
	Effort           string  `json:"effort"`
	Runs             int     `json:"runs"`
	IntervalMinutes  int     `json:"interval_minutes"`
	QuietStart       *string `json:"quiet_start"`
	QuietEnd         *string `json:"quiet_end"`
	ProviderEndpoint string  `json:"provider_endpoint"`
}

// groupIQProviderScopeOffered reports whether a detection service can measure
// what a target asks of it.
func groupIQProviderScopeOffered(provider, scope string) bool {
	switch provider {
	case model.GroupIQProviderZtest:
		return scope == model.GroupIQScopeReasoning
	case model.GroupIQProviderChanshui:
		return scope == model.GroupIQScopeReasoning || scope == model.GroupIQScopeAudit
	}
	return false
}

// validateGroupIQTarget checks a target on the server. Every value is
// re-checked here: a crafted request must not install a check against a group
// that does not exist, a model the provider cannot test, or an arbitrary host.
//
// previousGroup is the group of the target being edited, or "" when adding one.
// A group the root account cannot route through is refused, but an existing
// target keeps its own group editable: the group may have become unusable
// after the target was created, and the target must stay editable to be paused
// or removed.
func validateGroupIQTarget(request *groupIQTargetRequest, previousGroup string) error {
	for _, clock := range []*string{request.QuietStart, request.QuietEnd} {
		if clock == nil {
			continue
		}
		parsed, err := time.Parse("15:04", *clock)
		if err != nil || parsed.Format("15:04") != *clock {
			return common.NewMessage("Enter a time in HH:MM format")
		}
	}
	request.Group = strings.TrimSpace(request.Group)
	request.ModelName = strings.TrimSpace(request.ModelName)
	if request.Group == "" {
		return errors.New("group is required")
	}
	if !ratio_setting.ContainsGroupRatio(request.Group) {
		return common.NewMessage("Group does not exist")
	}
	if request.Group == "auto" {
		return common.NewMessage("The auto group cannot be checked because it has no fixed routing")
	}
	if request.Group != previousGroup && !service.GroupIQGroupUsableByRoot(request.Group) {
		return common.NewMessage("The root account cannot use this group, so it cannot be checked")
	}
	// The detection service is one of the built-in ones, never an address: the
	// services speak different APIs, so an address alone could not be called.
	if !model.IsGroupIQProvider(request.Provider) {
		return common.NewMessage("Unknown detection service")
	}
	if !groupIQProviderScopeOffered(request.Provider, request.Scope) {
		return common.NewMessage("This detection service cannot measure that")
	}
	if request.Provider == model.GroupIQProviderZtest {
		item, ok := service.FindGroupIQModel(request.ProviderModelID)
		if !ok {
			return common.NewMessage("This model cannot be checked")
		}
		if !strings.Contains(","+strings.Join(item.Efforts, ",")+",", ","+request.Effort+",") {
			return common.NewMessage("Reasoning effort is not supported for this model")
		}
		if !service.IsGroupIQRunChoice(request.Runs) {
			return common.NewMessage("Attempts per check must be one of {{choices}}", map[string]any{"choices": strings.Join(groupIQRunChoiceLabels(), ", ")})
		}
	} else {
		// chanshui sends the model name to this gateway as given. It is not
		// checked against the gateway's model list: a group may serve a model
		// under a name of its own, and a check of a name nothing serves simply
		// fails and says so. It has to be a name, and one that fits the row.
		if request.ModelName == "" || len(request.ModelName) > 255 {
			return common.NewMessage("Model is required")
		}
	}
	if request.IntervalMinutes < groupIQMinIntervalMinutes || request.IntervalMinutes > groupIQMaxIntervalMinutes {
		return common.NewMessage("Check interval must be between {{min}} and {{max}} minutes", map[string]any{
			"min": groupIQMinIntervalMinutes, "max": groupIQMaxIntervalMinutes,
		})
	}
	// The address is the service's own; a request cannot move it elsewhere.
	request.ProviderEndpoint = service.GroupIQProviderAddress(request.Provider)
	return nil
}

// GetGroupIQBoard is the read-only board. Every signed-in user can read it;
// a non-administrator sees only the groups they can use.
func GetGroupIQBoard(c *gin.Context) {
	targets, err := model.ListGroupIQTargets()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	userGroup := c.GetString("group")
	usable := service.GetUserUsableGroups(userGroup)
	visible := targets
	if c.GetInt("role") < common.RoleAdminUser {
		visible = make([]*model.GroupIQTarget, 0, len(targets))
		for _, target := range targets {
			if _, ok := usable[target.Group]; ok {
				visible = append(visible, target)
			}
		}
	}
	runs := make([]*model.GroupIQRun, 0, len(visible))
	history := make(map[int][]*model.GroupIQRun, len(visible))
	groups := make([]string, 0, len(visible))
	for _, target := range visible {
		groups = append(groups, target.Group)
	}
	rates, err := perfmetrics.QueryGroupRates(groups)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	descriptions := setting.GetUserUsableGroupsCopy()
	currencies := ratio_setting.GetGroupPriceCurrencyCopy()
	for _, target := range visible {
		target.CacheHitRate = rates[target.Group].CacheHitRate
		target.Availability = rates[target.Group].Availability
		target.GroupDescription = descriptions[target.Group]
		if ratio_setting.ContainsGroupRatio(target.Group) {
			ratio := service.GetUserGroupRatio(userGroup, target.Group)
			target.GroupRatio = &ratio
			target.PriceCurrency = currencies[target.Group]
		}
		rows, err := model.ListGroupIQRuns(groupIQHistoryFilter(c, target, model.GroupIQHistorySlots))
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if len(rows) > 0 {
			runs = append(runs, rows[0])
			slices.Reverse(rows)
			history[target.Id] = rows
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"targets": visible,
			"runs":    runs,
			"history": history,
		},
	})
}

func groupIQHistoryFilter(c *gin.Context, target *model.GroupIQTarget, limit int) model.GroupIQRunFilter {
	filter := model.GroupIQRunFilter{Target: target.Id, MaxRows: limit}
	if c.GetInt("role") < common.RoleAdminUser {
		filter.Group = target.Group
	}
	return filter
}

// GetGroupIQRuns returns the check history of one target.
func GetGroupIQRuns(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "invalid target id")
		return
	}
	target, err := model.GetGroupIQTargetByID(id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, err)
		return
	}
	if target == nil || (c.GetInt("role") < common.RoleAdminUser && !service.GroupInUserUsableGroups(c.GetString("group"), target.Group)) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Target not found"))
		return
	}
	runs, err := model.ListGroupIQRuns(groupIQHistoryFilter(c, target, 100))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, runs)
}

// groupIQProviderOption is one detection service as the configuration form
// offers it.
type groupIQProviderOption struct {
	Name    string   `json:"name"`
	Address string   `json:"address"`
	Scopes  []string `json:"scopes"`
	// Models is empty for a service that takes any model name.
	Models []service.GroupIQModel `json:"models"`
	// RunChoices is empty for a service that decides the attempts itself.
	RunChoices []int `json:"run_choices"`
	// Efforts is empty for a service that has no reasoning-effort setting.
	Efforts []string `json:"efforts"`
}

// GetGroupIQOptions returns what the configuration form needs: the detection
// services and what each of them can check, the groups that exist, and which
// of them the root user can actually check.
func GetGroupIQOptions(c *gin.Context) {
	groups := make([]string, 0)
	for name := range ratio_setting.GetGroupRatioCopy() {
		groups = append(groups, name)
	}
	checkable := make(map[string]bool, len(groups))
	for _, name := range groups {
		checkable[name] = service.GroupIQGroupUsableByRoot(name)
	}
	modelsByGroup, err := model.GetEnabledModelsByGroup(groups)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	providers := make([]groupIQProviderOption, 0, len(model.GroupIQProviders))
	for _, name := range model.GroupIQProviders {
		option := groupIQProviderOption{
			Name:       name,
			Address:    service.GroupIQProviderAddress(name),
			Scopes:     groupIQProviderScopes(name),
			Models:     []service.GroupIQModel{},
			RunChoices: []int{},
			Efforts:    []string{},
		}
		if name == model.GroupIQProviderZtest {
			option.Models = service.GroupIQModels
			option.RunChoices = service.GroupIQRunChoices
			option.Efforts = groupIQDistinctEfforts(service.GroupIQModels)
		}
		providers = append(providers, option)
	}
	common.ApiSuccess(c, gin.H{
		"default_provider": model.GroupIQProviders[0],
		"default_scope":    model.GroupIQScopeReasoning,
		"providers":        providers,
		"question_id":      service.GroupIQReasoningQuestion,
		"min_interval":     groupIQMinIntervalMinutes,
		"max_interval":     groupIQMaxIntervalMinutes,
		"gateway_address":  operation_setting.GroupIQGatewayAddress(),
		"groups":           groups,
		"models_by_group":  modelsByGroup,
		"checkable":        checkable,
	})
}

// groupIQProviderScopes lists what a detection service can measure, in the
// order the form offers it.
func groupIQProviderScopes(provider string) []string {
	scopes := []string{model.GroupIQScopeReasoning}
	if groupIQProviderScopeOffered(provider, model.GroupIQScopeAudit) {
		scopes = append(scopes, model.GroupIQScopeAudit)
	}
	return scopes
}

// groupIQDistinctEfforts lists the reasoning efforts any checkable model
// accepts, in the order they first appear.
func groupIQDistinctEfforts(models []service.GroupIQModel) []string {
	efforts := make([]string, 0)
	for _, item := range models {
		for _, effort := range item.Efforts {
			if !slices.Contains(efforts, effort) {
				efforts = append(efforts, effort)
			}
		}
	}
	return efforts
}

// applyGroupIQTargetRequest copies a validated request onto a target. The
// model is recorded both ways the services name it: ztest by its own id and
// the gateway name that goes with it, chanshui by the gateway name alone.
func applyGroupIQTargetRequest(target *model.GroupIQTarget, request *groupIQTargetRequest) {
	if request.Icon != nil {
		target.Icon = strings.TrimSpace(*request.Icon)
		target.VendorID = 0
	}
	target.Group = request.Group
	target.Provider = request.Provider
	target.Scope = request.Scope
	target.ProviderEndpoint = request.ProviderEndpoint
	target.ProviderModelID = request.ProviderModelID
	target.ModelName = request.ModelName
	if request.Provider == model.GroupIQProviderZtest {
		if item, ok := service.FindGroupIQModel(request.ProviderModelID); ok {
			target.ModelName = item.Code
		}
	} else {
		target.ProviderModelID = ""
	}
	target.Effort = request.Effort
	target.Runs = request.Runs
	if request.QuietStart != nil {
		target.QuietStart = *request.QuietStart
	}
	if request.QuietEnd != nil {
		target.QuietEnd = *request.QuietEnd
	}
	target.IntervalMinutes = request.IntervalMinutes
}

func AddGroupIQTarget(c *gin.Context) {
	var request groupIQTargetRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := validateGroupIQTarget(&request, ""); err != nil {
		common.ApiError(c, err)
		return
	}
	target := &model.GroupIQTarget{Enabled: true}
	applyGroupIQTargetRequest(target, &request)
	if err := target.Insert(); err != nil {
		common.ApiError(c, common.NewMessage("This group and model are already being checked"))
		return
	}
	common.ApiSuccess(c, target)
}

func UpdateGroupIQTarget(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "invalid target id")
		return
	}
	target, err := model.GetGroupIQTargetByID(id)
	if err != nil {
		common.ApiErrorMsg(c, "target not found")
		return
	}
	var request groupIQTargetRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := validateGroupIQTarget(&request, target.Group); err != nil {
		common.ApiError(c, err)
		return
	}
	applyGroupIQTargetRequest(target, &request)
	if err := target.Update(); err != nil {
		common.ApiError(c, common.NewMessage("This group and model are already being checked"))
		return
	}
	common.ApiSuccess(c, target)
}

// SetGroupIQTargetEnabled pauses or resumes a target without deleting its
// history.
func SetGroupIQTargetEnabled(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "invalid target id")
		return
	}
	var request struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.Model(&model.GroupIQTarget{}).Where("id = ?", id).Update("enabled", request.Enabled).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func DeleteGroupIQTarget(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "invalid target id")
		return
	}
	target, err := model.GetGroupIQTargetByID(id)
	if err != nil {
		common.ApiErrorMsg(c, "target not found")
		return
	}
	if err := target.Delete(); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// TriggerGroupIQCheck queues a check of one target, or of every enabled
// target when no id is given. It returns the queued system task so the caller
// can follow its progress.
//
// A request may carry an api_key: a gateway key the administrator typed in for
// this one check. The key is kept in memory until the check starts and is not
// stored, so it is accepted for a single target only, and the check that uses
// it is recorded as having done so.
func TriggerGroupIQCheck(c *gin.Context) {
	payload := groupIQTaskPayload{Manual: true}
	var request struct {
		APIKey string `json:"api_key"`
	}
	// An empty body is a check without a typed-in key.
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&request); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	manualKey := strings.TrimSpace(request.APIKey)
	if raw := strings.TrimSpace(c.Param("id")); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			common.ApiErrorMsg(c, "invalid target id")
			return
		}
		if _, err := model.GetGroupIQTargetByID(id); err != nil {
			common.ApiErrorMsg(c, "target not found")
			return
		}
		payload.TargetID = id
	} else if manualKey != "" {
		common.ApiErrorMsg(c, "a key typed in for a check can only be used for one group")
		return
	}
	if manualKey != "" {
		key, err := service.NormalizeGroupIQManualKey(manualKey)
		if err != nil {
			common.ApiError(c, common.NewMessage("The key is not a valid gateway key"))
			return
		}
		manualKey = key
	}
	// The key is parked before the task exists: creating the task wakes the
	// runner, and the check takes the key the moment it starts.
	if manualKey != "" {
		payload.ManualKeyRef = service.GroupIQHoldManualKey(manualKey)
	}
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypeGroupIQ, payload)
	if payload.ManualKeyRef != "" && (err != nil || !created) {
		// This check will not run, so its key must not wait for one that does.
		service.GroupIQDropManualKey(payload.ManualKeyRef)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !created {
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("A detection task is already running or queued"), gin.H{"data": gin.H{
			"task_id": task.TaskID,
			"status":  task.Status,
		}})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"task_id": task.TaskID,
			"status":  task.Status,
		},
	})
}
