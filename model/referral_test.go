package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func referralFixture(t *testing.T) *User {
	t.Helper()
	truncateTables(t)
	old := common.OptionMap
	oldRate, oldUnit := operation_setting.USDExchangeRate, common.QuotaPerUnit
	payment := operation_setting.GetPaymentSetting()
	confirmed, version := payment.ComplianceConfirmed, payment.ComplianceTermsVersion
	oldBonus, oldInvitee := common.QuotaForInviter, common.QuotaForInvitee
	t.Cleanup(func() {
		common.OptionMap = old
		operation_setting.USDExchangeRate, common.QuotaPerUnit = oldRate, oldUnit
		payment.ComplianceConfirmed, payment.ComplianceTermsVersion = confirmed, version
		common.QuotaForInviter, common.QuotaForInvitee = oldBonus, oldInvitee
	})
	payment.ComplianceConfirmed, payment.ComplianceTermsVersion = true, operation_setting.CurrentComplianceTermsVersion
	operation_setting.USDExchangeRate, common.QuotaPerUnit = 2, 500000
	common.QuotaForInviter, common.QuotaForInvitee = 0, 0
	common.OptionMap = map[string]string{"ReferralRebate": `{"first":10,"repeat":2.25,"days":180}`}
	inviter := &User{Id: 101, Username: "inviter", AffCode: "abcd", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(inviter).Error)
	invitee := &User{Id: 102, Username: "referred", AffCode: "efgh", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return invitee.createWithReferral(tx, 101) }))
	return inviter
}

func TestReferralPaidOrdersAndReversal(t *testing.T) {
	inviter := referralFixture(t)
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 1, inviter.AffCount)
	require.NoError(t, DB.Create(&TopUp{TradeNo: "subscription", Amount: 0, UserId: 102, Money: 60, Status: common.TopUpStatusSuccess}).Error)
	createEpayTestOrder(t, 102, "first", PaymentProviderEpay, common.TopUpStatusPending)
	paid := PaymentReceipt{Amount: "40.00", Currency: "CNY"}
	_, err := RechargeEpay("first", "alipay", "", paid)
	require.NoError(t, err)
	done, err := RechargeEpay("first", "alipay", "", paid)
	require.NoError(t, err)
	require.True(t, done)
	require.NoError(t, ManualCompleteTopUp("first", ""))
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 1000000, inviter.AffQuota)
	require.NoError(t, inviter.TransferAffQuotaToQuota(1000000))
	require.NoError(t, ReverseReferralRebate("first", 1))
	require.NoError(t, ReverseReferralRebate("first", 1))
	createEpayTestOrder(t, 102, "repeat", PaymentProviderEpay, common.TopUpStatusPending)
	require.NoError(t, ManualCompleteTopUp("repeat", ""))
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 56250, inviter.AffHistoryQuota)
	require.Equal(t, -943750, inviter.AffQuota)
	require.Equal(t, 1000000, inviter.Quota)
	page := &common.PageInfo{Page: 1, PageSize: 10}
	require.NoError(t, ListReferralEntries(101, page))
	require.Equal(t, 4, page.Total)
	rows := page.Items.([]ReferralEntry)
	require.Equal(t, "repeat", rows[0].Kind)
	require.Equal(t, "reversal", rows[1].Kind)
	require.Equal(t, "transfer", rows[2].Kind)
	require.Equal(t, "first", rows[3].Kind)
	require.NoError(t, ListReferralEntries(102, page))
	require.Zero(t, page.Total)
}
func TestReferralEligibilityAndPriorPayments(t *testing.T) {
	inviter := referralFixture(t)
	operation_setting.GetPaymentSetting().ComplianceConfirmed = false
	createEpayTestOrder(t, 102, "disabled", PaymentProviderEpay, common.TopUpStatusPending)
	require.NoError(t, ManualCompleteTopUp("disabled", ""))
	operation_setting.GetPaymentSetting().ComplianceConfirmed = true
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 102).Update("created_at", common.GetTimestamp()-181*86400).Error)
	createEpayTestOrder(t, 102, "expired", PaymentProviderEpay, common.TopUpStatusPending)
	require.NoError(t, ManualCompleteTopUp("expired", ""))
	require.NoError(t, DB.First(inviter).Error)
	require.Zero(t, inviter.AffQuota)
	common.OptionMap["ReferralRebate"] = `{"first":99,"repeat":5,"days":0}`
	createEpayTestOrder(t, 102, "promo", PaymentProviderStripe, common.TopUpStatusPending)
	require.NoError(t, Recharge("promo", "customer", "", PaymentReceipt{"1.25", "usd"}))
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 31250, inviter.AffQuota)
}
func TestReferralInvalidConfig(t *testing.T) {
	for _, raw := range []string{`{}`, `{"first":-1,"repeat":1,"days":0}`, `{"first":100.01,"repeat":1,"days":1}`, `{"first":0,"repeat":1.234,"days":1}`, `{"first":10,"repeat":0,"days":-1}`, `{"first":10,"repeat":0,"days":null}`} {
		_, err := ParseReferralRebate(raw)
		require.Error(t, err)
	}
}
func TestReferralSettlementRollback(t *testing.T) {
	inviter := referralFixture(t)
	order := createEpayTestOrder(t, 102, "conflict", PaymentProviderEpay, common.TopUpStatusPending)
	key := fmt.Sprintf("topup:%d", order.Id)
	require.NoError(t, DB.Create(&ReferralEntry{EventKey: &key}).Error)
	_, err := RechargeEpay(order.TradeNo, "alipay", "")
	require.Error(t, err)
	require.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(order.TradeNo).Status)
	require.Zero(t, getUserQuotaForPaymentGuardTest(t, 102))
	require.NoError(t, DB.First(inviter).Error)
	require.Zero(t, inviter.AffQuota)
}

func TestReferralFixedBonusAndHistoricalCount(t *testing.T) {
	inviter := referralFixture(t)
	common.QuotaForInviter, common.QuotaForInvitee = 300, 500
	invitee := &User{Id: 103, Username: "new-user", AffCode: "xyz1", Quota: 50}
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return invitee.createWithReferral(tx, 101) }))
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 2, inviter.AffCount)
	require.Equal(t, 300, inviter.AffQuota)
	require.Equal(t, 550, getUserQuotaForPaymentGuardTest(t, 103))
	require.NoError(t, DB.Model(inviter).Update("aff_count", 0).Error)
	profile, err := GetSelfUserById(101)
	require.NoError(t, err)
	require.Equal(t, 2, profile.AffCount)
	var entry ReferralEntry
	require.NoError(t, DB.Where("user_id = ?", 101).First(&entry).Error)
	require.Equal(t, "signup", entry.Kind)
	require.Equal(t, 300, entry.Quota)
}

func TestReferralProviderReceipts(t *testing.T) {
	inviter := referralFixture(t)
	createEpayTestOrder(t, 102, "free", PaymentProviderStripe, common.TopUpStatusPending)
	require.NoError(t, Recharge("free", "customer", "", PaymentReceipt{"0", "usd"}))
	createEpayTestOrder(t, 102, "creem", PaymentProviderCreem, common.TopUpStatusPending)
	require.NoError(t, RechargeCreem("creem", "", "", "", PaymentReceipt{"5.00", "usd"}))
	createEpayTestOrder(t, 102, "waffo", PaymentProviderWaffo, common.TopUpStatusPending)
	require.NoError(t, RechargeWaffo("waffo", "", PaymentReceipt{"4.00", "CNY"}))
	createEpayTestOrder(t, 102, "pancake", PaymentProviderWaffoPancake, common.TopUpStatusPending)
	require.NoError(t, RechargeWaffoPancake("pancake", PaymentReceipt{"1.00", "USD"}))
	require.NoError(t, DB.First(inviter).Error)
	require.Equal(t, 250000+22500+11250, inviter.AffQuota)
}
