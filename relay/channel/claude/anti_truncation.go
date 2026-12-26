package claude

import (
	"context"
	"fmt"
	"io"
	"net/http"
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
	if info == nil || resp == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeAnthropic ||
		info.IsChannelTest || info.RetryIndex != 0 || resp.Request == nil || resp.Request.GetBody == nil ||
		resp.Request.Method != http.MethodPost || resp.Request.Header.Get("Content-Encoding") != "" {
		return nil
	}
	enabled, recoverEndTurn := model_setting.ClaudeRecoverySettings(info.UsingGroup)
	if !enabled || info.RelayFormat != types.RelayFormatClaude &&
		(info.RelayFormat != types.RelayFormatOpenAI || info.RelayMode != relayconstant.RelayModeChatCompletions) {
		return nil
	}
	// Use the final outbound body after conversion, overrides and plugins.
	// Keep large, disk-backed requests out of the in-memory rewrite path.
	const maxReplaySize = 16 << 20
	if resp.Request.ContentLength > maxReplaySize {
		return nil
	}
	reader, err := resp.Request.GetBody()
	if err != nil {
		return nil
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, maxReplaySize+1))
	if err != nil || len(body) > maxReplaySize || !gjson.ValidBytes(body) {
		return nil
	}
	req := gjson.ParseBytes(body)
	if !plainConversation(req) || req.Get("stream").Bool() != info.IsStream {
		return nil
	}
	var stops []string
	if s := req.Get("stop_sequences"); s.Exists() && common.UnmarshalJsonStr(s.Raw, &stops) != nil {
		return nil
	}
	// A Claude max_tokens field is normally mandatory. Only a gateway
	// default can be extended on max_tokens, never an explicit client cap.
	limit := int(req.Get("max_tokens").Int())
	if limit <= 0 {
		return nil
	}
	var clientLimit *uint
	switch client := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		if client.N != nil && *client.N != 1 || len(client.Tools) > 0 || len(client.Functions) > 0 ||
			client.ResponseFormat != nil && client.ResponseFormat.Type != "text" {
			return nil
		}
		clientLimit = client.MaxCompletionTokens
		if clientLimit == nil {
			clientLimit = client.MaxTokens
		}
	case *dto.ClaudeRequest:
		clientLimit = client.MaxTokens
	default:
		// Without the original request there is no proof this is a default.
		v := uint(limit)
		clientLimit = &v
	}
	if clientLimit != nil {
		limit = min(limit, int(*clientLimit))
		if limit <= 0 {
			return nil
		}
	}
	info.ClaudeRecovery = &relaycommon.TextRecoveryInfo{}
	return &claudeRecovery{
		info: info, report: info.ClaudeRecovery, request: resp.Request, stops: stops, limit: limit,
		defaultLimit:   clientLimit == nil && limit == model_setting.GetClaudeSettings().GetDefaultMaxTokens(req.Get("model").String()),
		recoverEndTurn: recoverEndTurn,
	}
}

func plainConversation(req gjson.Result) bool {
	for _, key := range []string{"tools", "tool_choice", "mcp_servers", "container", "context_management", "output_format", "output_config.format", "response_format", "max_tokens_to_sample"} {
		v := req.Get(key)
		if v.Exists() && v.Type != gjson.Null && !(v.IsArray() && len(v.Array()) == 0) {
			return false
		}
	}
	messages := req.Get("messages")
	if !messages.IsArray() || req.Get("model").String() == "" {
		return false
	}
	var last string
	for _, msg := range messages.Array() {
		last = msg.Get("role").String()
		if last != "assistant" && last != "user" {
			return false
		}
		content := msg.Get("content")
		if content.Type == gjson.String {
			continue
		}
		if !content.IsArray() {
			return false
		}
		for _, part := range content.Array() {
			if part.Get("type").String() != "text" || part.Get("text").Type != gjson.String {
				return false
			}
		}
	}
	return last == "user"
}

func (g *claudeRecovery) markText(text string) {
	if g.report.FirstTextMS == 0 && !g.info.StartTime.IsZero() && strings.TrimSpace(text) != "" {
		g.report.FirstTextMS = max(time.Since(g.info.StartTime).Milliseconds(), 1)
	}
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
	if c.Request.Context().Err() != nil || g.report.LocalStop || g.info.PerformanceBusinessRejection || g.report.Action != "" {
		return nil, nil
	}
	empty := strings.TrimSpace(text) == ""
	remaining := g.limit - used
	trigger := reason
	switch reason {
	case "end_turn":
		if len(g.stops) > 0 || !empty && (!g.recoverEndTurn || !textrecovery.LooksInterrupted(text)) {
			return nil, nil
		}
		trigger = "incomplete_end_turn"
	case "max_tokens":
		if !g.defaultLimit {
			return nil, nil
		}
		remaining = g.limit
	case "":
		trigger = "missing_terminal"
	default:
		// Includes stop_sequence, refusal, pause_turn, tool_use, and
		// model_context_window_exceeded. Unknown reasons are not resumable.
		return nil, nil
	}
	if remaining <= 0 || used < 0 {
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
		for _, msg := range []dto.ClaudeMessage{
			{Role: "assistant", Content: text},
			{Role: "user", Content: claudeContinuationPrompt(text)},
		} {
			body, err = sjson.SetBytes(body, "messages.-1", msg)
			if err != nil {
				return nil, nil
			}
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
	g.report.FinishReason = reason
	if g.report.Action == "" {
		return
	}
	switch {
	case reason == "refusal":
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
	if g.report.Action == "retry" && g.report.Result == "quota_denied" {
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
