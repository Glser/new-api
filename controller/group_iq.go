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

// groupIQTargetRequest is the body of a create or update.
type groupIQTargetRequest struct {
	// ID names a check that is already on the board, when a request carries
	// several; 0 is a check to be made. The single-target handlers take the
	// id from the path and leave this at 0.
	ID               int     `json:"id"`
	Icon             *string `json:"icon" binding:"omitempty,max=128"`
	Group            string  `json:"group"`
	Provider         string  `json:"provider"`
	Scope            string  `json:"scope"`
	ModelName        string  `json:"model_name"`
	IntervalMinutes  int     `json:"interval_minutes"`
	QuietStart       *string `json:"quiet_start"`
	QuietEnd         *string `json:"quiet_end"`
	RowTag           *string `json:"row_tag"`
	ProviderEndpoint string  `json:"provider_endpoint"`
}

// groupIQProviderScopeOffered reports whether a detection service can measure
// what a target asks of it.
func groupIQProviderScopeOffered(provider, scope string) bool {
	switch provider {
	case model.GroupIQProviderChanshui:
		return scope == model.GroupIQScopeReasoning || scope == model.GroupIQScopeAudit
	case model.GroupIQProviderManxue:
		return scope == model.GroupIQScopeReasoning
	}
	return false
}

// validateGroupIQCardFields checks what belongs to a card and not to one
// check: its quiet hours and its row tag. Each is trimmed in place, and a
// field the request leaves out (nil) is kept as it is. It is its own step
// because a card's fields are also sent on their own, once for a group that
// is saved as a set of checks; the rest of a check is not asked of them.
func validateGroupIQCardFields(request *groupIQTargetRequest) error {
	for _, clock := range []*string{request.QuietStart, request.QuietEnd} {
		if clock == nil {
			continue
		}
		parsed, err := time.Parse("15:04", *clock)
		if err != nil || parsed.Format("15:04") != *clock {
			return common.NewMessage("Enter a time in HH:MM format")
		}
	}
	// The row tag is a free label; it only has to be short enough to sit on a
	// row heading and to fit its column.
	if request.RowTag != nil {
		trimmed := strings.TrimSpace(*request.RowTag)
		if len(trimmed) > 32 {
			return common.NewMessage("Row tag is too long")
		}
		request.RowTag = &trimmed
	}
	return nil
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
	if err := validateGroupIQCardFields(request); err != nil {
		return err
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
	// The detection service is one this gateway knows, never an address: a
	// service speaks its own API, so an address alone could not be called.
	if !model.IsGroupIQProvider(request.Provider) {
		return common.NewMessage("Unknown detection service")
	}
	if !groupIQProviderScopeOffered(request.Provider, request.Scope) {
		return common.NewMessage("This detection service cannot measure that")
	}
	// The service sends the model name to this gateway as given. It is not
	// checked against the gateway's model list: a group may serve a model
	// under a name of its own, and a check of a name nothing serves simply
	// fails and says so. It has to be a name, and one that fits the row.
	if request.ModelName == "" || len(request.ModelName) > 255 {
		return common.NewMessage("Model is required")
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
	// The status strip is read for each group once. Targets that share a
	// group get the same slices. The card's state badge and its strip both
	// read it: the badge from the strip as a whole, the strip slice by slice.
	slicesByGroup, windowByGroup, err := perfmetrics.QueryGroupRateSlices(groups)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	windowFigures := make(map[int]perfmetrics.GroupFigures, len(visible))
	strip := make(map[int][]perfmetrics.GroupRateSlice, len(visible))
	descriptions := setting.GetUserUsableGroupsCopy()
	currencies := ratio_setting.GetGroupPriceCurrencyCopy()
	for _, target := range visible {
		target.Availability = windowByGroup[target.Group].Availability
		target.GroupDescription = descriptions[target.Group]
		windowFigures[target.Id] = windowByGroup[target.Group]
		strip[target.Id] = slicesByGroup[target.Group]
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
			// The status window in slices, and its figures as a whole, by target id.
			"window_figures": windowFigures,
			"strip":          strip,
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

func visibleGroupIQTarget(c *gin.Context) *model.GroupIQTarget {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "invalid target id")
		return nil
	}
	target, err := model.GetGroupIQTargetByID(id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, err)
		return nil
	}
	if target == nil || (c.GetInt("role") < common.RoleAdminUser && !service.GroupInUserUsableGroups(c.GetString("group"), target.Group)) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Target not found"))
		return nil
	}
	return target
}

// GetGroupIQPelicanAnimation serves a single work as JSON, never as an HTML page.
func GetGroupIQPelicanAnimation(c *gin.Context) {
	target := visibleGroupIQTarget(c)
	if target == nil {
		return
	}
	runID, err := strconv.ParseInt(c.Param("run_id"), 10, 64)
	if err != nil || runID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid run id"))
		return
	}
	html, err := model.GetGroupIQPelicanHTML(groupIQHistoryFilter(c, target, 1), runID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Animation not found"))
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"html": html})
}

// GetGroupIQRuns returns the check history of one target.
func GetGroupIQRuns(c *gin.Context) {
	target := visibleGroupIQTarget(c)
	if target == nil {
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
	// Models is empty: the service takes any model name.
	Models []string `json:"models"`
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
			Name:    name,
			Address: service.GroupIQProviderAddress(name),
			Scopes:  groupIQProviderScopes(name),
			Models:  []string{},
		}
		providers = append(providers, option)
	}
	common.ApiSuccess(c, gin.H{
		"default_provider": model.GroupIQProviders[0],
		"default_scope":    model.GroupIQScopeReasoning,
		"providers":        providers,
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

// applyGroupIQTargetRequest copies a validated request onto a target. The
// model is recorded by the gateway name alone, which is what the service sends.
func applyGroupIQTargetRequest(target *model.GroupIQTarget, request *groupIQTargetRequest) {
	if request.Icon != nil {
		target.Icon = strings.TrimSpace(*request.Icon)
		target.VendorID = 0
	}
	target.Group = request.Group
	target.Provider = request.Provider
	target.Scope = request.Scope
	target.ProviderEndpoint = request.ProviderEndpoint
	target.ProviderModelID = ""
	target.ModelName = request.ModelName
	if request.QuietStart != nil {
		target.QuietStart = *request.QuietStart
	}
	if request.QuietEnd != nil {
		target.QuietEnd = *request.QuietEnd
	}
	if request.RowTag != nil {
		target.RowTag = *request.RowTag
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

// SaveGroupIQChecks saves every check of one group as a set. It is how a
// group checked by several services or models is edited: the request names
// the group and all of its checks, and the group ends up with exactly those,
// so that turning mixed checking on adds checks and turning it off removes
// them, each in one step that cannot stop halfway. A check that carries an
// id is the one already there; one without is new.
//
// What belongs to the card and not to one check (its icon, its row tag and
// its quiet hours) is sent once, at the top of the request beside the group,
// and is written onto every check of the group. A field left out of the
// request keeps what the card has.
func SaveGroupIQChecks(c *gin.Context) {
	var request struct {
		Group      string                 `json:"group"`
		Icon       *string                `json:"icon"`
		QuietStart *string                `json:"quiet_start"`
		QuietEnd   *string                `json:"quiet_end"`
		RowTag     *string                `json:"row_tag"`
		Checks     []groupIQTargetRequest `json:"checks"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	request.Group = strings.TrimSpace(request.Group)
	if request.Group == "" || len(request.Checks) == 0 {
		common.ApiErrorMsg(c, "a group and at least one check are required")
		return
	}
	// The card's own fields are checked once, by the rule a check is saved by.
	card := groupIQTargetRequest{
		Group:      request.Group,
		Icon:       request.Icon,
		QuietStart: request.QuietStart,
		QuietEnd:   request.QuietEnd,
		RowTag:     request.RowTag,
	}
	if err := validateGroupIQCardFields(&card); err != nil {
		common.ApiError(c, err)
		return
	}
	checks := make([]*model.GroupIQTarget, 0, len(request.Checks))
	named := make(map[string]struct{}, len(request.Checks))
	for i := range request.Checks {
		item := &request.Checks[i]
		// Every check is of the group being saved, and is checked as a new
		// check of it is: the group is not being moved.
		item.Group = request.Group
		// The card's fields go onto each check, so that each is saved with
		// them and the checks of a group cannot come to differ.
		item.Icon = card.Icon
		item.QuietStart = card.QuietStart
		item.QuietEnd = card.QuietEnd
		item.RowTag = card.RowTag
		if err := validateGroupIQTarget(item, request.Group); err != nil {
			common.ApiError(c, err)
			return
		}
		key := item.ModelName
		if _, ok := named[key]; ok {
			common.ApiError(c, common.NewMessage("Two checks of a group cannot send the same model"))
			return
		}
		named[key] = struct{}{}
		var target *model.GroupIQTarget
		if item.ID != 0 {
			existing, err := model.GetGroupIQTargetByID(item.ID)
			if err != nil || existing.Group != request.Group {
				common.ApiErrorMsg(c, "check not found in this group")
				return
			}
			target = existing
		} else {
			// A new check is on from the start, as a new target always is.
			target = &model.GroupIQTarget{Enabled: true}
		}
		applyGroupIQTargetRequest(target, item)
		checks = append(checks, target)
	}
	if err := model.SaveGroupIQChecks(checks); err != nil {
		// The model says why: a check that clashes with one of another group,
		// or a group named differently on two checks. The reason is kept, as
		// it is what tells the reader what to change.
		common.SysError(common.LogText("group iq: saving the checks of %s failed: %v", request.Group, err))
		common.ApiError(c, common.NewMessage("This group and model are already being checked"))
		return
	}
	targets, err := model.ListGroupIQTargets()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	saved := make([]*model.GroupIQTarget, 0, len(checks))
	for _, target := range targets {
		if target.Group == request.Group {
			saved = append(saved, target)
		}
	}
	common.ApiSuccess(c, saved)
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

// SetGroupIQChecksEnabled turns the checking of a whole group on or off, and
// is what the one switch on a card uses. A group checked by several services
// or models is one check to the reader that turns over between them, so it
// has one switch and not one a service: on, every check of the group is
// resumed; off, every check of it is paused, and what each checks is kept for
// when it is turned on again.
func SetGroupIQChecksEnabled(c *gin.Context) {
	var request struct {
		Group   string `json:"group"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	request.Group = strings.TrimSpace(request.Group)
	if request.Group == "" {
		common.ApiErrorMsg(c, "invalid group")
		return
	}
	_, found, err := model.SetGroupIQChecksEnabled(request.Group, request.Enabled)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !found {
		common.ApiErrorMsg(c, "group not found")
		return
	}
	common.ApiSuccess(c, nil)
}

// DeleteGroupIQChecks removes a group's checking with everything it recorded.
// It is what the delete of a card does: a group checked by several services or
// models is one thing to the reader, so it is removed as one and not a check
// at a time. The group itself is not touched, only its checks.
func DeleteGroupIQChecks(c *gin.Context) {
	var request struct {
		Group string `json:"group"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	request.Group = strings.TrimSpace(request.Group)
	if request.Group == "" {
		common.ApiErrorMsg(c, "invalid group")
		return
	}
	removed, err := model.DeleteGroupIQChecks(request.Group)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if removed == 0 {
		common.ApiErrorMsg(c, "group not found")
		return
	}
	common.ApiSuccess(c, nil)
}

// ReorderGroupIQTargets writes the order an administrator dragged the board's
// cards into. The ids must name every target and nothing else, so a client
// cannot drop or smuggle rows through a reorder.
//
// A board row is made by a tag, so a card dragged into another row only stays
// there if it takes that row's tag. row_tags holds the tags that changed, by
// target id as JSON object keys are text; they are saved with the order, in
// one transaction, or not at all. Each is checked by the rule a tag is saved
// by anywhere else. Without row_tags the call only writes the order, as before.
func ReorderGroupIQTargets(c *gin.Context) {
	var request struct {
		IDs     []int             `json:"ids"`
		RowTags map[string]string `json:"row_tags"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	targets, err := model.ListGroupIQTargets()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	existing := make(map[int]bool, len(targets))
	for _, target := range targets {
		existing[target.Id] = true
	}
	if len(request.IDs) != len(existing) {
		common.ApiError(c, common.NewMessage("The order must list every detection target once"))
		return
	}
	for _, id := range request.IDs {
		if !existing[id] {
			common.ApiError(c, common.NewMessage("The order must list every detection target once"))
			return
		}
	}
	rowTags := make(map[int]string, len(request.RowTags))
	for key, tag := range request.RowTags {
		id, err := strconv.Atoi(key)
		// The row tag is a free label; it only has to be short enough to sit
		// on a row heading and to fit its column.
		tag = strings.TrimSpace(tag)
		if err != nil || !existing[id] {
			common.ApiError(c, common.NewMessage("The changed tags must name targets in the order"))
			return
		}
		if len(tag) > 32 {
			common.ApiError(c, common.NewMessage("Row tag is too long"))
			return
		}
		rowTags[id] = tag
	}
	if err := model.ReorderGroupIQTargets(request.IDs, rowTags); err != nil {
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
