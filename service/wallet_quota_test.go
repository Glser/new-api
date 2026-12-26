package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalletQuotaMessages(t *testing.T) {
	originalURL, originalLang := system_setting.ServerAddress, common.DefaultLanguage
	t.Cleanup(func() { system_setting.ServerAddress, common.DefaultLanguage = originalURL, originalLang })
	system_setting.ServerAddress, common.DefaultLanguage = "https://account.example.org/site/", ""
	const link = "https://account.example.org/site/wallet"
	const required = 5000

	for _, tc := range []struct {
		name, saved, header, want string
		remaining                 int
	}{
		{"empty wallet", "", "", "余额不足", 0},
		{"negative wallet", "", "", "余额不足", -1000},
		{"insufficient reservation", "", "", "余额不足", 1000},
		{"saved preference", "en", "zh-CN", "Insufficient balance", 1000},
		{"request preference", "", "en-US", "Insufficient balance", 0},
		{"legacy Chinese preference", "zhTW", "en", "余额不足", 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			seedUser(t, 1, tc.remaining)
			seedToken(t, 1, 1, "quota-message", required)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "https://untrusted.example/v1/chat/completions", nil)
			ctx.Request.Header.Set("Accept-Language", tc.header)
			info := &relaycommon.RelayInfo{UserId: 1, TokenId: 1, TokenKey: "quota-message",
				UserSetting: dto.UserSetting{Language: tc.saved, BillingPreference: "wallet_only"}}
			common.SetContextKey(ctx, constant.ContextKeyUserSetting, info.UserSetting)
			apiErr := PreConsumeBilling(ctx, required, info)
			require.NotNil(t, apiErr)
			require.ErrorIs(t, apiErr, ErrInsufficientWalletQuota)
			assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
			assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
			assert.True(t, types.IsSkipRetryError(apiErr))
			assert.False(t, types.IsRecordErrorLog(apiErr))
			apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), "test-id"))
			for _, message := range []string{apiErr.ToOpenAIError().Message, apiErr.ToClaudeError().Message} {
				assert.Contains(t, message, tc.want)
				assert.Contains(t, message, logger.FormatQuota(tc.remaining))
				assert.Contains(t, message, link)
				assert.Contains(t, message, "test-id")
				assert.NotContains(t, message, "untrusted.example")
				if tc.remaining > 0 {
					assert.Contains(t, message, logger.FormatQuota(required))
				}
			}
			assert.Equal(t, tc.remaining, getUserQuota(t, 1))
			assert.Equal(t, required, getTokenRemainQuota(t, 1))
		})
	}
}

func TestWalletReservationMessage(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 2000)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ctx.Request.Header.Set("Accept-Language", "zh-CN")
	info := &relaycommon.RelayInfo{UserId: 1, IsPlayground: true, ForcePreConsume: true,
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	require.Nil(t, PreConsumeBilling(ctx, 1500, info))
	err := info.Billing.ReserveBeforeSubmit(2500)
	var walletErr *WalletBalanceError
	require.ErrorAs(t, err, &walletErr)
	assert.Contains(t, walletErr.Error(), "余额不足")
	assert.Contains(t, walletErr.Error(), PaymentReturnURL("/wallet"))
	assert.Contains(t, walletErr.Error(), logger.FormatQuota(500))
	assert.Contains(t, walletErr.Error(), logger.FormatQuota(1000))
	assert.Equal(t, 500, getUserQuota(t, 1))
	assert.Equal(t, 1500, info.Billing.GetPreConsumedQuota())
}

func TestTokenShortfallDoesNotSuggestWalletTopUp(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 2000)
	seedToken(t, 1, 1, "limited-token", 100)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{UserId: 1, TokenId: 1, TokenKey: "limited-token", ForcePreConsume: true,
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	apiErr := PreConsumeBilling(ctx, 1500, info)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())
	assert.NotErrorIs(t, apiErr, ErrInsufficientWalletQuota)
	assert.NotContains(t, apiErr.Error(), "/wallet")
	assert.Equal(t, 2000, getUserQuota(t, 1))
}
