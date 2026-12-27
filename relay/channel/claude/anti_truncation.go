package claude

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/internal/textrecovery"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type claudeRecovery struct {
	info           *relaycommon.RelayInfo
	report         *relaycommon.TextRecoveryInfo
	request        *http.Request
	stops          []string
	limit          int
	defaultLimit   bool
	recoverEndTurn bool
	walletErr      *service.WalletBalanceError
}

func newClaudeRecovery(info *relaycommon.RelayInfo, resp *http.Response) *claudeRecovery {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeAnthropic || info.IsChannelTest {
		return nil
	}
	enabled, recoverEndTurn := model_setting.ClaudeRecoverySettings(info.UsingGroup)
	if !enabled || info.RelayFormat != types.RelayFormatClaude &&
		(info.RelayFormat != types.RelayFormatOpenAI || info.RelayMode != relayconstant.RelayModeChatCompletions) {
		return nil
	}

	// Log the decision even for an ineligible request. A missing report used
	// to make an early return indistinguishable from a disabled group.
	g := &claudeRecovery{
		info: info, report: &relaycommon.TextRecoveryInfo{}, recoverEndTurn: recoverEndTurn,
	}
	info.ClaudeRecovery = g.report
	if reason := g.inspectRequest(resp); reason != "" {
		g.skip(reason)
		return nil
	}
	return g
}

func (g *claudeRecovery) inspectRequest(resp *http.Response) string {
	if g.info.RetryIndex != 0 {
		return "channel_retry"
	}
	if resp == nil || resp.Request == nil || resp.Request.GetBody == nil || resp.Request.Method != http.MethodPost {
		return "request_not_replayable"
	}
	if resp.Request.Header.Get("Content-Encoding") != "" {
		return "encoded_request"
	}
	// Inspect the actual request after conversion, overrides and plugins.
	const maxReplaySize = 16 << 20
	if resp.Request.ContentLength > maxReplaySize {
		return "request_too_large"
	}
	reader, err := resp.Request.GetBody()
	if err != nil {
		return "request_body_unavailable"
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, maxReplaySize+1))
	if err != nil {
		return "request_body_unavailable"
	}
	if len(body) > maxReplaySize {
		return "request_too_large"
	}
	if !gjson.ValidBytes(body) {
		return "invalid_request_json"
	}
	req := gjson.ParseBytes(body)
	g.report.MaxTokens = int(req.Get("max_tokens").Int())
	if g.report.MaxTokens <= 0 {
		return "missing_output_limit"
	}
	if v := req.Get("stop_sequences"); v.Exists() && common.UnmarshalJsonStr(v.Raw, &g.stops) != nil {
		return "invalid_stop_sequences"
	}
	g.stops = slices.DeleteFunc(g.stops, func(s string) bool { return s == "" })
	g.report.HasStopSequences = len(g.stops) > 0
	if req.Get("stream").Bool() != g.info.IsStream {
		return "stream_mode_mismatch"
	}

	g.request = resp.Request
	g.limit = g.report.MaxTokens
	if reason := g.inspectClient(req.Get("model").String()); reason != "" {
		return reason
	}
	return conversationSkipReason(req)
}

func (g *claudeRecovery) inspectClient(model string) string {
	report := g.report
	// Match the converter's precedence. A zero max_completion_tokens is
	// often an unset field alongside a positive max_tokens.
	switch client := g.info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		report.ClientMaxTokens = int(client.GetMaxTokens())
		if client.N != nil && *client.N != 1 {
			return "multiple_choices"
		}
		if len(client.Tools) > 0 || hasDeclarations(gjson.ParseBytes(client.Functions)) || client.WebSearchOptions != nil {
			return "tools"
		}
		if f := client.ResponseFormat; f != nil && ((f.Type != "" && f.Type != "text") || hasDeclarations(gjson.ParseBytes(f.JsonSchema))) {
			return "structured_output"
		}
	case *dto.ClaudeRequest:
		if client.MaxTokens != nil {
			report.ClientMaxTokens = int(*client.MaxTokens)
			if report.ClientMaxTokens == 0 {
				return "zero_output_limit"
			}
		}
	default:
		// Without an original request the upstream cap cannot be extended.
		return ""
	}
	if report.ClientMaxTokens < 0 {
		return "invalid_output_limit"
	}
	if report.ClientMaxTokens > 0 {
		g.limit = min(g.limit, report.ClientMaxTokens)
	} else {
		g.defaultLimit = g.limit == model_setting.GetClaudeSettings().GetDefaultMaxTokens(model)
	}
	return ""
}

func hasDeclarations(v gjson.Result) bool {
	return v.Exists() && v.Type != gjson.Null && !(v.IsArray() && len(v.Array()) == 0)
}

func conversationSkipReason(req gjson.Result) string {
	for _, key := range []string{"tools", "mcp_servers", "functions"} {
		if hasDeclarations(req.Get(key)) {
			return "tools"
		}
	}
	// Some clients send a choice even without declaring any tools. An
	// explicit tool or a required call still makes the request unsafe.
	if choice := req.Get("tool_choice"); hasDeclarations(choice) {
		kind := choice.String()
		if choice.IsObject() {
			kind = choice.Get("type").String()
		}
		if (kind != "none" && kind != "auto") || choice.Get("name").Exists() || choice.Get("function").Exists() {
			return "tool_choice"
		}
	}
	for _, key := range []string{"container", "context_management", "max_tokens_to_sample"} {
		if hasDeclarations(req.Get(key)) {
			return "stateful_request"
		}
	}
	for _, key := range []string{"output_format", "output_config.format", "response_format"} {
		if f := req.Get(key); hasDeclarations(f) && (f.Get("type").String() != "text" || f.Get("schema").Exists() || f.Get("json_schema").Exists()) {
			return "structured_output"
		}
	}
	messages := req.Get("messages")
	if !messages.IsArray() || req.Get("model").String() == "" {
		return "invalid_conversation"
	}
	seenUser := false
	for _, msg := range messages.Array() {
		role := msg.Get("role").String()
		switch role {
		case "user":
			seenUser = true
		case "assistant":
		default:
			return "unsupported_role"
		}
		content := msg.Get("content")
		if content.Type == gjson.String {
			continue
		}
		if !content.IsArray() {
			return "invalid_content"
		}
		for _, part := range content.Array() {
			switch part.Get("type").String() {
			case "text":
				if part.Get("text").Type != gjson.String {
					return "invalid_content"
				}
			case "tool_use", "tool_result", "server_tool_use":
				return "tool_history"
			case "thinking", "redacted_thinking":
				// Preserve existing assistant thinking blocks verbatim. They
				// are never copied into the visible continuation prompt.
				if role != "assistant" {
					return "invalid_content"
				}
			default:
				return "non_text_history"
			}
		}
	}
	if !seenUser {
		return "missing_user_turn"
	}
	return ""
}

// A roleplay client may already have supplied the start of the assistant
// turn. Extend it in place so we never send adjacent assistant turns, echo
// the client's prefix downstream or remove cache-control fields.
func appendClaudeContinuation(body []byte, text string) ([]byte, error) {
	turns := gjson.GetBytes(body, "messages").Array()
	if len(turns) == 0 {
		return nil, fmt.Errorf("missing messages")
	}
	last := turns[len(turns)-1]
	var err error
	if last.Get("role").String() == "assistant" {
		path := fmt.Sprintf("messages.%d.content", len(turns)-1)
		content := last.Get("content")
		if content.IsArray() {
			body, err = sjson.SetBytes(body, path+".-1", dto.ClaudeMediaMessage{Type: "text", Text: &text})
		} else {
			body, err = sjson.SetBytes(body, path, content.String()+text)
		}
	} else {
		body, err = sjson.SetBytes(body, "messages.-1", dto.ClaudeMessage{Role: "assistant", Content: text})
	}
	if err != nil {
		return nil, err
	}
	return sjson.SetBytes(body, "messages.-1", dto.ClaudeMessage{Role: "user", Content: claudeContinuationPrompt(text)})
}

func (g *claudeRecovery) markText(text string) {
	if g.report.FirstTextMS == 0 && !g.info.StartTime.IsZero() && strings.TrimSpace(text) != "" {
		g.report.FirstTextMS = max(time.Since(g.info.StartTime).Milliseconds(), 1)
	}
}

// Keep diagnostic values bounded even when a proxy puts free-form text
// into stop_reason. The original reason stays on the wire.
func diagnosticClaudeReason(reason string) string {
	switch strings.ToLower(reason) {
	case "":
		return "missing"
	case "end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn",
		"model_context_window_exceeded", "refusal", "content_filter":
		return strings.ToLower(reason)
	default:
		return "unknown"
	}
}

func recordClaudeInitial(report *relaycommon.TextRecoveryInfo, reason string, used int) {
	report.InitialFinishReason = diagnosticClaudeReason(reason)
	report.FinishReason = report.InitialFinishReason
	report.FirstOutput = used
}

func isClaudeRejection(reason string) bool {
	return strings.EqualFold(reason, "refusal") || strings.EqualFold(reason, "content_filter")
}

// Some compatible upstreams report a refusal only in stop_details. It
// takes precedence over a missing or generic end_turn. Do not examine prose.
func claudeStopReason(reason string, details gjson.Result) string {
	if !isClaudeRejection(reason) && isClaudeRejection(details.Get("type").String()) {
		return "refusal"
	}
	return reason
}

func (g *claudeRecovery) skip(reason string) {
	g.report.Result, g.report.SkipReason = "skipped", reason
	if reason == "upstream_refusal" {
		g.report.Result = "rejected"
	}
}

// A missing period on its own is common in chat. For dialogue, require a
// long unclosed quotation on the last line and an abrupt word ending.
func looksInterruptedClaude(text string) bool {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "```") || strings.Contains(text, "~~~") {
		return false
	}
	line := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
	if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "|") || strings.Contains(line, "`") {
		return false
	}
	if textrecovery.LooksInterrupted(text) {
		return true
	}
	last, _ := utf8.DecodeLastRuneInString(line)
	if !unicode.IsLetter(last) {
		return false
	}
	for _, pair := range [][2]rune{{'“', '”'}, {'「', '」'}, {'『', '』'}} {
		open := strings.LastIndex(line, string(pair[0]))
		if open > strings.LastIndex(line, string(pair[1])) && utf8.RuneCountInString(line[open+utf8.RuneLen(pair[0]):]) >= 16 {
			return true
		}
	}
	return false
}

// Claude sometimes restarts with just the preceding clause separator.
// Keep expressive punctuation (ellipsis, exclamation marks) and repeated
// syllables. Wait for potential longer overlaps before removing a separator.
func trimClaudeOverlap(previous, next string, final bool) (string, bool) {
	text, wait := textrecovery.TrimRepeatedPrefix(previous, next, final)
	if !wait && text == next && next != "" {
		// An exact copy of the requested anchor can begin or end in the
		// middle of an English word. A short incidental match cannot.
		anchor := continuationAnchor(previous)
		if utf8.RuneCountInString(anchor) >= 8 && strings.HasPrefix(next, anchor) {
			return next[len(anchor):], false
		}
		last, _ := utf8.DecodeLastRuneInString(previous)
		if strings.ContainsRune("，,、：:；;", last) {
			text = strings.TrimPrefix(text, string(last))
		}
	}
	return text, wait
}

func continuationAnchor(text string) string {
	pos := len(text)
	for i := 0; pos > 0 && i < 24; i++ {
		_, n := utf8.DecodeLastRuneInString(text[:pos])
		pos -= n
	}
	return text[pos:]
}

// Give the model a short verbatim starting point. A generic "continue"
// can elicit commentary about the previous answer instead of its suffix.
func claudeContinuationPrompt(text string) string {
	anchor := continuationAnchor(text)
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return fmt.Sprintf("请按原任务补全助手的上一条消息。输出必须以 %q 内的原文开头（不要输出外层引号），接着写完缺失的后文。只输出正文，保持原语言、角色、视角和文风，不要解释、评论或替用户发言。", anchor)
	}
	return fmt.Sprintf("Complete the assistant's last message following the original request. Start with the exact text %q (without the enclosing quotes), then supply the missing ending. Output only the text in the same language, role, perspective and style. Do not explain, comment or speak for the user.", anchor)
}

// Only visible assistant text enters a new turn. Ending the request with a
// user turn also works on models which do not accept assistant prefills.
func (g *claudeRecovery) follow(c *gin.Context, text, reason string, used int, transient bool) (*http.Response, context.CancelFunc) {
	if g.report.Action != "" || g.report.LocalStop {
		return nil, nil
	}
	if c.Request.Context().Err() != nil {
		g.skip("cancelled")
		return nil, nil
	}
	if g.info.PerformanceBusinessRejection || isClaudeRejection(reason) {
		g.skip("upstream_refusal")
		return nil, nil
	}
	empty := strings.TrimSpace(text) == ""
	// Only the gateway default is a per-call limit. A compatible upstream
	// can report more tokens than requested, even with end_turn. Preserve
	// its full usage for billing without exhausting a nonexistent client cap.
	remaining := g.limit
	if !g.defaultLimit {
		remaining -= used
	}
	trigger := reason
	switch reason {
	case "end_turn":
		// Both callers already checked local and upstream stop matches.
		// An empty reply with stops is ambiguous, so never retry it.
		if empty && len(g.stops) > 0 {
			g.skip("empty_with_stops")
			return nil, nil
		}
		if !empty && !g.recoverEndTurn {
			g.skip("end_turn_detection_disabled")
			return nil, nil
		}
		if !empty && !looksInterruptedClaude(text) {
			g.skip("complete_end_turn")
			return nil, nil
		}
		trigger = "incomplete_end_turn"
	case "max_tokens":
		if !g.defaultLimit {
			g.skip("output_limit")
			return nil, nil
		}
	case "":
		trigger = "missing_terminal"
	default:
		g.skip(diagnosticClaudeReason(reason))
		return nil, nil
	}
	if remaining <= 0 || used < 0 {
		g.skip("budget_exhausted")
		return nil, nil
	}
	mode := "context"
	if empty {
		mode, trigger = "retry", "empty"
	}
	if transient {
		trigger = "stream_error"
	}
	g.report.Action, g.report.Trigger, g.report.Result = mode, trigger, "failed"
	r, err := g.request.GetBody()
	if err != nil {
		return nil, nil
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, nil
	}
	if !empty {
		body, err = appendClaudeContinuation(body, text)
		if err != nil {
			return nil, nil
		}
	}
	// Bound the extra generation. Manual thinking requires at least 1024
	// thinking tokens and room for text. Avoid an invalid budget on replay.
	budget := min(remaining, 1024)
	if gjson.GetBytes(body, "thinking.type").String() == "enabled" {
		if remaining >= 2048 {
			budget = 2048
			body, err = sjson.SetBytes(body, "thinking.budget_tokens", 1024)
		} else {
			// Omit manual thinking rather than forcing a mode that some
			// Claude models reject. Adaptive requests are left intact.
			body, err = sjson.DeleteBytes(body, "thinking")
		}
		if err != nil {
			return nil, nil
		}
	}
	body, err = sjson.SetBytes(body, "max_tokens", budget)
	if err != nil {
		return nil, nil
	}
	return textrecovery.Follow(c, g.info, g.request, body, g.report, &g.walletErr)
}

func (g *claudeRecovery) finish(reason, matched string, added bool) {
	if matched != "" {
		g.report.LocalStop = true
		reason = "stop_sequence"
	}
	g.report.FinishReason = diagnosticClaudeReason(reason)
	if g.report.Action == "" {
		if matched != "" {
			g.skip("local_stop")
		}
		return
	}
	switch {
	case isClaudeRejection(reason):
		g.report.Result = "rejected"
	case !added && matched == "":
		g.report.Result = "failed"
	case reason == "end_turn" || reason == "stop_sequence":
		g.report.Result = "recovered"
	default:
		g.report.Result = "partial"
	}
}

type recoveryError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
}

func (g *claudeRecovery) failure() (int, recoveryError) {
	code, kind, message, status := "incomplete_response", "upstream_error", "Claude response ended before completion", http.StatusBadGateway
	if g.info.PerformanceBusinessRejection {
		code, kind, message, status = "content_filter", "invalid_request_error", "Claude declined this request", http.StatusBadRequest
		g.report.Result = "rejected"
	} else if g.report.Action == "retry" && g.report.Result == "quota_denied" {
		code, kind, message, status = string(types.ErrorCodeInsufficientUserQuota), "insufficient_quota", "Insufficient quota to retry an empty Claude response", http.StatusForbidden
		if g.walletErr != nil {
			message = g.walletErr.Error()
		}
	} else if g.report.Result != "quota_denied" {
		g.report.Result = "incomplete"
	}
	payload := recoveryError{Type: "error"}
	payload.Error.Type, payload.Error.Message, payload.Error.Code = kind, message, code
	return status, payload
}
