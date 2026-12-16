package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
	// GroupRunAt is when the group this target belongs to was last checked,
	// by whichever of its targets. The group is due when its interval has
	// passed since then, so a group is checked once an interval however many
	// targets it has; which of them runs is settled by LastRunAt, each
	// target's own last run. A row from before this column existed reads 0
	// and is moved to the time of its own last run when the column is added.
	GroupRunAt int64 `json:"group_run_at" gorm:"bigint;default:0"`
	CreatedAt  int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt  int64 `json:"updated_at" gorm:"bigint"`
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
	// Artwork shares the run's retention and permissions. Never load it for the board.
	PelicanHTML         []byte `json:"-" gorm:"size:1048576"`
	HasPelicanAnimation bool   `json:"has_pelican_animation,omitempty" gorm:"default:false"`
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
//
// A board row is made by a tag: cards that share one are laid out together.
// So that a card dragged into another row stays there, the targets named in
// rowTags are given their new tag in the same save as the order, and never
// one without the other. The caller has trimmed and checked every tag by the
// rule a tag is saved by anywhere else. A tag named there that is not among
// the ids is refused, and the whole save with it.
func ReorderGroupIQTargets(ids []int, rowTags map[int]string) error {
	if len(ids) == 0 {
		return nil
	}
	named := make(map[int]bool, len(ids))
	for _, id := range ids {
		named[id] = true
	}
	for id := range rowTags {
		if !named[id] {
			return fmt.Errorf("target %d is not in the order", id)
		}
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		for index, id := range ids {
			changes := map[string]any{"sort_order": index + 1}
			if tag, moved := rowTags[id]; moved {
				changes["row_tag"] = tag
			}
			if err := tx.Model(&GroupIQTarget{}).Where("id = ?", id).
				Updates(changes).Error; err != nil {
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

// SaveGroupIQChecks makes a group's targets exactly the ones given, in one
// transaction, so that a group with several checks is saved whole or not at
// all. A target in `checks` with an Id is updated, one without is created,
// and a target of the group that is not in `checks` is deleted with its run
// history. The card's own properties (icon, row tag) are those of the first
// check, and every check of the group gets them, as the board reads one card
// per group. A new target starts last on the board, and enabled as a new
// target always does; an existing one keeps its own state. The group must be
// the same on every check.
func SaveGroupIQChecks(checks []*GroupIQTarget) error {
	if len(checks) == 0 {
		return errors.New("a group needs at least one check")
	}
	group := checks[0].Group
	for _, check := range checks {
		if check.Group != group {
			return errors.New("every check of a group must name that group")
		}
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var current []*GroupIQTarget
		groupColumn := clause.Column{Name: "group"}
		if err := tx.Where("? = ?", groupColumn, group).Order("id asc").Find(&current).Error; err != nil {
			return err
		}
		kept := make(map[int]struct{}, len(checks))
		for _, check := range checks {
			check.Group = group
			check.Icon = checks[0].Icon
			check.VendorID = checks[0].VendorID
			check.RowTag = checks[0].RowTag
			if check.Id != 0 {
				kept[check.Id] = struct{}{}
				// The row is named in the condition: given a pointer, the
				// query builder does not read the primary key off it, and an
				// update with no condition would reach every row of the table.
				idColumn := clause.Column{Name: "id"}
				changes := map[string]any{
					"icon": check.Icon, "vendor_id": check.VendorID, "provider_model_id": check.ProviderModelID,
					"model_name": check.ModelName, "effort": check.Effort, "interval_minutes": check.IntervalMinutes,
					"quiet_start": check.QuietStart, "quiet_end": check.QuietEnd, "runs": check.Runs,
					"provider_endpoint": check.ProviderEndpoint, "provider": check.Provider, "scope": check.Scope,
					"row_tag": check.RowTag, "updated_at": common.GetTimestamp(),
				}
				result := tx.Model(&GroupIQTarget{}).
					Where("? = ? AND ? = ?", idColumn, check.Id, clause.Column{Name: "group"}, group).
					Updates(changes)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected == 0 {
					return fmt.Errorf("check %d is not a check of this group", check.Id)
				}
				continue
			}
			// A new card starts last; a check added to a group that is already
			// on the board sits beside the group's other checks, at their position.
			if check.SortOrder == 0 {
				var position int
				if err := tx.Model(&GroupIQTarget{}).Where("? = ?", groupColumn, group).
					Select("COALESCE(MIN(sort_order), 0)").Scan(&position).Error; err != nil {
					return err
				}
				if position == 0 {
					if err := tx.Model(&GroupIQTarget{}).Select("COALESCE(MAX(sort_order), 0)").Scan(&position).Error; err != nil {
						return err
					}
					position++
				}
				check.SortOrder = position
			}
			if err := tx.Create(check).Error; err != nil {
				return err
			}
		}
		for _, target := range current {
			if _, ok := kept[target.Id]; ok {
				continue
			}
			if err := tx.Where("target_id = ?", target.Id).Delete(&GroupIQRun{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(target).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteGroupIQChecks removes every check of a group with its run history, in
// one transaction, and returns how many checks it removed. It is what the
// delete of a card does: to the reader a group's checking is one thing however
// many services or models check it, so it goes as one thing and not a check
// at a time.
func DeleteGroupIQChecks(group string) (int64, error) {
	var removed int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		groupColumn := clause.Column{Name: "group"}
		var ids []int
		if err := tx.Model(&GroupIQTarget{}).Where("? = ?", groupColumn, group).
			Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("target_id IN ?", ids).Delete(&GroupIQRun{}).Error; err != nil {
			return err
		}
		result := tx.Where("id IN ?", ids).Delete(&GroupIQTarget{})
		if result.Error != nil {
			return result.Error
		}
		removed = result.RowsAffected
		return nil
	})
	return removed, err
}

// SetGroupIQChecksEnabled turns every check of a group on or off in one
// statement. It is the one switch of a card: a group with several checks is
// checked once an interval and turns over between them, so the switch is the
// group's and not a check's. What each check looks at is left as it is, for
// when the group is turned on again. The second return says whether the group
// had a check at all: it is not read off the rows the statement changed, as
// setting a group already as asked changes none.
func SetGroupIQChecksEnabled(group string, enabled bool) (changed int64, found bool, err error) {
	groupColumn := clause.Column{Name: "group"}
	var count int64
	if err = DB.Model(&GroupIQTarget{}).Where("? = ?", groupColumn, group).Count(&count).Error; err != nil || count == 0 {
		return 0, false, err
	}
	result := DB.Model(&GroupIQTarget{}).
		Where("? = ?", groupColumn, group).
		Update("enabled", enabled)
	return result.RowsAffected, true, result.Error
}

// MarkGroupIQTargetRunStart stamps a target as being checked. It records the
// start time, so the target is not picked again until one interval has passed
// since this check began, however long the check takes.
// MarkGroupIQTargetRunStart records that a target's check began at startedAt.
// For a scheduled check the target is found due again first, as it was picked
// a moment ago and another pass may have got to its group since; a manual
// check runs whatever the clock says. The group's clock moves with the check,
// whichever of the group's targets ran, so nothing in the group is due again
// until the interval is up. The time is given by the caller, which is what
// lets a test move the clock.
func MarkGroupIQTargetRunStart(target *GroupIQTarget, manual bool, startedAt int64) (bool, error) {
	query := DB.Model(&GroupIQTarget{})
	if !manual {
		query = dueGroupIQTargets(startedAt)
	}
	result := query.Where("id = ?", target.Id).Updates(map[string]any{"last_run_at": startedAt, "last_run_status": GroupIQRunStatusRunning, "updated_at": startedAt})
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	return true, MoveGroupIQRunClock(target, startedAt)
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
	run.HasPelicanAnimation = len(run.PelicanHTML) > 0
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
	err := filter.query().Omit("PelicanHTML").Order("id desc").Limit(limit).Find(&runs).Error
	return runs, err
}

// GetGroupIQPelicanHTML uses the same target and historical group as the report.
func GetGroupIQPelicanHTML(filter GroupIQRunFilter, runID int64) (string, error) {
	var run GroupIQRun
	err := filter.query().Select("pelican_html").
		Where("id = ? AND provider = ? AND status = ? AND has_pelican_animation = ?", runID, GroupIQProviderManxue, GroupIQRunStatusSucceeded, true).
		Take(&run).Error
	return string(run.PelicanHTML), err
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
// target is due once its interval has elapsed since its group was last
// checked, by any of the group's targets. A group with no check yet is due.
//
// Several targets of one group are due together. OneDueTargetPerGroup then
// keeps one of them for this pass, the one that has gone longest without a
// run of its own, so the group's checks take turns.
var groupIQBeijingTime = time.FixedZone("UTC+8", 8*60*60)

func dueGroupIQTargets(now int64) *gorm.DB {
	clock := time.Unix(now, 0).In(groupIQBeijingTime).Format("15:04")
	// Canonical HH:MM values sort in clock order. Equal endpoints disable quiet hours.
	return DB.Model(&GroupIQTarget{}).Where("enabled = ? AND group_run_at + interval_minutes * 60 <= ?", true, now).
		Where(`quiet_start = quiet_end OR
   (quiet_start < quiet_end AND (? < quiet_start OR ? >= quiet_end)) OR
   (quiet_start > quiet_end AND ? >= quiet_end AND ? < quiet_start)`, clock, clock, clock, clock)
}

func DueGroupIQTargets(now int64) ([]*GroupIQTarget, error) {
	var targets []*GroupIQTarget
	// Oldest own last run first: among the targets a group makes due together,
	// that is the one whose turn it is. The id only settles a tie that has
	// never been broken, as between two targets that have never run.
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

// OneDueTargetPerGroup keeps one target for each group out of the due ones:
// the one that has gone longest without a run of its own, which is the first
// the given order puts there. A group that is checked by several services or
// models is checked once per interval, and turns over to the next of them
// each time: the run moves the group's clock, not the others' own.
func OneDueTargetPerGroup(due []*GroupIQTarget) []*GroupIQTarget {
	seen := make(map[string]struct{}, len(due))
	kept := make([]*GroupIQTarget, 0, len(due))
	for _, target := range due {
		if _, ok := seen[target.Group]; ok {
			continue
		}
		seen[target.Group] = struct{}{}
		kept = append(kept, target)
	}
	return kept
}

// InitializeGroupRunAt gives every target the group clock it would have had,
// the first time the column is met: the time of its own last run. Without it
// every target that had run would read as never run, and would be found due
// at once when the new build starts. It is safe to run on every start, as it
// only touches rows whose clock is still unset and that carry a last run.
func InitializeGroupRunAt() error {
	return DB.Model(&GroupIQTarget{}).
		Where("group_run_at = ? AND last_run_at > ?", 0, 0).
		Update("group_run_at", gorm.Expr("last_run_at")).Error
}

// MarkGroupIQRunEnd closes a check of a group. The target that ran gets its
// last-run status, as it always did. Nothing else is written here: the group's
// clock was moved when the check began, which is what makes the group's checks
// take turns instead of each running on its own.
func MarkGroupIQRunEnd(target *GroupIQTarget, status string) error {
	now := common.GetTimestamp()
	return DB.Model(&GroupIQTarget{}).Where("id = ?", target.Id).
		Updates(map[string]any{"last_run_status": status, "updated_at": now}).Error
}

// MoveGroupIQRunClock records that the group of a target was checked at
// startedAt: every enabled target of the group gets that time as the group's
// clock, the one that ran included. They are due again together when the
// interval has passed, and none of them before. A paused target keeps its
// clock: switched back on, it is due at once and takes the next turn.
func MoveGroupIQRunClock(target *GroupIQTarget, startedAt int64) error {
	groupColumn := clause.Column{Name: "group"}
	return DB.Model(&GroupIQTarget{}).
		Where("? = ? AND enabled = ?", groupColumn, target.Group, true).
		Updates(map[string]any{"group_run_at": startedAt}).Error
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
