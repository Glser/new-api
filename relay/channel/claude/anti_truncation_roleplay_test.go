package claude

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Exercise the actual Chat parser, model suffix handling and Claude converter.
// A converted Claude fixture alone would miss options synthesized by the bridge.
func convertedRoleplay(t *testing.T, params string) (string, *dto.GeneralOpenAIRequest) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(params))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	req, err := helper.GetAndValidateRequest(c, types.RelayFormatOpenAI)
	require.NoError(t, err)
	original := req.(*dto.GeneralOpenAIRequest)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, original.Model)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, roleGroup)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, req, nil)
	require.NoError(t, err)
	info.InitChannelMeta(c)
	request, err := common.DeepCopy(original)
	require.NoError(t, err)
	require.NoError(t, helper.ModelMappedHelper(c, info, request))
	require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, request))
	converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, request)
	require.NoError(t, err)
	data, err := common.Marshal(converted)
	require.NoError(t, err)
	data, err = relaycommon.RemoveDisabledFields(data, info.ChannelOtherSettings, info.ChannelSetting.PassThroughBodyEnabled)
	require.NoError(t, err)
	return string(data), original
}

func TestClaudeRoleplayConvertedChat(t *testing.T) {
	const base = `{"model":"claude-opus-5-5","stream":true,"reasoning_effort":"max","max_tokens":16384,"messages":[{"role":"system","content":"讲故事。"},{"role":"user","content":"车站发生了什么？"}]}`
	for _, tc := range []struct{ name, path, value string }{
		{"control", "n", "1"},
		{"auto without tools", "tool_choice", `"auto"`},
		{"no tools", "tool_choice", `"none"`},
		{"parallel off without tools", "parallel_tool_calls", "false"},
		{"empty functions", "functions", "[]"},
		{"unset completion max", "max_completion_tokens", "0"},
		{"assistant prefill", "messages.-1", `{"role":"assistant","content":"站长说：" }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, err := sjson.SetRaw(base, tc.path, tc.value)
			require.NoError(t, err)
			body, original := convertedRoleplay(t, input)
			r := runClaudeRecovery(t, false, true, body, []string{claudeReply(true, "列车已经", ""), claudeReply(true, "已经进站了。", "end_turn")}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.Request = original })
			require.Len(t, r.requests, 2)
			require.Equal(t, "列车已经进站了。", r.text)
			require.Equal(t, 1, r.done)
			require.Equal(t, "recovered", r.info.ClaudeRecovery.Result)
			next := gjson.Get(r.requests[1], "messages").Array()
			require.Len(t, next, 3)
			want := "列车已经"
			if tc.name == "assistant prefill" {
				want = "站长说：" + want
			}
			require.Equal(t, want, next[1].Get("content").String())
			require.Equal(t, "user", next[2].Get("role").String())
		})
	}
}

func enableClaudeEndTurn(_ *relaycommon.RelayInfo, _ context.CancelFunc) {
	model_setting.GetClaudeSettings().RecoverIncompleteEndTurnEnabled = true
}

func TestClaudeRoleplayPrefillBlocks(t *testing.T) {
	body, err := sjson.SetRaw(conversation, "messages.-1", `{"role":"assistant","content":[{"type":"thinking","thinking":"history","signature":"signed"},{"type":"text","text":"站长说：","cache_control":{"type":"ephemeral"}}]}`)
	require.NoError(t, err)
	body, _ = sjson.SetRaw(body, "tool_choice", `{"type":"auto"}`)
	for _, stream := range []bool{true, false} {
		r := runClaudeRecovery(t, true, stream, body, []string{claudeReply(stream, "火车", ""), claudeReply(stream, "来了。", "end_turn")}, nil)
		require.Len(t, r.requests, 2)
		require.Equal(t, "火车来了。", r.text)
		turns := gjson.Get(r.requests[1], "messages").Array()
		require.Len(t, turns, 3)
		require.Equal(t, "signed", turns[1].Get("content.0.signature").String())
		require.Equal(t, "ephemeral", turns[1].Get("content.1.cache_control.type").String())
		require.Equal(t, "火车", turns[1].Get("content.2.text").String())
		require.NotContains(t, turns[2].Raw, "history")
		require.NotContains(t, turns[2].Raw, "signed")
	}
}

func TestClaudeDialogueEndings(t *testing.T) {
	for _, text := range []string{
		"她望着站台说：“如果明天还有去北方的火车，我就带你去看",
		"他连忙转过身去，朝着漫长的铁轨喊道：「我们昨天在这里见过的那个陌生人手里拿着",
		"He walked all the way back to the station because",
	} {
		require.True(t, looksInterruptedClaude(text), text)
	}
	for _, text := range []string{
		"她望着站台说：“晚安", "她望着站台说：“如果明天还有去北方的火车，我就出发。”",
		"她望着站台说：“如果明天还有去北方的火车，我就出发。",
		"她望着站台说：“如果明天还有去北方的火车，我就……", "晚风里的站台和一只安静的黑猫",
		"# 她望着站台说：“如果明天还有去北方的火车，我就出发", "~~~go\nlong example,\n~~~\n他慢慢地走出车站，然后",
	} {
		require.False(t, looksInterruptedClaude(text), text)
	}
}

func TestClaudeRoleplayStopAndRejection(t *testing.T) {
	const prefix = "她望着站台说：“如果明天还有去北方的火车，我就带你去看"
	body, _ := sjson.Set(conversation, "stop_sequences", []string{"下一位："})
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		first := claudeReply(stream, prefix, "end_turn")
		r := runClaudeRecovery(t, native, stream, body, []string{first, claudeReply(stream, "雪。”", "end_turn")}, enableClaudeEndTurn)
		require.Len(t, r.requests, 2)
		require.Equal(t, prefix+"雪。”", r.text)
		require.Equal(t, "incomplete_end_turn", r.info.ClaudeRecovery.Trigger)
		require.Equal(t, "下一位：", gjson.Get(r.requests[1], "stop_sequences.0").String())
		withStop := strings.Replace(first, `"stop_sequence":null`, `"stop_sequence":"下一位："`, 1)
		if !stream {
			withStop, _ = sjson.Set(first, "stop_sequence", "下一位：")
		}
		withRefusal := strings.Replace(first, `"stop_reason":"end_turn"`, `"stop_reason":"end_turn","stop_details":{"type":"refusal","message":"private"}`, 1)
		for _, tc := range []struct{ reply, skip string }{
			{withStop, "stop_sequence"},
			{claudeReply(stream, prefix, "stop_sequence"), "stop_sequence"},
			{claudeReply(stream, prefix, "refusal"), "upstream_refusal"},
			{claudeReply(stream, prefix, "content_filter"), "upstream_refusal"},
			{withRefusal, "upstream_refusal"},
			{claudeReply(stream, prefix, "model_context_window_exceeded"), "model_context_window_exceeded"},
			{claudeReply(stream, "", "end_turn"), "empty_with_stops"},
			{claudeReply(stream, "火车来了。", "end_turn"), "complete_end_turn"},
		} {
			r := runClaudeRecovery(t, native, stream, body, []string{tc.reply}, enableClaudeEndTurn)
			require.Len(t, r.requests, 1)
			require.Equal(t, tc.skip, r.info.ClaudeRecovery.SkipReason)
			require.Empty(t, r.info.ClaudeRecovery.Action)
			if tc.skip == "upstream_refusal" {
				require.True(t, r.info.PerformanceBusinessRejection)
				require.Equal(t, "rejected", r.info.ClaudeRecovery.Result)
				if !native {
					require.Equal(t, "content_filter", r.reason)
				}
			}
			if stream {
				require.Equal(t, 1, r.done)
			}
		}
	})
}

func TestClaudeRoleplayReportedUsageExceedsLimit(t *testing.T) {
	const prefix = "暮色落在空无一人的旧车站，"
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		limited := func(i *relaycommon.RelayInfo, cancel context.CancelFunc) {
			enableClaudeEndTurn(i, cancel)
			if native {
				i.Request = &dto.ClaudeRequest{MaxTokens: commonPointer(uint(8192))}
			} else {
				i.Request = &dto.GeneralOpenAIRequest{MaxTokens: commonPointer(uint(8192)), MaxCompletionTokens: commonPointer(uint(0))}
			}
		}
		for _, reason := range []string{"end_turn", "max_tokens"} {
			first := claudeReply(stream, prefix, reason)
			if stream {
				first = strings.Replace(first, `"output_tokens":8`, `"output_tokens":13927`, 1)
			} else {
				first, _ = sjson.Set(first, "usage.output_tokens", 13927)
			}
			r := runClaudeRecovery(t, native, stream, conversation, []string{first}, limited)
			require.Len(t, r.requests, 1)
			require.Equal(t, 8192, r.info.ClaudeRecovery.ClientMaxTokens)
			require.Equal(t, 8192, r.info.ClaudeRecovery.MaxTokens)
			require.Equal(t, 13927, r.info.ClaudeRecovery.FirstOutput)
			require.Equal(t, 13927, r.usage.CompletionTokens)
			require.Contains(t, []string{"budget_exhausted", "output_limit"}, r.info.ClaudeRecovery.SkipReason)
			// A gateway default is a per-call cap. Usage may exceed it on
			// compatible providers even when the reply ends in a half sentence.
			r = runClaudeRecovery(t, native, stream, conversation, []string{first, claudeReply(stream, "一盏灯亮了。", "end_turn")}, enableClaudeEndTurn)
			require.Len(t, r.requests, 2)
			require.EqualValues(t, 1024, gjson.Get(r.requests[1], "max_tokens").Int())
			require.Equal(t, reason, r.info.ClaudeRecovery.InitialFinishReason)
			require.Equal(t, "end_turn", r.info.ClaudeRecovery.FinishReason)
			require.Equal(t, 13927+r.info.ClaudeRecovery.ExtraOutput, r.usage.CompletionTokens)
			require.Equal(t, prefix+"一盏灯亮了。", r.text)
		}
	})
}

func TestClaudeDiagnosticsNeverStoreContent(t *testing.T) {
	body, _ := sjson.Set(conversation, "stop_sequences", []string{"private-stop"})
	for _, declared := range []bool{false, true} {
		if declared {
			body, _ = sjson.SetRaw(body, "tools", `[{"name":"private-tool"}]`)
		}
		eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
			r := runClaudeRecovery(t, native, stream, body, []string{claudeReply(stream, "private-response", "private-reason")}, nil)
			require.Len(t, r.requests, 1)
			other := model.NewLogOther()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			service.AppendRelayLogAdminInfo(c, r.info, other)
			raw := other.JSONString()
			require.False(t, gjson.Get(raw, "claude_recovery").Exists())
			diag := gjson.Get(raw, "admin_info.claude_recovery")
			require.Equal(t, "unknown", diag.Get("initial_finish_reason").String())
			require.Equal(t, "unknown", diag.Get("finish_reason").String())
			require.NotContains(t, raw, "private")
			require.NotContains(t, raw, "讲故事")
			if declared {
				require.Equal(t, "tools", diag.Get("skip_reason").String())
			}
		})
	}
}

func TestClaudeRoleplayFilterStreamError(t *testing.T) {
	for _, native := range []bool{true, false} {
		first := claudeReply(true, "站长走到了站台旁边，准备", "")
		blocked := claudeEvents(`{"type":"error","error":{"type":"api_error","code":"content_filter","message":"private-filter-detail"}}`)
		r := runClaudeRecovery(t, native, true, conversation, []string{first + blocked}, enableClaudeEndTurn)
		require.Len(t, r.requests, 1)
		require.True(t, r.info.PerformanceBusinessRejection)
		require.Equal(t, "upstream_refusal", r.info.ClaudeRecovery.SkipReason)
		require.Equal(t, "rejected", r.info.ClaudeRecovery.Result)
		require.True(t, r.info.StreamStatus.ResponseFailed())
		require.Contains(t, r.wire, "content_filter")
		require.NotContains(t, r.wire, "private-filter-detail")
		require.Zero(t, r.done)
	}
}

func TestClaudeRoleplayRefusalOnContinuation(t *testing.T) {
	eachClaudeFormat(t, func(t *testing.T, native, stream bool) {
		r := runClaudeRecovery(t, native, stream, conversation, []string{
			claudeReply(stream, "天刚亮，", ""), claudeReply(stream, "", "content_filter"),
		}, nil)
		require.Len(t, r.requests, 2)
		require.True(t, r.info.PerformanceBusinessRejection)
		require.Equal(t, "rejected", r.info.ClaudeRecovery.Result)
		require.Equal(t, "missing", r.info.ClaudeRecovery.InitialFinishReason)
		require.Equal(t, 4, r.info.ClaudeRecovery.FirstVisibleChars)
		require.Equal(t, "content_filter", r.info.ClaudeRecovery.FinishReason)
		require.Equal(t, "content_filter", r.reason)
	})
}
