package claude

import (
	"io"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/internal/textrecovery"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Display usage and the authoritative billing snapshot can differ on a
// relay hop. Add each independently, including the two cache write TTLs.
func sumClaudeTokens(calls ...*dto.Usage) *dto.ClaudeUsage {
	sum := &dto.ClaudeUsage{}
	for _, u := range calls {
		sum.InputTokens += u.PromptTokens
		sum.OutputTokens += u.CompletionTokens
		sum.CacheReadInputTokens += u.PromptTokensDetails.CachedTokens
		short, long := relayconvert.NormalizeCacheCreationSplit(u.PromptTokensDetails.CachedCreationTokens, u.ClaudeCacheCreation5mTokens, u.ClaudeCacheCreation1hTokens)
		if short+long > 0 {
			if sum.CacheCreation == nil {
				sum.CacheCreation = &dto.ClaudeCacheCreationUsage{}
			}
			sum.CacheCreation.Ephemeral5mInputTokens += short
			sum.CacheCreation.Ephemeral1hInputTokens += long
			sum.CacheCreationInputTokens += short + long
		}
	}
	return sum
}

func (g *claudeRecovery) combine(first, second *dto.Usage) *dto.Usage {
	g.report.Calls = [2]*dto.Usage{first, second}
	g.report.ExtraInput, g.report.ExtraOutput = second.PromptTokens, second.CompletionTokens
	canonical := func(u *dto.Usage) *dto.Usage {
		if bill, ok := u.BillingUsage.CanonicalUsage(); ok && bill.UsageSemantic == dto.BillingUsageSemanticAnthropic {
			return bill
		}
		return u
	}
	sum := sumClaudeTokens(first, second)
	sum.BillingUsage = dto.NewClaudeMessagesBillingUsage(sumClaudeTokens(canonical(first), canonical(second)))
	if sum.BillingUsage != nil {
		sum.BillingUsage.Estimated = first.BillingUsage != nil && first.BillingUsage.Estimated || second.BillingUsage != nil && second.BillingUsage.Estimated
	}
	return claudeMessageUsage(sum)
}

// Keep opaque response fields and avoid leaking the previous leg's billing
// snapshot when reporting usage for both legs.
func patchCombinedUsage(data string, u *dto.Usage) string {
	raw := sumClaudeTokens(u)
	for key, v := range map[string]int{
		"input_tokens": raw.InputTokens, "output_tokens": raw.OutputTokens,
		"cache_read_input_tokens": raw.CacheReadInputTokens, "cache_creation_input_tokens": raw.CacheCreationInputTokens,
	} {
		data, _ = sjson.Set(data, "usage."+key, v)
	}
	if raw.CacheCreation != nil {
		data, _ = sjson.Set(data, "usage.cache_creation", raw.CacheCreation)
	}
	if gjson.Get(data, "usage.billing_usage").Exists() {
		data, _ = sjson.Set(data, "usage.billing_usage", u.BillingUsage)
	}
	return data
}

func hasServerTools(usage *dto.ClaudeUsage) bool {
	return usage != nil && usage.ServerToolUse != nil && *usage.ServerToolUse != (dto.ClaudeServerToolUse{})
}

func hasCitations(block *dto.ClaudeMediaMessage) bool {
	return len(block.Citations) > 0 && string(block.Citations) != "[]" && string(block.Citations) != "null"
}

func visibleMessage(msg *dto.ClaudeResponse) (string, bool) {
	if msg.Type != "message" || msg.Error != nil || hasServerTools(msg.Usage) {
		return "", false
	}
	var text strings.Builder
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			if block.Text == nil || hasCitations(&block) {
				return "", false
			}
			text.WriteString(*block.Text)
		case "thinking", "redacted_thinking":
		default:
			return "", false
		}
	}
	return text.String(), true
}

func (g *claudeRecovery) promptEstimate(previous string) int {
	estimate := g.info.GetEstimatePromptTokens()
	if strings.TrimSpace(previous) != "" {
		estimate += tokenkit.Estimate(g.info.UpstreamModelName, previous+claudeContinuationPrompt(previous))
	}
	return estimate
}

func (g *claudeRecovery) estimateMissing(c *gin.Context, msg *dto.ClaudeResponse, u *dto.Usage, previous string) {
	missingInput := buildOpenAIStyleUsageFromClaudeUsage(u).PromptTokens == 0
	if !missingInput && u.CompletionTokens > 0 {
		return
	}
	state := &ClaudeResponseInfo{Usage: u, Done: true}
	for _, block := range msg.Content {
		if block.Type == "text" {
			state.ResponseText.WriteString(block.GetText())
		}
		if block.Type == "thinking" && block.Thinking != nil {
			state.ResponseText.WriteString(*block.Thinking)
		}
	}
	if state.ResponseText.Len() > 0 {
		// A local snapshot built before the estimate would discard it.
		if msg.Usage == nil || msg.Usage.BillingUsage == nil {
			u.BillingUsage = nil
		}
		completeClaudeUsage(c, g.info, state, g.promptEstimate(previous))
		if u.BillingUsage != nil {
			u.BillingUsage.Estimated = true
		}
	}
}

// Preserve the first message ID, signed thinking blocks and vendor fields.
func patchVisibleMessage(data, text string) string {
	var blocks []common.RawMessage
	written := false
	for _, block := range gjson.Get(data, "content").Array() {
		if block.Get("type").String() != "text" {
			blocks = append(blocks, common.RawMessage(block.Raw))
		} else if !written {
			updated, _ := sjson.Set(block.Raw, "text", text)
			blocks = append(blocks, common.RawMessage(updated))
			written = true
		}
	}
	if !written {
		raw, _ := common.Marshal(dto.ClaudeMediaMessage{Type: "text", Text: &text})
		blocks = append(blocks, raw)
	}
	data, _ = sjson.Set(data, "content", blocks)
	return data
}

func (g *claudeRecovery) readExtraMessage(c *gin.Context, text, reason string, first *dto.Usage) ([]byte, *dto.ClaudeResponse, *dto.Usage) {
	next, cancel := g.follow(c, text, reason, first.CompletionTokens, false)
	if next == nil {
		return nil, nil, first
	}
	defer cancel()
	defer next.Body.Close()
	body, err := io.ReadAll(next.Body)
	var extra dto.ClaudeResponse
	if err != nil || common.Unmarshal(body, &extra) != nil || extra.GetClaudeError() != nil || extra.Type != "message" {
		return nil, nil, first
	}
	body = normalizeClaudeStop(body, &extra)
	second := claudeMessageUsage(extra.Usage)
	g.estimateMissing(c, &extra, second, text)
	return body, &extra, g.combine(first, second)
}

func normalizeClaudeStop(data []byte, msg *dto.ClaudeResponse) []byte {
	if reason := claudeStopReason(msg.StopReason, gjson.GetBytes(data, "stop_details")); reason != msg.StopReason {
		msg.StopReason = reason
		data, _ = sjson.SetBytes(data, "stop_reason", reason)
	}
	return data
}

func (g *claudeRecovery) adjustJSON(c *gin.Context, data []byte, msg *dto.ClaudeResponse, usage *dto.Usage) ([]byte, *dto.Usage) {
	data = normalizeClaudeStop(data, msg)
	text, ok := visibleMessage(msg)
	reason := msg.StopReason
	recordClaudeInitial(g.report, reason, usage.CompletionTokens)
	g.report.FirstVisibleChars = utf8.RuneCountInString(text)
	if isClaudeRejection(reason) {
		g.skip("upstream_refusal")
		return data, usage
	}
	if !ok {
		g.skip("non_text_response")
		return data, usage
	}
	if reason != "" && reason != "max_tokens" && reason != "end_turn" && reason != "stop_sequence" {
		g.skip(diagnosticClaudeReason(reason))
		return data, usage
	}
	g.estimateMissing(c, msg, usage, "")
	g.report.FirstOutput = usage.CompletionTokens
	out, _, matched := textrecovery.StopAt(text, g.stops, true)
	g.markText(out)
	raw := string(data)
	if matched != "" {
		g.finish(reason, matched, false)
		return stoppedMessage(raw, out, matched), usage
	}
	if gjson.Get(raw, "stop_sequence").String() != "" {
		g.skip("stop_sequence")
		return data, usage
	}
	body, extra, total := g.readExtraMessage(c, text, reason, usage)
	if g.report.Action == "" {
		return data, usage
	}
	if extra != nil {
		if isClaudeRejection(extra.StopReason) {
			g.finish(extra.StopReason, "", false)
			return []byte(patchCombinedUsage(string(body), total)), total
		}
		tail, plain := visibleMessage(extra)
		if plain && (extra.StopReason == "" || extra.StopReason == "max_tokens" || extra.StopReason == "end_turn" || extra.StopReason == "stop_sequence") {
			tail, _ = trimClaudeOverlap(text, tail, true)
			if strings.TrimSpace(tail) != "" || extra.StopReason == "stop_sequence" {
				if g.report.Action == "retry" {
					// Keep the complete successful retry, including its ID
					// and signed thinking blocks, when the first body was empty.
					raw = string(body)
					text = ""
				}
				out, _, matched = textrecovery.StopAt(text+tail, g.stops, true)
				g.markText(out)
				g.finish(extra.StopReason, matched, true)
				raw = patchCombinedUsage(raw, total)
				if matched != "" {
					return stoppedMessage(raw, out, matched), total
				}
				if g.report.Action == "context" {
					raw = patchVisibleMessage(raw, out)
					raw, _ = sjson.Set(raw, "stop_sequence", gjson.GetBytes(body, "stop_sequence").Value())
				}
				raw, _ = sjson.Set(raw, "stop_reason", extra.StopReason)
				return []byte(raw), total
			}
		}
		raw = patchCombinedUsage(raw, total)
	}
	if g.report.Action == "retry" {
		status, payload := g.failure()
		c.JSON(status, payload)
		return nil, total
	}
	// Keep a usable prefix and its original terminal. Do not invent a
	// successful end_turn when an optional continuation failed.
	if reason == "" && g.report.Result != "quota_denied" {
		g.report.Result = "partial"
	}
	return []byte(raw), total
}

func stoppedMessage(raw, text, matched string) []byte {
	raw = patchVisibleMessage(raw, text)
	raw, _ = sjson.Set(raw, "stop_reason", "stop_sequence")
	raw, _ = sjson.Set(raw, "stop_sequence", matched)
	return []byte(raw)
}
