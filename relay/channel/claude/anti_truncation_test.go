package claude

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const roleGroup = "Claude【角色扮演】"
const conversation = `{"model":"claude-opus-5-5","max_tokens":8192,"system":"讲故事","messages":[{"role":"user","content":"继续"}],"output_config":{"effort":"high"},"thinking":{"type":"adaptive"}}`
const legUsage = `{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":30,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":4}}`
const startFrame = `{"type":"message_start","message":{"id":"msg_test","role":"assistant","type":"message","model":"claude-opus-5-5","content":[],"usage":` + legUsage + `}}`
const startText = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`
const stopText = `{"type":"content_block_stop","index":0}`
const stopFrame = `{"type":"message_stop"}`

func claudeEvents(frames ...string) string {
	return "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
}
func textFrame(index int, text string) string {
	return fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%q}}`, index, text)
}
func deltaFrame(reason string) string {
	return fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":8},"opaque":true}`, reason)
}
func claudeReply(stream bool, text, reason string) string {
	if !stream {
		return fmt.Sprintf(`{"type":"message","role":"assistant","model":"claude-opus-5-5","id":"msg_test","content":[{"type":"text","text":%q}],"stop_reason":%q,"usage":%s,"opaque":true}`, text, reason, legUsage)
	}
	wire := claudeEvents(startFrame, startText, textFrame(0, text))
	if reason != "" {
		wire += claudeEvents(stopText, deltaFrame(reason), stopFrame)
	}
	return wire
}

type claudeReservation struct {
	relaycommon.BillingSettler
	held int
	deny bool
}

func (r *claudeReservation) GetPreConsumedQuota() int { return r.held }
func (r *claudeReservation) ReserveBeforeSubmit(target int) error {
	if r.deny {
		return errors.New("private billing details")
	}
	r.held = target
	return nil
}

type recoveryResult struct {
	info               *relaycommon.RelayInfo
	usage              *dto.Usage
	requests           []string
	text, wire, reason string
	done, status       int
}

func claudeTestContext(t *testing.T, native, stream bool, url string) (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo, context.CancelFunc) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	settings := model_setting.GetClaudeSettings()
	prev, timeout := *settings, constant.StreamingTimeout
	settings.AntiTruncationGroups = []string{roleGroup}
	constant.StreamingTimeout = 5
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); *settings = prev; constant.StreamingTimeout = timeout })
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: url, ChannelType: constant.ChannelTypeAnthropic, UpstreamModelName: "claude-opus-5-5", ApiKey: "mock"},
		UsingGroup:  roleGroup, TokenGroup: "auto", RelayMode: relayconstant.RelayModeChatCompletions, IsStream: stream, ShouldIncludeUsage: true,
		RelayFormat: types.RelayFormatOpenAI, StartTime: time.Now(), OriginModelName: "claude-opus-5-5", Request: &dto.GeneralOpenAIRequest{},
		Billing: &claudeReservation{held: 30},
	}
	path := "/v1/chat/completions"
	if native {
		info.RelayFormat = types.RelayFormatClaude
		info.Request = &dto.ClaudeRequest{}
		path = "/v1/messages"
	}
	c.Request = httptest.NewRequestWithContext(ctx, "POST", path, nil)
	c.Request.Header.Set("Content-Type", "application/json")
	info.PriceData.QuotaToPreConsume = 30
	return c, w, info, cancel
}

func runClaudeRecovery(t *testing.T, native, stream bool, body string, replies []string, setup func(*relaycommon.RelayInfo, context.CancelFunc)) recoveryResult {
	t.Helper()
	requests := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		i := len(requests)
		requests <- string(raw)
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "mock" {
			t.Error("wrong route or headers")
		}
		if i >= len(replies) || replies[i] == "503" {
			w.WriteHeader(503)
			return
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = io.WriteString(w, replies[i])
	}))
	defer srv.Close()
	c, w, info, cancel := claudeTestContext(t, native, stream, srv.URL)
	body, _ = sjson.Set(body, "stream", stream)
	req, closer, err := relaycommon.NewOutboundJSONBody([]byte(body))
	require.NoError(t, err)
	defer closer.Close()
	a := &Adaptor{}
	up, err := a.DoRequest(c, info, req)
	require.NoError(t, err)
	if setup != nil {
		setup(info, cancel)
	}
	u, apiErr := a.DoResponse(c, up.(*http.Response), info)
	require.Nil(t, apiErr)
	result := recoveryResult{info: info, usage: u.(*dto.Usage), wire: w.Body.String(), status: w.Code}
	for len(requests) > 0 {
		result.requests = append(result.requests, <-requests)
	}
	for line := range strings.SplitSeq(result.wire, "\n") {
		if stream && !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		if raw == "[DONE]" || gjson.Get(raw, "type").String() == "message_stop" {
			result.done++
			continue
		}
		require.True(t, gjson.Valid(raw), raw)
		if native {
			result.text += gjson.Get(raw, "content_block.text").String() + gjson.Get(raw, "delta.text").String()
			for _, b := range gjson.Get(raw, "content").Array() {
				result.text += b.Get("text").String()
			}
			for _, p := range []string{"delta.stop_reason", "stop_reason"} {
				if v := gjson.Get(raw, p); v.Exists() {
					result.reason = v.String()
				}
			}
		} else {
			result.text += gjson.Get(raw, "choices.0.delta.content").String() + gjson.Get(raw, "choices.0.message.content").String()
			if reason := gjson.Get(raw, "choices.0.finish_reason").String(); reason != "" {
				result.reason = reason
			}
		}
	}
	return result
}

func eachClaudeFormat(t *testing.T, run func(*testing.T, bool, bool)) {
	for _, native := range []bool{true, false} {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("native=%t/stream=%t", native, stream), func(t *testing.T) { run(t, native, stream) })
		}
	}
}

func TestClaudeRecoverText(t *testing.T) {
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		replies := []string{claudeReply(stream, "她刚推开门，", ""), claudeReply(stream, "推开门，雨就停了。", "end_turn")}
		r := runClaudeRecovery(t, native, stream, conversation, replies, nil)
		require.Len(t, r.requests, 2)
		require.Equal(t, "她刚推开门，雨就停了。", r.text)
		require.Equal(t, "她刚推开门，", gjson.Get(r.requests[1], "messages.1.content").String())
		require.Equal(t, "user", gjson.Get(r.requests[1], "messages.2.role").String())
		require.Equal(t, "讲故事", gjson.Get(r.requests[1], "system").String())
		require.Equal(t, "adaptive", gjson.Get(r.requests[1], "thinking.type").String())
		require.EqualValues(t, 1024, gjson.Get(r.requests[1], "max_tokens").Int())
		require.Equal(t, "recovered", r.info.ClaudeRecovery.Result)
		require.Equal(t, "missing_terminal", r.info.ClaudeRecovery.Trigger)
		require.Equal(t, 60, r.info.Billing.GetPreConsumedQuota())
		require.Equal(t, 20, r.usage.PromptTokens)
		require.Equal(t, 60, r.usage.PromptTokensDetails.CachedTokens)
		require.Equal(t, 14, r.usage.PromptTokensDetails.CachedCreationTokens)
		require.Equal(t, 8, r.usage.ClaudeCacheCreation1hTokens)
		bill, ok := r.usage.BillingUsage.CanonicalUsage()
		require.True(t, ok)
		require.Equal(t, 20, bill.PromptTokens)
		require.Equal(t, 6, bill.ClaudeCacheCreation5mTokens)
		require.Equal(t, r.usage.CompletionTokens, bill.CompletionTokens)
		if stream {
			require.Equal(t, 1, r.done)
			require.Equal(t, "completed", r.info.StreamStatus.ResponseOutcome())
			if native {
				for _, event := range []string{"message_start", "content_block_start", "content_block_stop", "message_delta", "message_stop"} {
					require.Equal(t, 1, strings.Count(r.wire, "event: "+event+"\n"), r.wire)
				}
				require.Contains(t, r.wire, `"input_tokens":20`)
			} else {
				require.Equal(t, 1, strings.Count(r.wire, `"finish_reason":"stop"`))
				require.Contains(t, r.wire, `"prompt_tokens":94`)
			}
		} else {
			require.Equal(t, 10, r.usage.CompletionTokens)
		}
		if native {
			require.Equal(t, "end_turn", r.reason)
			require.Contains(t, r.wire, `"opaque":true`)
		} else {
			require.Equal(t, "stop", r.reason)
		}
	})
}

func TestClaudeLocalStopAndOverlap(t *testing.T) {
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		body, _ := sjson.Set(conversation, "stop_sequences", []string{"用户：", "END"})
		first := claudeReply(stream, "天亮了。用", "")
		second := claudeReply(stream, "户：不能输出", "end_turn")
		if stream {
			second = claudeEvents(startFrame, startText, textFrame(0, "户"), textFrame(0, "：不能输出"), stopText, deltaFrame("end_turn"), stopFrame)
		}
		r := runClaudeRecovery(t, native, stream, body, []string{first, second}, nil)
		require.Equal(t, "天亮了。", r.text)
		require.NotContains(t, r.wire, "不能输出")
		require.True(t, r.info.ClaudeRecovery.LocalStop)
		if native {
			require.Equal(t, "stop_sequence", r.reason)
			require.Contains(t, r.wire, `"stop_sequence":"用户："`)
		}
		r = runClaudeRecovery(t, native, stream, body, []string{claudeReply(stream, "结束END多余", "")}, nil)
		require.Equal(t, "结束", r.text)
		require.Len(t, r.requests, 1)
	})
}

func TestClaudeThinkingAndSplitEcho(t *testing.T) {
	first := claudeEvents(startFrame, `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"private reasoning"}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`, stopText, `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":"她看见"}}`, textFrame(1, "一片星空"))
	second := claudeEvents(startFrame, startText, textFrame(0, "一片"), textFrame(0, "星空，"), textFrame(0, "很美。"), stopText, deltaFrame("end_turn"), stopFrame)
	r := runClaudeRecovery(t, true, true, conversation, []string{first, second}, nil)
	require.Equal(t, "她看见一片星空，很美。", r.text)
	require.Contains(t, r.wire, "signed")
	require.NotContains(t, r.requests[1], "private reasoning")
	require.NotContains(t, r.requests[1], "signed")
	require.Equal(t, 2, strings.Count(r.wire, "event: content_block_stop\n"))
	require.Equal(t, 1, r.done)
	diag, _ := common.Marshal(r.info.ClaudeRecovery)
	require.NotContains(t, string(diag), "星空")
	require.NotContains(t, string(diag), "private")
}

func TestClaudeRecoveryEndTurnOptIn(t *testing.T) {
	const prefix = "暮色落在空无一人的旧车站，"
	enable := func(_ *relaycommon.RelayInfo, _ context.CancelFunc) {
		model_setting.GetClaudeSettings().RecoverIncompleteEndTurnEnabled = true
	}
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		first := claudeReply(stream, prefix, "end_turn")
		r := runClaudeRecovery(t, native, stream, conversation, []string{first}, nil)
		require.Len(t, r.requests, 1)
		require.Empty(t, r.info.ClaudeRecovery.Action)
		for _, echo := range []string{prefix, "，", ""} {
			r = runClaudeRecovery(t, native, stream, conversation, []string{first, claudeReply(stream, echo+"列车来了。", "end_turn")}, enable)
			require.Len(t, r.requests, 2)
			require.Equal(t, prefix+"列车来了。", r.text)
			require.Equal(t, "incomplete_end_turn", r.info.ClaudeRecovery.Trigger)
			require.Equal(t, "recovered", r.info.ClaudeRecovery.Result)
		}
		withStop, _ := sjson.Set(conversation, "stop_sequences", []string{"END"})
		r = runClaudeRecovery(t, native, stream, withStop, []string{first, claudeReply(stream, "列车来了。END多余", "end_turn")}, enable)
		require.Len(t, r.requests, 2)
		require.Equal(t, prefix+"列车来了。", r.text)
		require.True(t, r.info.ClaudeRecovery.LocalStop)
		require.True(t, r.info.ClaudeRecovery.HasStopSequences)
		require.Equal(t, "end_turn", r.info.ClaudeRecovery.InitialFinishReason)
		require.Equal(t, "stop_sequence", r.info.ClaudeRecovery.FinishReason)
		r = runClaudeRecovery(t, native, stream, conversation, []string{first, "503"}, enable)
		require.Len(t, r.requests, 2)
		require.Equal(t, prefix, r.text)
		require.Equal(t, "failed", r.info.ClaudeRecovery.Result)
		if stream {
			require.Equal(t, 1, r.done)
		}
	})
}

func TestClaudeRecoveryLimitsAndReasons(t *testing.T) {
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		for _, reason := range []string{"end_turn", "stop_sequence", "refusal", "tool_use", "pause_turn", "model_context_window_exceeded", "unknown"} {
			r := runClaudeRecovery(t, native, stream, conversation, []string{claudeReply(stream, "原文", reason)}, nil)
			require.Len(t, r.requests, 1, reason)
			require.Equal(t, reason == "refusal", r.info.PerformanceBusinessRejection)
		}
		limited := func(i *relaycommon.RelayInfo, _ context.CancelFunc) {
			if native {
				i.Request = &dto.ClaudeRequest{MaxTokens: commonPointer(uint(42))}
			} else {
				i.Request = &dto.GeneralOpenAIRequest{MaxCompletionTokens: commonPointer(uint(42))}
			}
		}
		first := claudeReply(stream, "她说", "max_tokens")
		r := runClaudeRecovery(t, native, stream, conversation, []string{first}, limited)
		require.Len(t, r.requests, 1)
		if stream {
			require.Equal(t, "incomplete", r.info.StreamStatus.ResponseOutcome())
		}
		r = runClaudeRecovery(t, native, stream, conversation, []string{first, claudeReply(stream, "晚安", "max_tokens")}, nil)
		require.Len(t, r.requests, 2)
		require.Equal(t, "她说晚安", r.text)
		require.Equal(t, "partial", r.info.ClaudeRecovery.Result)
		r = runClaudeRecovery(t, native, stream, conversation, []string{claudeReply(stream, "她说", ""), claudeReply(stream, "晚安。", "end_turn")}, limited)
		require.Len(t, r.requests, 2)
		require.Equal(t, 42-r.info.ClaudeRecovery.Calls[0].CompletionTokens, int(gjson.Get(r.requests[1], "max_tokens").Int()))
	})
}

func TestClaudeRecoveryEmptyAndReservation(t *testing.T) {
	deny := func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.Billing.(*claudeReservation).deny = true }
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		empty := claudeReply(stream, "", "end_turn")
		r := runClaudeRecovery(t, native, stream, conversation, []string{empty, claudeReply(stream, "你好。", "end_turn")}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.PriceData.UsePrice = true })
		require.Equal(t, "你好。", r.text)
		require.Len(t, r.requests, 2)
		require.Len(t, gjson.Get(r.requests[1], "messages").Array(), 1)
		require.Equal(t, "retry", r.info.ClaudeRecovery.Action)
		require.Equal(t, 30, r.info.Billing.GetPreConsumedQuota())
		r = runClaudeRecovery(t, native, stream, conversation, []string{empty, empty}, nil)
		require.Len(t, r.requests, 2)
		require.Contains(t, r.wire, "incomplete_response")
		require.Zero(t, r.done)
		r = runClaudeRecovery(t, native, stream, conversation, []string{empty}, deny)
		require.Len(t, r.requests, 1)
		require.Equal(t, "quota_denied", r.info.ClaudeRecovery.Result)
		require.Contains(t, r.wire, "insufficient_quota")
		require.NotContains(t, r.wire, "private billing")
		if stream {
			require.True(t, r.info.StreamStatus.ResponseFailed())
		} else {
			require.Equal(t, 403, r.status)
		}
	})
}

func TestClaudeRecoverySkipsUnsafeReplays(t *testing.T) {
	replies := []string{claudeReply(true, "正文", "end_turn")}
	for _, tc := range []struct {
		path, raw, skip string
	}{
		{"tools", `[{"name":"test"}]`, "tools"},
		{"tool_choice", `{"type":"tool","name":"test"}`, "tool_choice"},
		{"output_config.format", `{"type":"json_schema"}`, "structured_output"},
		{"messages.0.content", `[{"type":"image"}]`, "non_text_history"},
		{"messages.0.content", `[{"type":"tool_result"}]`, "tool_history"},
		{"messages.0.role", `"assistant"`, "missing_user_turn"},
		{"max_tokens", `0`, "missing_output_limit"},
	} {
		body, _ := sjson.SetRaw(conversation, tc.path, tc.raw)
		r := runClaudeRecovery(t, true, true, body, replies, nil)
		require.Len(t, r.requests, 1)
		require.Equal(t, "skipped", r.info.ClaudeRecovery.Result)
		require.Equal(t, tc.skip, r.info.ClaudeRecovery.SkipReason)
		require.Equal(t, "end_turn", r.info.ClaudeRecovery.InitialFinishReason)
		require.Equal(t, 8, r.info.ClaudeRecovery.FirstOutput)
		require.Equal(t, "正文", r.text)
		require.Equal(t, 1, r.done)
		require.Equal(t, "completed", r.info.StreamStatus.ResponseOutcome())
		require.Equal(t, 30, r.info.Billing.GetPreConsumedQuota())
		require.Equal(t, 8, r.usage.CompletionTokens)
	}
	retry := runClaudeRecovery(t, false, true, conversation, replies, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.RetryIndex = 1 })
	require.Equal(t, "channel_retry", retry.info.ClaudeRecovery.SkipReason)
	require.Len(t, retry.requests, 1)
	require.Equal(t, 1, retry.done)
	for _, setup := range []func(*relaycommon.RelayInfo, context.CancelFunc){
		func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.UsingGroup = "auto" },
		func(i *relaycommon.RelayInfo, _ context.CancelFunc) {
			i.UsingGroup = "another"
			i.TokenGroup = roleGroup
		},
		func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.IsChannelTest = true },
		func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.ChannelType = constant.ChannelTypeGemini },
	} {
		r := runClaudeRecovery(t, false, true, conversation, replies, setup)
		require.Nil(t, r.info.ClaudeRecovery)
		require.Len(t, r.requests, 1)
	}
	r := runClaudeRecovery(t, true, true, conversation, replies, func(i *relaycommon.RelayInfo, cancel context.CancelFunc) { cancel() })
	require.Len(t, r.requests, 1)
	require.Zero(t, r.done)
}

func TestClaudeStreamFailureAndTerminal(t *testing.T) {
	for _, native := range []bool{true, false} {
		first := claudeReply(true, "月光", "")
		for _, tail := range []string{"503", claudeReply(true, "月光", "end_turn"), claudeReply(true, "如水", "")} {
			r := runClaudeRecovery(t, native, true, conversation, []string{first, tail}, nil)
			require.Len(t, r.requests, 2)
			require.Equal(t, 0, r.done)
			require.Contains(t, r.wire, "incomplete_response")
			require.True(t, r.info.StreamStatus.ResponseFailed())
			require.NotContains(t, r.text, "月光月光")
		}
		for _, kind := range []string{"rate_limit_error", "invalid_request_error", "authentication_error", "unknown_error"} {
			failure := claudeEvents(fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":"private"}}`, kind))
			r := runClaudeRecovery(t, native, true, conversation, []string{first + failure}, nil)
			require.Len(t, r.requests, 1)
			require.True(t, r.info.StreamStatus.ResponseFailed())
			require.NotContains(t, r.wire, "private")
		}
		r := runClaudeRecovery(t, native, true, conversation, []string{first + claudeEvents(`{"type":"error","error":{"type":"overloaded_error","message":"private"}}`), claudeReply(true, "如水", "end_turn")}, nil)
		require.Equal(t, "stream_error", r.info.ClaudeRecovery.Trigger)
		require.Equal(t, "月光如水", r.text)
		require.Equal(t, 1, r.done)
		r = runClaudeRecovery(t, native, true, conversation, []string{first + claudeEvents(stopText, deltaFrame("end_turn"))}, nil)
		require.Len(t, r.requests, 1)
		require.Equal(t, 1, r.done)
		r = runClaudeRecovery(t, native, true, conversation, []string{first, claudeReply(true, "", "refusal")}, nil)
		require.True(t, r.info.PerformanceBusinessRejection)
		require.Equal(t, "rejected", r.info.ClaudeRecovery.Result)
	}
}

func TestClaudeEmptyHTTPBodyAndMissingUsage(t *testing.T) {
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		r := runClaudeRecovery(t, native, stream, conversation, []string{"", claudeReply(stream, "收到了。", "end_turn")}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.SetEstimatePromptTokens(5000) })
		require.Len(t, r.requests, 2)
		require.Equal(t, "收到了。", r.text)
		require.Equal(t, 10, r.usage.PromptTokens)
		require.Zero(t, r.info.ClaudeRecovery.Calls[0].PromptTokens)
		require.Equal(t, "recovered", r.info.ClaudeRecovery.Result)
		if native {
			require.Contains(t, r.wire, "msg_test")
		}
	})
}

func TestClaudeAnchorAndPunctuation(t *testing.T) {
	for _, tc := range []struct{ previous, next, want string }{
		{"暮色落在旧车站，", "，列车来了。", "列车来了。"},
		{"等等……", "……来了", "……来了"},
		{"她笑了哈哈", "哈哈！", "哈哈！"},
		{"the", "hero", "hero"},
		{"the road", "roadside", "roadside"},
	} {
		got, wait := trimClaudeOverlap(tc.previous, tc.next, true)
		require.False(t, wait)
		require.Equal(t, tc.want, got)
	}
	const prefix = "The green lantern on the platform started glowi"
	anchor := continuationAnchor(prefix)
	require.Equal(t, 24, len(anchor))
	got, wait := trimClaudeOverlap(prefix, anchor+"ng.", true)
	require.False(t, wait)
	require.Equal(t, "ng.", got)
}

func TestClaudeManualThinkingAndAggregateBilling(t *testing.T) {
	body, _ := sjson.SetRaw(conversation, "thinking", `{"type":"enabled","budget_tokens":6400}`)
	first, _ := sjson.SetRaw(claudeReply(false, "门开了，", ""), "usage.billing_usage", `{"source":"claude_messages","semantic":"anthropic","claude_usage":{"input_tokens":120,"output_tokens":15,"cache_creation_input_tokens":3}}`)
	r := runClaudeRecovery(t, true, false, body, []string{first, claudeReply(false, "灯也亮了。", "end_turn")}, nil)
	require.Len(t, r.requests, 2)
	require.EqualValues(t, 2048, gjson.Get(r.requests[1], "max_tokens").Int())
	require.EqualValues(t, 1024, gjson.Get(r.requests[1], "thinking.budget_tokens").Int())
	require.EqualValues(t, 20, gjson.Get(r.wire, "usage.input_tokens").Int())
	require.EqualValues(t, 130, gjson.Get(r.wire, "usage.billing_usage.claude_usage.input_tokens").Int())
	bill, ok := r.usage.BillingUsage.CanonicalUsage()
	require.True(t, ok)
	require.Equal(t, 130, bill.PromptTokens)
	require.Equal(t, 20, bill.CompletionTokens)
	require.Equal(t, 6, bill.ClaudeCacheCreation5mTokens)
}

func TestClaudeStreamLateUsagePreservesStop(t *testing.T) {
	wire := claudeEvents(startFrame, startText, textFrame(0, "结束"), stopText, deltaFrame("end_turn"), `{"type":"message_delta","usage":{"output_tokens":32}}`, stopFrame)
	r := runClaudeRecovery(t, true, true, conversation, []string{wire}, nil)
	require.Equal(t, "end_turn", r.reason)
	require.Equal(t, 1, r.done)
	require.Len(t, r.requests, 1)
	require.Equal(t, 32, r.usage.CompletionTokens)
	require.Contains(t, r.wire, `"output_tokens":32`)
	require.Equal(t, 1, strings.Count(r.wire, "event: message_delta\n"))
}

func TestClaudeRecoveryNonTextResponseAndNoChargeForEmptySecond(t *testing.T) {
	for _, kind := range []string{"tool_use", "server_tool_use", "unknown"} {
		block := fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":%q,"name":"preview","id":"a","input":{}}}`, kind)
		r := runClaudeRecovery(t, true, true, conversation, []string{claudeEvents(startFrame, block, stopText, deltaFrame("tool_use"), stopFrame)}, nil)
		require.Len(t, r.requests, 1)
		require.Equal(t, 1, r.done)
		require.Contains(t, r.wire, "preview")
	}
	r := runClaudeRecovery(t, false, true, conversation, []string{claudeReply(true, "开头", ""), claudeEvents(`{"type":"message_start","message":{"id":"second","model":"claude-opus-5-5","usage":{}}}`, `{"type":"error","error":{"type":"overloaded_error"}}`)}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.SetEstimatePromptTokens(5000) })
	require.Len(t, r.requests, 2)
	require.Zero(t, r.info.ClaudeRecovery.ExtraInput)
	require.Equal(t, 10, r.usage.PromptTokens)
	require.True(t, r.info.StreamStatus.ResponseFailed())
}
