package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// One check of one target runs with one of two credentials: a short-lived
// gateway token that the check issues for itself, locked to the target's group
// and model and destroyed when the check ends; or a key an administrator typed
// in for that check alone. No key is ever logged or stored.
//
// The issued token's key exists only in memory for the length of the check.

const (
	// groupIQTokenLifetime bounds how long an issued token can be used. It is
	// an absolute expiry enforced by the gateway, and is the backstop for a
	// token whose destruction did not happen because the process stopped.
	groupIQTokenLifetime = 30 * time.Minute

	// groupIQCheckTimeout bounds one whole check, submit and polling
	// included, so one slow target cannot hold up the rest of a pass.
	groupIQCheckTimeout = 10 * time.Minute

	groupIQPollInterval = 3 * time.Second
	groupIQTokenNameMax = 50

	// GroupIQManualKeyMax bounds a key typed in for one check. A gateway key
	// is 48 characters; the headroom leaves room for another gateway's.
	GroupIQManualKeyMax = 128
)

var (
	ErrGroupIQNoRootUser       = errors.New("no root user is available to own the detection token")
	ErrGroupIQGroupUnusable    = errors.New("the root user cannot use this group")
	ErrGroupIQNoGatewayAddress = errors.New("the gateway address is not configured")
	ErrGroupIQNoCredential     = errors.New("no key was given for the check and none was to be issued")
	ErrGroupIQManualKeyInvalid = errors.New("the key is not a valid gateway key")
)

// NormalizeGroupIQManualKey checks a key typed in for one check and returns it
// without surrounding whitespace. It refuses anything that could not be a
// gateway key or could break a header, a URL or a log line.
func NormalizeGroupIQManualKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > GroupIQManualKeyMax {
		return "", ErrGroupIQManualKeyInvalid
	}
	// Letters, digits and - _ . only: the alphabet gateway keys use.
	for _, r := range key {
		isAllowed := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.'
		if !isAllowed {
			return "", ErrGroupIQManualKeyInvalid
		}
	}
	return key, nil
}

// GroupIQOutcome is what a finished check produced. Status is one of the
// model.GroupIQRunStatus values.
type GroupIQOutcome struct {
	Status   string
	Provider *GroupIQCheckResult
	Err      error
}

// groupIQTokenOwner returns the root user that detection tokens belong to.
// Checks are billed to this account, which is how they show up in usage logs.
func groupIQTokenOwner() (*model.User, error) {
	var user model.User
	if err := model.DB.Where("role = ?", common.RoleRootUser).Order("id asc").First(&user).Error; err != nil {
		return nil, ErrGroupIQNoRootUser
	}
	if user.Status != common.UserStatusEnabled {
		return nil, ErrGroupIQNoRootUser
	}
	return &user, nil
}

// GroupIQGroupUsableByRoot reports whether a token owned by the root user may
// select the group. The gateway rejects a token whose group is outside what
// its owner may use, so a target in such a group can never be checked.
func GroupIQGroupUsableByRoot(group string) bool {
	owner, err := groupIQTokenOwner()
	if err != nil {
		return false
	}
	return IsUserSelectableGroup(owner.Group, group)
}

// groupIQIssueToken creates the short-lived token for one check. It is limited
// to one group and one model, is unlimited in quota so a check is never cut
// short, and expires on its own.
func groupIQIssueToken(owner *model.User, target *model.GroupIQTarget) (*model.Token, error) {
	if !IsUserSelectableGroup(owner.Group, target.Group) {
		return nil, ErrGroupIQGroupUnusable
	}
	key, err := common.GenerateKey()
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	token := &model.Token{
		UserId:             owner.Id,
		Name:               groupIQTokenName(target),
		Key:                key,
		CreatedTime:        now,
		AccessedTime:       now,
		ExpiredTime:        now + int64(groupIQTokenLifetime.Seconds()),
		UnlimitedQuota:     true,
		ModelLimitsEnabled: true,
		ModelLimits:        target.ModelName,
		Group:              target.Group,
	}
	if err := token.Insert(); err != nil {
		return nil, err
	}
	return token, nil
}

// groupIQTokenName marks the token so an administrator can recognise check
// traffic in the usage logs.
func groupIQTokenName(target *model.GroupIQTarget) string {
	name := "group-iq:" + target.Group + ":" + target.ModelName
	return name[:min(len(name), groupIQTokenNameMax)]
}

// groupIQGatewayAddress is the address the provider calls back: the
// detection-specific address when an administrator set one, otherwise the
// system server address. The provider appends protocol paths itself, so this
// is the site root.
func groupIQGatewayAddress() (string, error) {
	address := operation_setting.GroupIQGatewayAddress()
	if address == "" {
		return "", ErrGroupIQNoGatewayAddress
	}
	return address, nil
}

// groupIQDestroyedKeyPrefix marks a detection token whose key was wiped.
const groupIQDestroyedKeyPrefix = "group-iq-destroyed-"

// groupIQWipeTokenKey overwrites the key in a token's row with a value no
// gateway would accept, and expires the token. Tokens are soft-deleted, so the
// row outlives the token: without this, anyone who can read the database would
// hold a key that still works until it expires, and restoring the row would
// bring it back.
func groupIQWipeTokenKey(token *model.Token) error {
	return model.DB.Unscoped().Model(&model.Token{}).Where("id = ?", token.Id).
		Updates(map[string]any{
			"key":          fmt.Sprintf("%s%d-%d", groupIQDestroyedKeyPrefix, token.Id, common.GetTimestamp()),
			"expired_time": common.GetTimestamp() - 1,
		}).Error
}

// groupIQDestroyToken makes an issued token unusable for good. The row is
// deleted the usual way first, which also clears the token cache, and the key
// left in the soft-deleted row is then wiped.
func groupIQDestroyToken(token *model.Token) error {
	if err := token.Delete(); err != nil {
		return err
	}
	return groupIQWipeTokenKey(token)
}

// GroupIQDestroyStrayTokens wipes detection tokens that no running check owns.
// A check destroys its token when it ends, but a gateway that stops mid-check
// never gets there, and the token then keeps its key in the database until it
// expires. While a check is queued or running its token is in use, possibly by
// another instance, so nothing is touched then. The scheduler calls this on
// every wake, so a leftover token is wiped as soon as the gateway is back
// instead of after its lifetime.
//
// It returns how many tokens were wiped.
func GroupIQDestroyStrayTokens() int64 {
	active, err := model.GetActiveSystemTask(model.SystemTaskTypeGroupIQ)
	if err != nil {
		common.SysError(common.LogText("group iq: failed to look for a running check: %v", err))
		return 0
	}
	if active != nil {
		return 0
	}
	var strays []*model.Token
	// Unscoped, so a row that was soft-deleted before keys were wiped is swept
	// as well: it still holds a key that works until it expires. Rows whose key
	// is already wiped are left alone, so a sweep on a quiet gateway writes
	// nothing.
	err = model.DB.Unscoped().Where("name LIKE ? AND key NOT LIKE ?", "group-iq:%", groupIQDestroyedKeyPrefix+"%").
		Limit(100).Find(&strays).Error
	if err != nil {
		common.SysError(common.LogText("group iq: failed to look for stray tokens: %v", err))
		return 0
	}
	var wiped int64
	for _, token := range strays {
		// A row that is still live is deleted as well, so it does not linger
		// in the owner's token list.
		if token.DeletedAt.Time.IsZero() {
			if err := token.Delete(); err != nil {
				continue
			}
		}
		if groupIQWipeTokenKey(token) == nil {
			wiped++
		}
	}
	if wiped > 0 {
		common.SysLog(common.LogText("group iq: wiped %d detection token key(s) left by an interrupted check", wiped))
	}
	return wiped
}

// groupIQManualKey is the key an administrator typed in for a check, from the
// moment it is queued until it starts. A task's payload is stored and shown in
// the task list, so a key must never travel in it: it waits here, in memory.
//
// It is one slot, not a map, because only one detection task can be queued or
// running at a time. The slot holds the key with an id that the task's payload
// also names, so a check takes only the key typed for it, and a key is dropped
// only by the request that parked it. A restart empties the slot, and the check
// then fails for having no key instead of running without one or finding it on
// disk.
type groupIQHeldKey struct {
	id  string
	key string
}

var groupIQManualKey atomic.Value // groupIQHeldKey

var groupIQHeldKeyEmpty = groupIQHeldKey{}

// GroupIQHoldManualKey parks a key for the check that is about to be queued
// and returns the id its task must name to take the key.
func GroupIQHoldManualKey(key string) string {
	id := common.GetUUID()
	groupIQManualKey.Store(groupIQHeldKey{id: id, key: key})
	return id
}

// GroupIQDropManualKey forgets a parked key, for when the check it was typed
// for was refused and will never start. Another check's key is left alone.
func GroupIQDropManualKey(id string) {
	held, _ := groupIQManualKey.Load().(groupIQHeldKey)
	if held.id != "" && held.id == id {
		groupIQManualKey.Store(groupIQHeldKeyEmpty)
	}
}

// TakeGroupIQManualKey hands a check the key typed for it and forgets it. The
// second result is false when no key is parked for this check, which is also
// the case after a restart.
func TakeGroupIQManualKey(id string) (string, bool) {
	// Take the slot, then put back anything that is not this check's: only
	// one check at a time reads the slot, so nothing can slip in between.
	held, _ := groupIQManualKey.Swap(groupIQHeldKeyEmpty).(groupIQHeldKey)
	if held.id == "" || held.id != id {
		groupIQManualKey.Store(held)
		return "", false
	}
	return held.key, true
}

// GroupIQCredential is the gateway credential one check runs with.
//
// With Issued set, the check creates its own short-lived token, locked to the
// target's group and model, and destroys it when it ends. With Key set, the
// check uses that key instead and creates nothing: the key is held in memory
// for the length of the check only. It is never written to the database, the
// task record or a log, and a check that uses it is recorded as having done so.
type GroupIQCredential struct {
	Issued bool
	Key    string
}

// RunGroupIQCheck runs one check of a target to completion, with whichever
// detection service the target names. An issued token is destroyed before
// returning whatever the outcome, so a failed or cancelled check leaves no
// usable credential behind.
func RunGroupIQCheck(ctx context.Context, target *model.GroupIQTarget, credential GroupIQCredential) GroupIQOutcome {
	gatewayAddress, err := groupIQGatewayAddress()
	if err != nil {
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
	}
	provider, err := groupIQProviderFor(target.GroupIQProviderName())
	if err != nil {
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
	}
	// A target stores the service's address; an older row may have none or
	// one that is no longer valid, in which case the service's own is used.
	endpoint := target.ProviderEndpoint
	if _, err := groupIQProviderURL(endpoint, ""); err != nil {
		endpoint = GroupIQProviderAddress(target.GroupIQProviderName())
	}
	request := GroupIQCheckRequest{
		ProviderEndpoint: endpoint,
		GatewayEndpoint:  gatewayAddress,
		Model:            target.ModelName,
		ProviderModelID:  target.ProviderModelID,
		Effort:           target.Effort,
		Runs:             GroupIQNormalizeRuns(target.Runs),
		Scope:            target.GroupIQScopeName(),
	}
	// Reject what can be rejected before a key exists.
	if err := provider.Validate(request); err != nil {
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
	}

	key := strings.TrimSpace(credential.Key)
	if credential.Issued {
		owner, err := groupIQTokenOwner()
		if err != nil {
			return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
		}
		token, err := groupIQIssueToken(owner, target)
		if err != nil {
			return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
		}
		defer func() {
			if deleteErr := groupIQDestroyToken(token); deleteErr != nil {
				// The key is not logged: the record is enough to find it by id.
				common.SysError(common.LogText("group iq: failed to delete detection token %d", token.Id))
			}
		}()
		key = token.Key
	} else if key == "" {
		return GroupIQOutcome{
			Status: model.GroupIQRunStatusFailed,
			Err:    ErrGroupIQNoCredential,
		}
	}
	request.APIKey = key

	checkCtx, cancel := context.WithTimeout(ctx, groupIQCheckTimeout)
	defer cancel()
	submission, err := provider.Submit(checkCtx, request)
	if err != nil {
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Err: err}
	}
	result, err := provider.Poll(checkCtx, request, submission.RecordID, submission.ResultKey)
	if result == nil {
		result = &GroupIQCheckResult{}
	}
	result.ProviderRecordID = submission.RecordID
	result.ProviderReportID = submission.ReportID
	result.ReportExpiresAt = submission.ExpiresAt
	if err != nil {
		if errors.Is(err, ErrGroupIQProviderTimeout) {
			err = fmt.Errorf("detection provider record %s did not finish: %w", submission.RecordID, err)
		}
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Provider: result, Err: err}
	}
	// The service says whether its own result is a measurement: when every
	// attempt failed, the gateway could not be reached or refused the key,
	// and that is a failed check rather than a score. Each service counts
	// its attempts its own way, so it makes that call.
	if result.AllFailed {
		return GroupIQOutcome{Status: model.GroupIQRunStatusFailed, Provider: result}
	}
	return GroupIQOutcome{Status: model.GroupIQRunStatusSucceeded, Provider: result}
}
