package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// All three fields are a single option so a callback sees one complete rule.
const DefaultReferralRebate = `{"first":0,"repeat":0,"days":180}`

type ReferralRebate struct {
	First  float64 `json:"first"`
	Repeat float64 `json:"repeat"`
	Days   int     `json:"days"` // zero means lifetime
}

func ParseReferralRebate(raw string) (ReferralRebate, error) {
	var config ReferralRebate
	var fields map[string]any
	invalid := common.NewMessage("Enter rebate rates from 0 to 100 with up to two decimal places and a whole number of days from 0 to 36500.")
	if common.UnmarshalJsonStr(raw, &fields) != nil || len(fields) != 3 || fields["first"] == nil || fields["repeat"] == nil || fields["days"] == nil {
		return ReferralRebate{}, invalid
	}
	if common.UnmarshalJsonStr(raw, &config) != nil || config.Days < 0 || config.Days > 36500 {
		return ReferralRebate{}, invalid
	}
	for _, rate := range []float64{config.First, config.Repeat} {
		if rate < 0 || rate > 100 || math.IsNaN(rate) || decimal.NewFromFloat(rate).Exponent() < -2 {
			return ReferralRebate{}, invalid
		}
	}
	return config, nil
}

func CurrentReferralRebate() ReferralRebate {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return ReferralRebate{}
	}
	config, _ := ParseReferralRebate(common.OptionMap["ReferralRebate"])
	return config
}

// EventKey is unique for a sign-up, paid order or reversal. Transfers have no
// external order and are serialized by the same wallet row lock.
type ReferralEntry struct {
	ID         int64   `json:"id" gorm:"primaryKey"`
	UserID     int     `json:"-" gorm:"index"`
	InviteeID  int     `json:"invitee_id,omitempty"`
	EventKey   *string `json:"-" gorm:"size:80;uniqueIndex"`
	Kind       string  `json:"kind" gorm:"size:24"`
	BaseQuota  int     `json:"base_quota,omitempty" gorm:"type:bigint"`
	Rate       float64 `json:"rate,omitempty"`
	Quota      int     `json:"quota" gorm:"type:bigint"`
	OperatorID int     `json:"-"`
	CreatedAt  int64   `json:"created_at"`
}

func ListReferralEntries(userID int, page *common.PageInfo) error {
	var rows []ReferralEntry
	var total int64
	q := DB.Model(&ReferralEntry{}).Where("user_id = ?", userID)
	if err := q.Count(&total).Error; err != nil {
		return err
	}
	if err := q.Order("id DESC").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Find(&rows).Error; err != nil {
		return err
	}
	page.SetItems(rows)
	page.SetTotal(int(total))
	return nil
}

// PaymentReceipt is obtained from a verified provider callback. Never compute
// cashback from the quota credited to the customer (it can include gifts).
type PaymentReceipt struct {
	Amount   string
	Currency string
}

func (order *TopUp) paidQuota(receipts []PaymentReceipt) int {
	var receipt PaymentReceipt
	if len(receipts) > 0 {
		receipt = receipts[0]
	} else {
		// Manual reconciliation only has the amount captured when the order was made.
		receipt = PaymentReceipt{fmt.Sprintf("%.2f", order.Money), order.Currency}
		if receipt.Currency == "" {
			switch order.PaymentProvider {
			case PaymentProviderEpay:
				receipt.Currency = "CNY"
			case PaymentProviderStripe, PaymentProviderWaffoPancake:
				receipt.Currency = "USD"
			}
		}
	}
	amount, err := decimal.NewFromString(receipt.Amount)
	if err != nil || !amount.IsPositive() {
		return 0
	}
	switch strings.ToUpper(receipt.Currency) {
	case "CNY":
		rate := operation_setting.USDExchangeRate
		if rate <= 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
			return 0
		}
		amount = amount.Div(decimal.NewFromFloat(rate))
	case "USD":
	default:
		return 0 // no trusted exchange rate for this currency
	}
	quota, err := common.WalletQuotaFromDecimalStrict(amount.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Floor())
	if err != nil {
		return 0
	}
	return quota
}

// Called after the payer's wallet UPDATE, in the same transaction. The row
// lock serializes first-payment decisions even for different concurrent orders.
func settleReferral(tx *gorm.DB, order *TopUp, receipts []PaymentReceipt) error {
	switch order.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake:
	default:
		return nil
	}
	if order.Amount <= 0 {
		return nil
	}
	base := order.paidQuota(receipts)
	if err := tx.Model(order).Update("paid_quota", base).Error; err != nil {
		return err
	}
	cfg := CurrentReferralRebate()
	if base <= 0 || (cfg.First == 0 && cfg.Repeat == 0) {
		return nil
	}
	var payer User
	if err := tx.Select("inviter_id", "created_at").First(&payer, order.UserId).Error; err != nil {
		return err
	}
	if payer.InviterId <= 0 || payer.InviterId == order.UserId {
		return nil
	}
	if cfg.Days > 0 && (payer.CreatedAt <= 0 || order.CompleteTime >= payer.CreatedAt+int64(cfg.Days)*86400) {
		return nil
	}
	var previous int64
	// Legacy orders have no paid_quota. Subscription mirrors have amount=0.
	if err := tx.Model(&TopUp{}).Where("user_id = ? AND id <> ? AND status = ? AND amount > 0 AND payment_provider <> ?", order.UserId, order.Id, common.TopUpStatusSuccess, PaymentProviderBalance).
		Where("paid_quota > 0 OR (paid_quota IS NULL AND money > 0)").Count(&previous).Error; err != nil {
		return err
	}
	rate, kind := cfg.First, "first"
	if previous > 0 {
		rate, kind = cfg.Repeat, "repeat"
	}
	reward := int(decimal.NewFromInt(int64(base)).Mul(decimal.NewFromFloat(rate)).Shift(-2).IntPart())
	if reward <= 0 {
		return nil
	}
	key := fmt.Sprintf("topup:%d", order.Id)
	entry := ReferralEntry{UserID: payer.InviterId, InviteeID: order.UserId, EventKey: &key, Kind: kind, BaseQuota: base, Rate: rate, Quota: reward}
	result := tx.Model(&User{}).Where("id = ? AND status = ?", payer.InviterId, common.UserStatusEnabled).Updates(map[string]any{
		"aff_quota": gorm.Expr("aff_quota + ?", reward), "aff_history": gorm.Expr("aff_history + ?", reward),
	})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	if err := tx.Create(&entry).Error; err != nil {
		return err
	}
	return tx.Model(order).Update("rebate_quota", reward).Error
}

// ReverseReferralRebate is for a confirmed full refund, not a payment gateway
// refund. Already transferred rewards are recovered from future affiliate credits.
func ReverseReferralRebate(tradeNo string, operator int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var order TopUp
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
			return err
		}
		if order.RebateReversed {
			return nil
		}
		if order.Status != common.TopUpStatusSuccess || order.RebateQuota <= 0 {
			return ErrTopUpStatusInvalid
		}
		var entry ReferralEntry
		if err := tx.Where("event_key = ?", fmt.Sprintf("topup:%d", order.Id)).First(&entry).Error; err != nil {
			return err
		}
		if entry.Quota != order.RebateQuota {
			return errors.New("rebate amount mismatch")
		}
		r := tx.Model(&User{}).Where("id = ?", entry.UserID).Updates(map[string]any{"aff_quota": gorm.Expr("aff_quota - ?", entry.Quota), "aff_history": gorm.Expr("aff_history - ?", entry.Quota)})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		key := fmt.Sprintf("reversal:%d", order.Id)
		if err := tx.Create(&ReferralEntry{UserID: entry.UserID, InviteeID: entry.InviteeID, Kind: "reversal", Quota: -entry.Quota, OperatorID: operator, EventKey: &key}).Error; err != nil {
			return err
		}
		return tx.Model(&order).Update("rebate_reversed", true).Error
	})
}
