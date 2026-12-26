package gemini

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// A recovery belongs to one selected channel attempt. Reuse the final Gemini
// request (after plugins and overrides), never the client's unconverted JSON.
type textRecovery struct {
	info        *relaycommon.RelayInfo
	request     *http.Request
	stops       []string
	limit       int
	recoverStop bool
	report      *relaycommon.GeminiRecoveryInfo
}

func newTextRecovery(info *relaycommon.RelayInfo, resp *http.Response) *textRecovery {
	if info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeGemini || info.IsChannelTest ||
		resp.Request == nil || resp.Request.GetBody == nil {
		return nil
	}
	enabled, recoverStop := model_setting.GeminiRecoverySettings(info.UsingGroup)
	if !enabled {
		return nil
	}
	chat := info.RelayFormat == types.RelayFormatOpenAI && info.RelayMode == relayconstant.RelayModeChatCompletions
	native := info.RelayFormat == types.RelayFormatGemini && info.RelayMode == relayconstant.RelayModeGemini
	if !chat && !native {
		return nil
	}
	reader, err := resp.Request.GetBody()
	if err != nil {
		return nil
	}
	defer reader.Close()
	// Do not replay tool transactions, media generation, JSON schemas or
	// multi-candidate requests as a text conversation.
	var req struct {
		GenerationConfig       dto.GeminiChatGenerationConfig  `json:"generationConfig"`
		GenerationConfigSnake  *dto.GeminiChatGenerationConfig `json:"generation_config"`
		Tools                  []common.RawMessage             `json:"tools"`
		ContinuationToken      common.RawMessage               `json:"continuationToken"`
		ContinuationTokenSnake common.RawMessage               `json:"continuation_token"`
	}
	if err = common.DecodeJsonBody(reader, &req); err != nil {
		return nil
	}
	cfg := req.GenerationConfig
	if req.GenerationConfigSnake != nil {
		cfg = *req.GenerationConfigSnake
	}
	if len(req.Tools) > 0 || len(req.ContinuationToken) > 0 || len(req.ContinuationTokenSnake) > 0 || cfg.CandidateCount != nil && *cfg.CandidateCount != 1 ||
		cfg.ResponseMimeType != "" && cfg.ResponseMimeType != "text/plain" || cfg.ResponseSchema != nil || cfg.ResponseJsonSchema != nil ||
		len(cfg.ResponseModalities) > 0 && (len(cfg.ResponseModalities) != 1 || cfg.ResponseModalities[0] != "TEXT") {
		return nil
	}
	g := &textRecovery{info: info, request: resp.Request, stops: cfg.StopSequences, recoverStop: recoverStop, report: &relaycommon.GeminiRecoveryInfo{}}
	if cfg.MaxOutputTokens != nil {
		g.limit = int(*cfg.MaxOutputTokens)
	}
	info.GeminiRecovery = g.report
	return g
}

// One attempt can contain many SSE frames. Only user-visible text may
// enter the assistant turn in a follow-up request.
type generation struct {
	text        strings.Builder
	reason      string
	token       common.RawMessage
	skip        bool
	streamError bool
}

func (a *generation) plainText() bool {
	if a.skip {
		return false
	}
	switch a.reason {
	case "", "STOP", "CONTINUATION", "MAX_TOKENS":
		return true
	}
	return false
}

func (a *generation) observe(frame *dto.GeminiChatResponse) string {
	if frame.PromptFeedback != nil && frame.PromptFeedback.BlockReason != nil || len(frame.Candidates) > 1 {
		a.skip = true
	}
	if len(frame.Candidates) != 1 {
		return ""
	}
	candidate := frame.Candidates[0]
	if candidate.FinishReason != nil && *candidate.FinishReason != "" && *candidate.FinishReason != "FINISH_REASON_UNSPECIFIED" {
		a.reason = *candidate.FinishReason
	}
	var visible strings.Builder
	for _, p := range candidate.Content.Parts {
		if p.FunctionCall != nil || p.FunctionResponse != nil || p.InlineData != nil || p.FileData != nil || p.ExecutableCode != nil || p.CodeExecutionResult != nil {
			a.skip = true
		}
		if !p.Thought {
			visible.WriteString(p.Text)
		}
	}
	chunk := visible.String()
	// Never resume an old checkpoint after more visible text was delivered.
	if chunk != "" {
		a.token = nil
	}
	if len(candidate.ContinuationToken) > 2 && candidate.ContinuationToken[0] == '"' {
		a.token = candidate.ContinuationToken
	}
	a.text.WriteString(chunk)
	return chunk
}

func (g *textRecovery) markText(text string) {
	if g.report.FirstTextMS == 0 && !g.info.StartTime.IsZero() && strings.TrimSpace(text) != "" {
		g.report.FirstTextMS = max(time.Since(g.info.StartTime).Milliseconds(), 1)
	}
}

// Do not charge another generation for an explicit stop, rejection, exhausted
// client budget, or cancellation. A native continuation uses the original
// request verbatim plus the opaque token. Context recovery is the fallback.
func (g *textRecovery) action(a *generation, used int) string {
	if !a.plainText() || g.report.LocalStop || g.info.PerformanceBusinessRejection || g.info.RetryIndex != 0 {
		return ""
	}
	empty := strings.TrimSpace(a.text.String()) == ""
	switch a.reason {
	case "STOP":
		// Upstream can strip a client stop sequence before returning STOP.
		// Never guess that such a reply was interrupted.
		if len(g.stops) > 0 || (!empty && (!g.recoverStop || !looksInterrupted(a.text.String()))) {
			return ""
		}
	case "MAX_TOKENS":
		// Raising an explicit client maxOutputTokens would exceed its budget.
		if g.limit > 0 {
			return ""
		}
	}
	if g.limit > 0 && used >= g.limit {
		return ""
	}
	if len(a.token) > 0 && a.reason != "STOP" {
		return "native"
	}
	if empty {
		return "retry"
	}
	return "context"
}

// When the client has not specified a ceiling, ask for at most this many
// *additional* tokens for a text continuation, not a new full generation.
const continuationBudget = 1024

func (g *textRecovery) nextBody(a *generation, mode string, used int) ([]byte, error) {
	r, err := g.request.GetBody()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	// Preserve the spelling of passthrough options. Adding a second spelling
	// could leave the original (larger) budget active on the follow-up.
	config := "generationConfig"
	if gjson.GetBytes(raw, "generation_config").Exists() {
		config = "generation_config"
	}
	limitPath := config + ".maxOutputTokens"
	if gjson.GetBytes(raw, config+".max_output_tokens").Exists() {
		limitPath = config + ".max_output_tokens"
	}
	if mode == "native" {
		raw, err = sjson.SetRawBytes(raw, "continuationToken", a.token)
		if err != nil {
			return nil, err
		}
		if a.reason == "MAX_TOKENS" {
			return sjson.SetBytes(raw, limitPath, used+continuationBudget)
		}
		return raw, nil
	}
	// Do not replay media or a historical function call as a text request.
	for _, turn := range gjson.GetBytes(raw, "contents").Array() {
		for _, part := range turn.Get("parts").Array() {
			if !part.Get("text").Exists() {
				return nil, errors.New("not a text-only request")
			}
		}
	}
	if mode == "context" {
		for _, turn := range []dto.GeminiChatContent{
			{Role: "model", Parts: []dto.GeminiPart{{Text: a.text.String()}}},
			{Role: "user", Parts: []dto.GeminiPart{{Text: continuationPrompt(a.text.String())}}},
		} {
			raw, err = sjson.SetBytes(raw, "contents.-1", turn)
			if err != nil {
				return nil, err
			}
		}
	}
	if mode == "context" && g.limit == 0 {
		return sjson.SetBytes(raw, limitPath, continuationBudget)
	}
	if g.limit > 0 && used > 0 {
		return sjson.SetBytes(raw, limitPath, g.limit-used)
	}
	return raw, nil
}

// One extra attempt at most. A failing continuation must not enter the
// controller's channel retry loop and resend already delivered text.
func (g *textRecovery) follow(c *gin.Context, a *generation, first *dto.Usage) (*http.Response, context.CancelFunc) {
	ctx := c.Request.Context()
	mode := g.action(a, first.CompletionTokens)
	if mode == "" || ctx.Err() != nil {
		return nil, nil
	}
	log := g.report
	log.Action, log.Trigger, log.Result = mode, a.reason, "failed"
	if mode == "context" && a.reason == "STOP" {
		log.Trigger = "incomplete_stop"
	}
	if log.Trigger == "" {
		log.Trigger = "missing_terminal"
	}
	if a.streamError {
		log.Trigger = "stream_error"
	}
	if mode == "retry" && !a.streamError {
		log.Trigger = "empty"
	}
	body, err := g.nextBody(a, mode, first.CompletionTokens)
	if err != nil || ctx.Err() != nil {
		return nil, nil
	}
	if b := g.info.Billing; b != nil {
		// Do not require twice the wallet balance for a per-request price.
		price := g.info.PriceData
		target := max(b.GetPreConsumedQuota(), price.QuotaToPreConsume)
		snap := g.info.TieredBillingSnapshot
		if !price.UsePrice && (snap == nil || snap.EstimatedBillingUnit != billingexpr.BillingUnitRequest) {
			target += price.QuotaToPreConsume
		}
		if err = b.ReserveBeforeSubmit(target); err != nil {
			log.Result = "quota_denied"
			return nil, nil
		}
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(max(1, constant.StreamingTimeout))*time.Second)
	req := g.request.Clone(ctx)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = nil
	req.Header.Del("Content-Length")
	result, err := channel.DoRequest(c, req, g.info)
	if err != nil {
		cancel()
		return nil, nil
	}
	if result.StatusCode != http.StatusOK || g.info.IsStream != strings.HasPrefix(result.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		result.Body.Close()
		return nil, nil
	}
	return result, cancel
}

// MergeGeminiUsageMetadataNonZero is for snapshots within a response. Here
// each call has its own input, output and cache charges. Combine both before
// the existing request settlement, including the canonical billing sidecar.
func (g *textRecovery) sumUsage(first, second *dto.Usage) *dto.Usage {
	g.report.ExtraInput, g.report.ExtraOutput = second.PromptTokens, second.CompletionTokens
	g.report.Calls = [2]*dto.Usage{first, second}
	return combineGeminiUsage(first, second)
}

func combineGeminiUsage(first, second *dto.Usage) *dto.Usage {
	combined := dto.GeminiUsageMetadata{}
	estimated := false
	for _, u := range []*dto.Usage{first, second} {
		bill := u.BillingUsage
		if bill == nil || bill.GeminiUsageMetadata == nil {
			bill = dto.NewEstimatedGeminiChatBillingUsage(u)
		}
		if bill == nil {
			continue
		}
		meta := bill.GeminiUsageMetadata
		estimated = estimated || bill.Estimated
		combined.PromptTokenCount += meta.PromptTokenCount
		combined.CandidatesTokenCount += meta.CandidatesTokenCount
		combined.ThoughtsTokenCount += meta.ThoughtsTokenCount
		combined.ToolUsePromptTokenCount += meta.ToolUsePromptTokenCount
		combined.CachedContentTokenCount += meta.CachedContentTokenCount
		combined.TotalTokenCount += max(meta.TotalTokenCount, meta.PromptTokenCount+meta.ToolUsePromptTokenCount+meta.CandidatesTokenCount+meta.ThoughtsTokenCount)
		combined.PromptTokensDetails = append(combined.PromptTokensDetails, meta.PromptTokensDetails...)
		combined.CandidatesTokensDetails = append(combined.CandidatesTokensDetails, meta.CandidatesTokensDetails...)
		combined.ToolUsePromptTokensDetails = append(combined.ToolUsePromptTokensDetails, meta.ToolUsePromptTokensDetails...)
	}
	total := buildUsageFromGeminiMetadata(&combined, 0)
	if total.BillingUsage != nil {
		total.BillingUsage.Estimated = estimated
	}
	return &total
}

// A stop may straddle two frames or even the seam between two requests.
// Hold only a suffix that can still become a complete stop string.
func stopAt(s string, stops []string, final bool) (output, pending string, hit bool) {
	end, hold := len(s), 0
	for _, stop := range stops {
		if stop == "" {
			continue
		}
		if i := strings.Index(s, stop); i >= 0 {
			end = min(end, i)
			continue
		}
		if !final {
			for i := min(len(s), len(stop)-1); i > hold; i-- {
				if strings.HasSuffix(s, stop[:i]) {
					hold = i
					break
				}
			}
		}
	}
	if end < len(s) {
		return s[:end], "", true
	}
	return s[:end-hold], s[end-hold:], false
}

// Only modify the plain text parts. Native requests keep the surrounding
// provider-specific envelope (including thought parts and modelVersion).
func replaceVisible(raw string, text string) string {
	var parts []common.RawMessage
	written := false
	for _, part := range gjson.Get(raw, "candidates.0.content.parts").Array() {
		if part.Get("thought").Bool() || !part.Get("text").Exists() {
			parts = append(parts, common.RawMessage(part.Raw))
			continue
		}
		if !written {
			updated, _ := sjson.Set(part.Raw, "text", text)
			parts = append(parts, common.RawMessage(updated))
			written = true
		}
	}
	if !written && text != "" {
		b, _ := common.Marshal(dto.GeminiPart{Text: text})
		parts = append(parts, b)
	}
	raw, _ = sjson.Set(raw, "candidates.0.content.parts", parts)
	return raw
}

func stoppedResponse(raw string) string {
	raw, _ = sjson.Set(raw, "candidates.0.finishReason", "STOP")
	raw, _ = sjson.Delete(raw, "candidates.0.continuationToken")
	return raw
}

func (g *textRecovery) adjustJSON(c *gin.Context, body []byte, original *dto.GeminiChatResponse, usage *dto.Usage) ([]byte, *dto.Usage) {
	if gjson.GetBytes(body, "error").Exists() {
		return body, nil
	}
	first := &generation{}
	text := first.observe(original)
	g.report.FinishReason = first.reason
	if !first.plainText() {
		return body, nil
	}
	cut, _, hit := stopAt(text, g.stops, true)
	g.markText(cut)
	if hit {
		g.report.LocalStop = true
		return []byte(stoppedResponse(replaceVisible(string(body), cut))), usage
	}
	next, cancel := g.follow(c, first, usage)
	if next == nil {
		return body, nil
	}
	defer cancel()
	defer next.Body.Close()
	data, err := io.ReadAll(next.Body)
	var second dto.GeminiChatResponse
	if err != nil || common.Unmarshal(data, &second) != nil || gjson.GetBytes(data, "error").Exists() {
		return body, nil
	}
	extra := buildUsageFromGeminiResponse(c, g.info, &second)
	total := g.sumUsage(usage, &extra)
	tail := &generation{}
	newText := tail.observe(&second)
	if !tail.plainText() {
		g.report.FinishReason = tail.reason
		// Never turn a provider rejection into a successful continuation.
		g.report.Result = "rejected"
		return data, total
	}
	if g.report.Action == "context" {
		newText, _ = trimRepeatedPrefix(text, newText, true)
	}
	if strings.TrimSpace(newText) == "" {
		// A model may advance its checkpoint while still thinking. Keep the
		// original visible text but return the latest resumable response.
		if len(tail.token) == 0 || (tail.reason != "CONTINUATION" && tail.reason != "MAX_TOKENS") {
			return body, total
		}
		newText = ""
	}
	if g.report.Action == "retry" {
		text = ""
	}
	joined, _, hit := stopAt(text+newText, g.stops, true)
	g.markText(joined)
	raw := string(data)
	if joined != tail.text.String() {
		raw = replaceVisible(raw, joined)
	}
	if hit {
		raw = stoppedResponse(raw)
		g.report.LocalStop = true
	}
	g.report.FinishReason = tail.reason
	g.report.Result = "partial"
	if hit || tail.reason == "STOP" {
		g.report.Result = "recovered"
	}
	return []byte(raw), total
}

func emptyRetryQuotaError() gin.H {
	return gin.H{"error": gin.H{
		"code":    types.ErrorCodeInsufficientUserQuota,
		"type":    "insufficient_quota",
		"message": "Insufficient quota to retry an empty Gemini response",
	}}
}
