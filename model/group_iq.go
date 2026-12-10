package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

const (
	GroupIQRunStatusRunning   = "running"
	GroupIQRunStatusSucceeded = "succeeded"
	GroupIQRunStatusFailed    = "failed"
)

// The detection services a target can be checked by. Each speaks its own API,
// so the service is part of a target, not a setting: two targets can be
// checked by two different services at the same time.
const (
	// GroupIQProviderZtest is ztest.ai, a retired detection service. New
	// targets cannot name it; rows that still do are read by
	// GroupIQProviderName as chanshui, and editing such a row moves it over.
	GroupIQProviderZtest = "ztest"
	// GroupIQProviderChanshui is chanshui.dev. It scores a group on a fixed
	// reasoning paper, or audits it as a whole.
	GroupIQProviderChanshui = "chanshui"
	// GroupIQProviderManxue is manxue.ai. Its pelican-ride check has a model
	// draw a single-file HTML animation and classifies the source as normal,
	// degraded or unknown.
	GroupIQProviderManxue = "manxue"
)

// GroupIQProviders lists the detection services a target can use, in the order
// the console offers them. The first is what a new target starts with.
var GroupIQProviders = []string{GroupIQProviderChanshui, GroupIQProviderManxue}

// IsGroupIQProvider reports whether name is a detection service a target can be
// checked by.
func IsGroupIQProvider(name string) bool {
	for _, provider := range GroupIQProviders {
		if provider == name {
			return true
		}
	}
	return false
}

// What a detection service is asked to measure. Not every service offers both:
// chanshui offers reasoning and the whole audit.
const (
	// GroupIQScopeReasoning is the reasoning test alone.
	GroupIQScopeReasoning = "reasoning"
	// GroupIQScopeAudit is the whole audit: model fingerprint, hidden
	// instructions, tools, web, reasoning, vision and the rest.
	GroupIQScopeAudit = "audit"
)

// GroupIQTarget is one "group + model" pair that is checked for reasoning
// quality. Each row keeps its own interval and last-run time, so a scheduled
// pass picks up only the rows that are due.
//
// Provider and Scope were added after the first release. A row saved before
// then has neither, which reads as the empty string; GroupIQProviderName and
// GroupIQScopeName map that onto what the row was at the time.
type GroupIQTarget struct {
	Icon string `json:"icon" gorm:"size:128"`
	// Previous targets selected their icon through a vendor.
	VendorID         int      `json:"-" gorm:"default:0"`
	VendorIcon       string   `json:"vendor_icon,omitempty" gorm:"->;-:migration"`
	GroupDescription string   `json:"group_description,omitempty" gorm:"-"`
	CacheHitRate     *float64 `json:"cache_hit_rate,omitempty" gorm:"-"`
	Availability     *float64 `json:"availability,omitempty" gorm:"-"`
	GroupRatio       *float64 `json:"group_ratio,omitempty" gorm:"-"`
	PriceCurrency    string   `json:"price_currency,omitempty" gorm:"-"`
	Id               int      `json:"id" gorm:"primary_key"`
	Group            string   `json:"group" gorm:"type:varchar(64);index:idx_group_iq_target_group_name,unique"`
	ProviderModelID  string   `json:"provider_model_id" gorm:"type:varchar(128)"`
	ModelName        string   `json:"model_name" gorm:"type:varchar(255);index:idx_group_iq_target_group_name,unique"`
	Effort           string   `json:"effort" gorm:"type:varchar(32)"`
	IntervalMinutes  int      `json:"interval_minutes"`
	QuietStart       string   `json:"quiet_start" gorm:"size:5;not null;default:02:00"`
	QuietEnd         string   `json:"quiet_end" gorm:"size:5;not null;default:08:00"`
	Runs             int      `json:"runs"`
	ProviderEndpoint string   `json:"provider_endpoint" gorm:"type:varchar(255)"`
	// Provider is the detection service that runs the check, one of the
	// GroupIQProvider values.
	Provider string `json:"provider" gorm:"type:varchar(32);default:''"`
	// Scope is what the service measures, one of the GroupIQScope values.
	Scope string `json:"scope" gorm:"type:varchar(32);default:''"`
	// SortOrder is the board position an administrator dragged the card to.
	// A row saved before the column existed reads as 0 and keeps its id
	// order; a new target takes max+1 so it lands last, and a reorder
	// rewrites every listed row.
	SortOrder int `json:"sort_order" gorm:"default:0"`
	// RowTag is a free label an administrator gives a target to pin the
	// cards that share it onto the same board row. Empty reads as untagged.
	RowTag        string `json:"row_tag" gorm:"type:varchar(32);default:''"`
	Enabled       bool   `json:"enabled"`
	LastRunAt     int64  `json:"last_run_at" gorm:"bigint;default:0"`
	LastRunStatus string `json:"last_run_status" gorm:"type:varchar(32);default:''"`
	CreatedAt     int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt     int64  `json:"updated_at" gorm:"bigint"`
}

// GroupIQProviderName is the detection service of a target. A row from before
// the field existed was checked by ztest, which is retired: such a row and one
// still naming ztest are read as chanshui, the service that replaced it.
func (target *GroupIQTarget) GroupIQProviderName() string {
	if target.Provider == GroupIQProviderManxue {
		return GroupIQProviderManxue
	}
	return GroupIQProviderChanshui
}

// GroupIQScopeName is what a target's service measures. A row from before the
// field existed was checked for reasoning only.
func (target *GroupIQTarget) GroupIQScopeName() string {
	if target.Scope == GroupIQScopeAudit {
		return GroupIQScopeAudit
	}
	return GroupIQScopeReasoning
}

// GroupIQRun is the outcome of one check of one target. The provider's numbers
// are stored as they were returned, so a report stays comparable with the
// official baseline it was measured against. The provider's result key stays
// in memory only: it unlocks per-attempt answers and is never persisted. No
// gateway key is ever stored here either.
type GroupIQRun struct {
	Id               int64  `json:"id" gorm:"primary_key"`
	TargetId         int    `json:"target_id" gorm:"index:idx_group_iq_run_target_id"`
	Group            string `json:"group" gorm:"type:varchar(64);index:idx_group_iq_run_group_created"`
	ModelName        string `json:"model_name" gorm:"type:varchar(255)"`
	ProviderModelID  string `json:"provider_model_id" gorm:"type:varchar(128)"`
	ProviderEndpoint string `json:"provider_endpoint" gorm:"type:varchar(255)"`
	// Provider and Scope name the detection service that ran this check and
	// what it measured, as they were configured at the time.
	Provider string `json:"provider" gorm:"type:varchar(32);default:''"`
	Scope    string `json:"scope" gorm:"type:varchar(32);default:''"`
	Effort   string `json:"effort" gorm:"type:varchar(32)"`
	Status   string `json:"status" gorm:"type:varchar(32)"`
	Trigger  string `json:"trigger" gorm:"type:varchar(32)"`
	// ManualKey records that this check ran with a key an administrator typed
	// in for it. The key itself is never stored, only that it was used.
	ManualKey            bool   `json:"manual_key"`
	ProviderReportID     string `json:"provider_report_id,omitempty" gorm:"type:varchar(128)"`
	ReportExpiresAt      int64  `json:"report_expires_at,omitempty"`
	ProviderRecordID     string `json:"provider_record_id" gorm:"type:varchar(128);default:''"`
	QuestionID           string `json:"question_id" gorm:"type:varchar(64);default:''"`
	Planned              int    `json:"planned"`
	OK                   int    `json:"ok"`
	Wrong                int    `json:"wrong"`
	Errors               int    `json:"errors"`
	ReasoningTokens      int    `json:"reasoning_tokens"`
	MinReasoningTokens   int    `json:"min_reasoning_tokens"`
	MaxReasoningTokens   int    `json:"max_reasoning_tokens"`
	LatencyMs            int64  `json:"latency_ms"`
	OfficialOK           int    `json:"official_ok"`
	OfficialGraded       int    `json:"official_graded"`
	OfficialReasoning    int    `json:"official_reasoning"`
	OfficialReasoningMin int    `json:"official_reasoning_min"`
	OfficialReasoningMax int    `json:"official_reasoning_max"`
	OfficialLatencyMin   int64  `json:"official_latency_min"`
	OfficialLatencyMax   int64  `json:"official_latency_max"`
	// Score is the service's own 0-100 score of this check: the paper score of
	// a reasoning test, or the total of an audit. ztest gives no score, so it
	// is 0 there and the figures below are what its result rests on.
	Score    int  `json:"score"`
	HasScore bool `json:"has_score" gorm:"default:false"`
	// Tokens is how many tokens the check used, when the service reports it.
	Tokens      int    `json:"tokens"`
	ErrorCode   string `json:"error_code" gorm:"type:varchar(64);default:''"`
	ErrorDetail string `json:"error_detail" gorm:"type:varchar(512);default:''"`
	CreatedAt   int64  `json:"created_at" gorm:"bigint;index:idx_group_iq_run_group_created"`
}

func (target *GroupIQTarget) BeforeCreate(_ *gorm.DB) error {
	now := common.GetTimestamp()
	if target.CreatedAt == 0 {
		target.CreatedAt = now
	}
	target.UpdatedAt = now
	return nil
}

func (target *GroupIQTarget) BeforeUpdate(_ *gorm.DB) error {
	target.UpdatedAt = common.GetTimestamp()
	return nil
}

func ListGroupIQTargets() ([]*GroupIQTarget, error) {
	var targets []*GroupIQTarget
	err := DB.Model(&GroupIQTarget{}).
		Select("group_iq_targets.*, vendors.icon AS vendor_icon").
		Joins("LEFT JOIN vendors ON vendors.id = group_iq_targets.vendor_id AND vendors.deleted_at IS NULL").
		Order("group_iq_targets.sort_order asc, group_iq_targets.id asc").Find(&targets).Error
	return targets, err
}

func GetGroupIQTargetByID(id int) (*GroupIQTarget, error) {
	var target GroupIQTarget
	if err := DB.First(&target, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &target, nil
}

func (target *GroupIQTarget) Insert() error {
	if target.SortOrder == 0 {
		// A new card starts last; an explicit value (a test) is kept as given.
		var max int
		if err := DB.Model(&GroupIQTarget{}).Select("COALESCE(MAX(sort_order), 0)").Scan(&max).Error; err != nil {
			return err
		}
		target.SortOrder = max + 1
	}
	return DB.Create(target).Error
}

// ReorderGroupIQTargets rewrites the board order to the given target ids. The
// caller checks the ids are exactly the existing targets, so every row is
// named and each lands where its id sits in the list.
func ReorderGroupIQTargets(ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		for index, id := range ids {
			if err := tx.Model(&GroupIQTarget{}).Where("id = ?", id).
				Update("sort_order", index+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (target *GroupIQTarget) Update() error {
	return DB.Model(target).Select("group", "icon", "vendor_id", "provider_model_id", "model_name", "effort", "interval_minutes", "quiet_start", "quiet_end", "runs",
		"provider_endpoint", "provider", "scope", "row_tag", "enabled").Updates(target).Error
}

func (target *GroupIQTarget) Delete() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("target_id = ?", target.Id).Delete(&GroupIQRun{}).Error; err != nil {
			return err
		}
		return tx.Delete(target).Error
	})
}

// MarkGroupIQTargetRunStart stamps a target as being checked. It records the
// start time, so the target is not picked again until one interval has passed
// since this check began, however long the check takes.
func MarkGroupIQTargetRunStart(targetId int, manual bool) (bool, error) {
	now := common.GetTimestamp()
	query := DB.Model(&GroupIQTarget{})
	if !manual {
		query = dueGroupIQTargets(now)
	}
	result := query.Where("id = ?", targetId).Updates(map[string]any{"last_run_at": now, "last_run_status": GroupIQRunStatusRunning, "updated_at": now})
	return result.RowsAffected > 0, result.Error
}

// MarkGroupIQTargetRunEnd records how the check of a target ended. A failed
// check still counts as its last run, so a broken target is retried after its
// interval instead of on every pass.
func MarkGroupIQTargetRunEnd(targetId int, status string) error {
	return DB.Model(&GroupIQTarget{}).Where("id = ?", targetId).
		Updates(map[string]any{"last_run_status": status, "updated_at": common.GetTimestamp()}).Error
}

func InsertGroupIQRun(run *GroupIQRun) error {
	if run.CreatedAt == 0 {
		run.CreatedAt = common.GetTimestamp()
	}
	return DB.Create(run).Error
}

// GroupIQRunFilter narrows the run history. Every field is optional.
type GroupIQRunFilter struct {
	Group   string
	Target  int
	MaxRows int
}

func (filter GroupIQRunFilter) query() *gorm.DB {
	query := DB.Model(&GroupIQRun{})
	if filter.Group != "" {
		query = query.Where(map[string]any{"group": filter.Group})
	}
	if filter.Target > 0 {
		query = query.Where("target_id = ?", filter.Target)
	}
	return query
}

func ListGroupIQRuns(filter GroupIQRunFilter) ([]*GroupIQRun, error) {
	limit := filter.MaxRows
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	var runs []*GroupIQRun
	err := filter.query().Order("id desc").Limit(limit).Find(&runs).Error
	return runs, err
}

// GroupIQHistorySlots is how many earlier checks the board draws for a target.
// It matches the width of a board card's strip of recent checks.
const GroupIQHistorySlots = 18

// DeleteGroupIQRunsOlderThan drops runs created before cutoff. The newest run
// of every target is kept so the board never loses a target's last result.
func DeleteGroupIQRunsOlderThan(cutoff int64) (int64, error) {
	if cutoff <= 0 {
		return 0, nil
	}
	var newestIds []int64
	if err := DB.Model(&GroupIQRun{}).Select("MAX(id)").Group("target_id").Pluck("MAX(id)", &newestIds).Error; err != nil {
		return 0, err
	}
	var ids []int64
	query := DB.Model(&GroupIQRun{}).Where("created_at < ?", cutoff)
	if len(newestIds) > 0 {
		query = query.Where("id NOT IN ?", newestIds)
	}
	if err := query.Limit(5000).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	result := DB.Where("id IN ?", ids).Delete(&GroupIQRun{})
	return result.RowsAffected, result.Error
}

// dueGroupIQTargets is the query behind both due-target lookups: an enabled
// target is due once its interval has elapsed since its last run. A target with
// no run yet is due.
var groupIQBeijingTime = time.FixedZone("UTC+8", 8*60*60)

func dueGroupIQTargets(now int64) *gorm.DB {
	clock := time.Unix(now, 0).In(groupIQBeijingTime).Format("15:04")
	// Canonical HH:MM values sort in clock order. Equal endpoints disable quiet hours.
	return DB.Model(&GroupIQTarget{}).Where("enabled = ? AND last_run_at + interval_minutes * 60 <= ?", true, now).
		Where(`quiet_start = quiet_end OR
   (quiet_start < quiet_end AND (? < quiet_start OR ? >= quiet_end)) OR
   (quiet_start > quiet_end AND ? >= quiet_end AND ? < quiet_start)`, clock, clock, clock, clock)
}

func DueGroupIQTargets(now int64) ([]*GroupIQTarget, error) {
	var targets []*GroupIQTarget
	err := dueGroupIQTargets(now).Order("last_run_at asc, id asc").Find(&targets).Error
	return targets, err
}

// HasDueGroupIQTargets reports whether any target is due. The scheduler asks
// this on every wake, so it stops at the first row instead of loading targets.
func HasDueGroupIQTargets(now int64) (bool, error) {
	var first GroupIQTarget
	err := dueGroupIQTargets(now).Select("id").Limit(1).Find(&first).Error
	return first.Id != 0, err
}

// RenameGroupIQTargets moves every target of a group to its new name. Run
// history keeps the name it was measured under.
func RenameGroupIQTargets(tx *gorm.DB, oldName, newName string) error {
	return tx.Model(&GroupIQTarget{}).Where(commonGroupCol+" = ?", oldName).Update("group", newName).Error
}

// HasGroupIQTargets reports whether a group has at least one target.
func HasGroupIQTargets(tx *gorm.DB, group string) (bool, error) {
	var count int64
	err := tx.Model(&GroupIQTarget{}).Where(commonGroupCol+" = ?", group).Count(&count).Error
	return count > 0, err
}

// DeleteGroupIQTargetsByGroup removes a group's targets and their run history.
func DeleteGroupIQTargetsByGroup(tx *gorm.DB, group string) error {
	var ids []int
	if err := tx.Model(&GroupIQTarget{}).Where(commonGroupCol+" = ?", group).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if err := tx.Where("target_id IN ?", ids).Delete(&GroupIQRun{}).Error; err != nil {
		return err
	}
	return tx.Where("id IN ?", ids).Delete(&GroupIQTarget{}).Error
}
