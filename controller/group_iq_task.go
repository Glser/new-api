package controller

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// groupIQHandler checks the configured "group + model" targets for reasoning
// quality. The scheduler wakes it on a fixed cadence; each wake checks only the
// targets whose own interval has elapsed, so every target can keep a different
// interval without a task type per interval.
type groupIQHandler struct{}

// groupIQWakeInterval is how often a scheduled pass starts when nothing is
// running. A target's interval is rounded up to a multiple of this.
const groupIQWakeInterval = time.Minute

func (groupIQHandler) Type() string { return model.SystemTaskTypeGroupIQ }

// Enabled folds "is any target due" into the scheduler's switch, the way the
// Midjourney poll does: a wake with nothing due creates no task row. It also
// sweeps tokens left by an interrupted check, since this runs on every wake
// whether or not a target is due.
func (groupIQHandler) Enabled() bool {
	service.GroupIQDestroyStrayTokens()
	due, err := model.HasDueGroupIQTargets(common.GetTimestamp())
	if err != nil {
		common.SysError(common.LogText("group iq: failed to look for due targets: %v", err))
	}
	return due
}

// Interval is how often the handler looks for due targets, not how often a
// target is checked: a target's own interval decides that.
func (groupIQHandler) Interval() time.Duration { return groupIQWakeInterval }

func (groupIQHandler) NewPayload() any { return nil }

// groupIQTaskPayload controls one pass. Manual is set by the administrator's
// "check all" button and checks every enabled target regardless of its
// interval. TargetID restricts a manual run to one target.
//
// The payload is stored with the task and shown in the task list, so it never
// carries a key. ManualKeyRef is a random id that only says which parked key
// (service.GroupIQHoldManualKey) this check may take when it starts.
type groupIQTaskPayload struct {
	Manual       bool   `json:"manual,omitempty"`
	TargetID     int    `json:"target_id,omitempty"`
	Group        string `json:"group,omitempty"`
	ManualKeyRef string `json:"manual_key_ref,omitempty"`
}

func (groupIQHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	payload := groupIQTaskPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	// The key leaves memory here whatever happens next: a pass that fails
	// before its check must not leave it waiting.
	var manualKey string
	if payload.ManualKeyRef != "" {
		var ok bool
		manualKey, ok = service.TakeGroupIQManualKey(payload.ManualKeyRef)
		if !ok {
			err := errors.New("the key typed in for this check is no longer available; start the check again")
			finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
			return
		}
	}
	summary := runGroupIQPass(ctx, payload, manualKey, service.NewSystemTaskProgressReporter(task, runnerID))
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// groupIQPassSummary is what one pass did. Failed counts targets whose check
// could not produce a score, such as an unreachable gateway or a refused key.
type groupIQPassSummary struct {
	Checked int `json:"checked"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// groupIQMaxPerPass bounds how many targets one pass checks. Only one pass
// runs at a time, so without a bound a large board could hold the task for
// hours; the rest is picked up by the next wake.
const groupIQMaxPerPass = 10

// groupIqTargetsForPass lists the targets a pass checks. A manual pass takes
// enabled targets by id, by group, or all of them; a scheduled pass takes the
// due ones.
func groupIqTargetsForPass(payload groupIQTaskPayload) ([]*model.GroupIQTarget, error) {
	if !payload.Manual {
		targets, err := model.DueGroupIQTargets(common.GetTimestamp())
		if err != nil {
			return nil, err
		}
		selected := model.OneDueTargetPerGroup(targets)
		return selected[:min(len(selected), groupIQMaxPerPass)], nil
	}
	var targets []*model.GroupIQTarget
	err := model.DB.Where("enabled = ?", true).Order("id asc").Find(&targets).Error
	if err != nil {
		return nil, err
	}
	if payload.TargetID <= 0 && payload.Group == "" {
		return targets, nil
	}
	selected := make([]*model.GroupIQTarget, 0, len(targets))
	for _, target := range targets {
		if payload.TargetID > 0 && target.Id != payload.TargetID {
			continue
		}
		if payload.Group != "" && target.Group != payload.Group {
			continue
		}
		selected = append(selected, target)
	}
	return selected, nil
}

func runGroupIQPass(ctx context.Context, payload groupIQTaskPayload, manualKey string, report func(processed, total int)) *groupIQPassSummary {
	targets, err := groupIqTargetsForPass(payload)
	if err != nil {
		common.SysError(common.LogText("group iq: failed to list targets for a pass: %v", err))
		return &groupIQPassSummary{}
	}
	summary := &groupIQPassSummary{}
	total := len(targets)
	if report != nil {
		report(0, total)
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		summary.Checked++
		// A typed-in key belongs to the one target it was typed for; the
		// trigger endpoint refuses it for anything broader. Every other check
		// issues a token as usual.
		key := ""
		if target.Id == payload.TargetID {
			key = manualKey
		}
		status := checkGroupIQTarget(ctx, target, payload.Manual, key)
		switch status {
		case model.GroupIQRunStatusSucceeded:
			summary.Passed++
		case model.GroupIQRunStatusFailed:
			summary.Failed++
		default:
			summary.Skipped++
		}
		if report != nil {
			report(summary.Checked, total)
		}
	}
	return summary
}

// checkGroupIQTarget runs one check and records it, returning the run status.
// The target is stamped as running first, so a pass that outlives a target's
// interval does not check it twice. A typed-in key, when given, is used for
// this check alone; the run records only that one was used.
func checkGroupIQTarget(ctx context.Context, target *model.GroupIQTarget, manual bool, manualKey string) string {
	startedAt := common.GetTimestamp()
	started, err := model.MarkGroupIQTargetRunStart(target, manual, startedAt)
	if err != nil {
		return model.GroupIQRunStatusFailed
	}
	if !started {
		return "skipped"
	}

	credential := service.GroupIQCredential{Issued: true}
	if manualKey != "" {
		credential = service.GroupIQCredential{Key: manualKey}
	}
	outcome := service.RunGroupIQCheck(ctx, target, credential)
	run := &model.GroupIQRun{
		TargetId:         target.Id,
		Group:            target.Group,
		ModelName:        target.ModelName,
		ProviderEndpoint: target.ProviderEndpoint,
		Provider:         target.GroupIQProviderName(),
		Scope:            target.GroupIQScopeName(),
		Status:           outcome.Status,
		Trigger:          "scheduled",
		ManualKey:        manualKey != "",
	}
	if manual {
		run.Trigger = "manual"
	}
	if outcome.Provider != nil {
		result := outcome.Provider
		if run.Provider == model.GroupIQProviderManxue && run.Status == model.GroupIQRunStatusSucceeded && result.PelicanHTML != "" {
			run.PelicanHTML = []byte(result.PelicanHTML)
		}
		run.ProviderRecordID = result.ProviderRecordID
		run.ProviderReportID = result.ProviderReportID
		run.ReportExpiresAt = result.ReportExpiresAt
		if result.QuestionID != "" {
			run.QuestionID = result.QuestionID
		}
		run.Planned = result.Planned
		run.OK = result.OK
		run.Wrong = result.Wrong
		run.Errors = result.Errors
		run.ReasoningTokens = result.ReasoningTokens
		run.MinReasoningTokens = result.MinReasoning
		run.MaxReasoningTokens = result.MaxReasoning
		run.LatencyMs = result.LatencyMs
		run.OfficialOK = result.OfficialOK
		run.OfficialGraded = result.OfficialGraded
		run.OfficialReasoning = result.OfficialReason
		run.OfficialReasoningMin = result.OfficialReasonMin
		run.OfficialReasoningMax = result.OfficialReasonMax
		run.OfficialLatencyMin = result.OfficialLatMin
		run.OfficialLatencyMax = result.OfficialLatMax
		run.HasScore = result.HasScore
		run.Score = result.Score
		run.Tokens = result.Tokens
		run.ErrorCode = result.ProviderErrorCode
		// A service that failed carries its own reason on the outcome; an
		// succeeded one may carry what the score rests on, which the run
		// keeps only when nothing else says why.
		if result.ErrorMessage != "" {
			run.ErrorDetail = result.ErrorMessage
		}
	}
	if outcome.Err != nil {
		run.ErrorDetail = outcome.Err.Error()
	}
	if outcome.Status == model.GroupIQRunStatusFailed && run.ErrorCode == "" && outcome.Err == nil {
		run.ErrorCode = "ALL_ATTEMPTS_FAILED"
	}
	if err := model.InsertGroupIQRun(run); err != nil {
		common.SysError(common.LogText("group iq: failed to save run for target %d", target.Id))
	}
	if err := model.MarkGroupIQRunEnd(target, outcome.Status); err != nil {
		common.SysError(common.LogText("group iq: failed to update target %d", target.Id))
	}
	return outcome.Status
}
