package textrecovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Follow reserves additional token charges and reuses the selected channel's
// final URL, headers and transport. Never re-enter channel selection on failure.
func Follow(c *gin.Context, info *relaycommon.RelayInfo, request *http.Request, body []byte, report *relaycommon.TextRecoveryInfo, walletErr **service.WalletBalanceError) (*http.Response, context.CancelFunc) {
	ctx := c.Request.Context()
	if ctx.Err() != nil {
		return nil, nil
	}
	if b := info.Billing; b != nil {
		// Do not require twice the wallet balance for a per-request price.
		price := info.PriceData
		target := max(b.GetPreConsumedQuota(), price.QuotaToPreConsume)
		snap := info.TieredBillingSnapshot
		if !price.UsePrice && (snap == nil || snap.EstimatedBillingUnit != billingexpr.BillingUnitRequest) {
			target += price.QuotaToPreConsume
		}
		if err := b.ReserveBeforeSubmit(target); err != nil {
			report.Result = "quota_denied"
			// Only forward a user-facing wallet error. Other reservation
			// failures can contain internal details.
			errors.As(err, walletErr)
			return nil, nil
		}
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(max(1, constant.StreamingTimeout))*time.Second)
	req := request.Clone(ctx)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = nil
	req.Header.Del("Content-Length")
	req.Header.Del("Idempotency-Key")
	req.Header.Del("X-Idempotency-Key")
	result, err := channel.DoRequest(c, req, info)
	if err != nil {
		cancel()
		return nil, nil
	}
	if result.StatusCode != http.StatusOK || info.IsStream != strings.HasPrefix(result.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		result.Body.Close()
		return nil, nil
	}
	return result, cancel
}
