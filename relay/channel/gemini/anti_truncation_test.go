package gemini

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
)

const testGroup = "Gemini【角色扮演】"
const textBody = `{"contents":[{"role":"user","parts":[{"text":"今晚呢？"}]}],"systemInstruction":{"parts":[{"text":"测试"}]},"generationConfig":{"stopSequences":["用户：","END"]}}`

func answer(text, reason string) string {
	stop := ""
	if reason != "" {
		stop = fmt.Sprintf(`,"finishReason":%q`, reason)
	}
	return fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":%q}]}%s}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"thoughtsTokenCount":2,"cachedContentTokenCount":3,"totalTokenCount":17},"modelVersion":"gemini-test"}`, text, stop)
}

func events(frames ...string) string {
	return "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
}

type callResult struct {
	info                        *relaycommon.RelayInfo
	usage                       *dto.Usage
	requests                    []string
	text, thought, finish, wire string
	done                        int
}

type testReservation struct {
	relaycommon.BillingSettler
	deny bool
	held int
}

func (r *testReservation) GetPreConsumedQuota() int { return r.held }
func (r *testReservation) ReserveBeforeSubmit(target int) error {
	if r.deny {
		return errors.New("quota")
	}
	r.held = target
	return nil
}

// Exercise the actual Gemini adaptor and a replayable post-override request,
// with an isolated loopback server in place of the production upstream.
func runRecovery(t *testing.T, native, stream bool, body string, replies []string, setup func(*relaycommon.RelayInfo, context.CancelFunc)) callResult {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	prev, timeout := model_setting.GetGeminiSettings().AntiTruncationGroups, constant.StreamingTimeout
	model_setting.GetGeminiSettings().AntiTruncationGroups = []string{testGroup}
	constant.StreamingTimeout = 5
	defer func() {
		model_setting.GetGeminiSettings().AntiTruncationGroups = prev
		constant.StreamingTimeout = timeout
	}()
	requests := make(chan string, 5)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		i := len(requests)
		requests <- string(data)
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
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Request = httptest.NewRequestWithContext(ctx, "POST", "/v1/chat/completions", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{
		UsingGroup: testGroup, TokenGroup: "auto", RelayFormat: types.RelayFormatOpenAI,
		RelayMode: relayconstant.RelayModeChatCompletions, IsStream: stream, ShouldIncludeUsage: true,
		StartTime: time.Now(), OriginModelName: "gemini-test",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeGemini, ChannelBaseUrl: srv.URL, UpstreamModelName: "gemini-test", ApiKey: "mock",
		},
	}
	if native {
		info.RelayFormat = types.RelayFormatGemini
		info.RelayMode = relayconstant.RelayModeGemini
	}
	info.PriceData.QuotaToPreConsume = 30
	info.Billing = &testReservation{held: 30}
	reqBody, closer, err := relaycommon.NewOutboundJSONBody([]byte(body))
	require.NoError(t, err)
	defer closer.Close()
	ad := &Adaptor{}
	up, err := ad.DoRequest(c, info, reqBody)
	require.NoError(t, err)
	if setup != nil {
		setup(info, cancel)
	}
	usage, apiErr := ad.DoResponse(c, up.(*http.Response), info)
	require.Nil(t, apiErr)
	r := callResult{wire: w.Body.String(), info: info, usage: usage.(*dto.Usage)}
	for len(requests) > 0 {
		r.requests = append(r.requests, <-requests)
	}
	for line := range strings.SplitSeq(r.wire, "\n") {
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" {
			continue
		}
		if raw == "[DONE]" {
			r.done++
			continue
		}
		require.True(t, gjson.Valid(raw), raw)
		if native {
			for _, p := range gjson.Get(raw, "candidates.0.content.parts").Array() {
				if !p.Get("thought").Bool() {
					r.text += p.Get("text").String()
				}
			}
			r.finish += gjson.Get(raw, "candidates.0.finishReason").String()
		} else {
			r.text += gjson.Get(raw, "choices.0.delta.content").String() + gjson.Get(raw, "choices.0.message.content").String()
			r.thought += gjson.Get(raw, "choices.0.delta.reasoning_content").String()
			r.finish += gjson.Get(raw, "choices.0.finish_reason").String()
		}
	}
	return r
}

func TestRecoveryStopAndGroupIsolation(t *testing.T) {
	for _, native := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			raw := answer("晚安。用户：不要输出END", "STOP")
			if stream {
				raw = events(answer("晚安。用", ""), answer("户", ""), answer("：不要输出END", "STOP"))
			}
			r := runRecovery(t, native, stream, textBody, []string{raw}, nil)
			require.Equal(t, "晚安。", r.text)
			require.NotContains(t, r.wire, "不要输出")
			require.Len(t, r.requests, 1)
			require.True(t, r.info.GeminiRecovery.LocalStop)
			require.Equal(t, 7, r.usage.CompletionTokens)
			if native {
				require.Equal(t, "STOP", r.finish)
			} else {
				require.Equal(t, "stop", r.finish)
			}
			if stream && !native {
				require.Equal(t, 1, r.done)
			}
		}
	}
	r := runRecovery(t, false, false, textBody, []string{answer("晚安END原文", "STOP")}, func(info *relaycommon.RelayInfo, _ context.CancelFunc) {
		info.UsingGroup = "default"
		info.TokenGroup = testGroup
	})
	require.Nil(t, r.info.GeminiRecovery)
	require.Equal(t, "晚安END原文", r.text)
}

func TestRecoverySSESeamsAndUsage(t *testing.T) {
	for _, native := range []bool{false, true} {
		r := runRecovery(t, native, true, textBody, []string{
			events(answer("等你回家", ""), answer("，喝点热茶", "")),
			events(answer("热", ""), answer("茶吧。用", ""), answer("户：后面的不能发", "STOP")),
		}, nil)
		require.Len(t, r.requests, 2)
		second := r.requests[1]
		require.Equal(t, "等你回家，喝点热茶", gjson.Get(second, "contents.1.parts.0.text").String())
		require.Equal(t, "user", gjson.Get(second, "contents.2.role").String())
		require.Equal(t, "测试", gjson.Get(second, "systemInstruction.parts.0.text").String())
		require.Equal(t, "等你回家，喝点热茶吧。", r.text)
		require.NotContains(t, r.wire, "后面的")
		require.Equal(t, 20, r.usage.PromptTokens)
		require.Equal(t, 14, r.usage.CompletionTokens)
		require.Equal(t, 34, r.usage.TotalTokens)
		require.Equal(t, 6, r.usage.PromptTokensDetails.CachedTokens)
		require.Equal(t, 4, r.usage.CompletionTokenDetails.ReasoningTokens)
		require.Equal(t, 20, r.usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
		require.Equal(t, 60, r.info.Billing.GetPreConsumedQuota())
		require.Equal(t, "recovered", r.info.GeminiRecovery.Result)
		if !native {
			require.Equal(t, 1, r.done)
			require.Equal(t, "stop", r.finish)
			require.Equal(t, 1, strings.Count(r.wire, `"usage":{`))
		} else {
			require.Equal(t, "STOP", r.finish)
		}
	}
}

func TestRecoveryNativeToken(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, native := range []bool{false, true} {
			first := strings.Replace(answer("上半句", "CONTINUATION"), `"finishReason"`, `"continuationToken":"opaque-test","finishReason"`, 1)
			last := answer("下半句", "STOP")
			if stream {
				first = events(first)
				last = events(last)
			}
			r := runRecovery(t, native, stream, textBody, []string{first, last}, nil)
			require.Len(t, r.requests, 2)
			require.Equal(t, "opaque-test", gjson.Get(r.requests[1], "continuationToken").String())
			require.Equal(t, int64(1), gjson.Get(r.requests[1], "contents.#").Int())
			require.Equal(t, "上半句下半句", r.text)
			require.NotContains(t, r.wire, "opaque-test")
			require.Equal(t, "native", r.info.GeminiRecovery.Action)
			require.Equal(t, 34, r.usage.TotalTokens)
		}
	}
}

func TestRecoveryMixedThoughtAndText(t *testing.T) {
	raw := strings.Replace(answer("可见正文", "STOP"), `"parts":[`, `"parts":[{"thought":true,"text":"模拟推理"},`, 1)
	r := runRecovery(t, false, true, textBody, []string{events(raw)}, nil)
	require.Equal(t, "可见正文", r.text)
	require.Equal(t, "模拟推理", r.thought)
	require.Equal(t, "stop", r.finish)
	require.Equal(t, 1, r.done)
}

func TestRecoveryBoundedFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  string
		second string
		calls  int
		want   string
	}{
		{"empty", `{"candidates":[]}`, answer("来了", "STOP"), 2, "来了"},
		{"thought only", strings.Replace(answer("mock", "STOP"), `"text":"mock"`, `"thought":true,"text":"mock"`, 1), answer("来了", "STOP"), 2, "来了"},
		{"missing terminal", answer("晚安，朋友", ""), answer("朋友。", "STOP"), 2, "晚安，朋友。"},
		{"once", answer("晚安", ""), answer("呀", ""), 2, "晚安呀"},
		{"reject", answer("", "SAFETY"), "", 1, ""},
		{"error", answer("晚安", ""), "503", 2, "晚安"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{true, false} {
				a, b := tc.first, tc.second
				if stream {
					a = events(a)
					if b != "503" {
						b = events(b)
					}
				}
				r := runRecovery(t, false, stream, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, []string{a, b}, nil)
				require.Len(t, r.requests, tc.calls)
				require.Equal(t, tc.want, r.text)
				if !stream && (tc.name == "error" || tc.name == "once") {
					require.Equal(t, "length", r.finish)
				}
				if stream && (tc.name == "error" || tc.name == "once") {
					require.Zero(t, r.done)
					require.True(t, r.info.StreamStatus.ResponseFailed())
					require.Contains(t, r.wire, "incomplete_response")
					require.Empty(t, r.finish)
				}
			}
		})
	}
}

func TestRecoveryLimitsAndRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reply, body string
		configure         func(*relaycommon.RelayInfo, context.CancelFunc)
	}{
		{"tools", answer("hi", ""), `{"contents":[],"tools":[{"googleSearch":{}}]}`, nil},
		{"tool response", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"fn","args":{}}}]}}]}`, textBody, nil},
		{"structured", answer("hi", ""), `{"contents":[],"generationConfig":{"responseMimeType":"application/json"}}`, nil},
		{"multi", answer("hi", ""), `{"contents":[],"generationConfig":{"candidateCount":2}}`, nil},
		{"blocked", `{"promptFeedback":{"blockReason":"SAFETY"}}`, textBody, nil},
		{"user limit", answer("hi", "MAX_TOKENS"), `{"contents":[],"generationConfig":{"maxOutputTokens":7}}`, nil},
		{"no remaining output", answer("hi", ""), `{"contents":[],"generationConfig":{"maxOutputTokens":6}}`, nil},
		{"insufficient balance", answer("hi", ""), textBody, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.Billing.(*testReservation).deny = true }},
		{"client gone", answer("hi", ""), textBody, func(_ *relaycommon.RelayInfo, cancel context.CancelFunc) { cancel() }},
		{"already retried", answer("hi", ""), textBody, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.RetryIndex = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, s := range []bool{true, false} {
				raw := tc.reply
				if s {
					raw = events(raw)
				}
				res := runRecovery(t, false, s, tc.body, []string{raw}, tc.configure)
				require.Len(t, res.requests, 1)
				if tc.name == "user limit" {
					require.Equal(t, "length", res.finish)
				}
				if tc.name == "blocked" {
					require.True(t, res.info.PerformanceBusinessRejection)
				}
			}
		})
	}
}

func TestRecoveryStreamErrorAndStopAtSeam(t *testing.T) {
	const busy = `{"error":{"code":503,"message":"provider internal details"}}`
	r := runRecovery(t, false, true, textBody, []string{events(answer("这里等你。用", ""), busy), events(answer("户：不该出现", "STOP"))}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, "这里等你。", r.text)
	require.Equal(t, "stop", r.finish)
	require.NotContains(t, r.wire, "provider internal details")
	require.Equal(t, "stream_error", r.info.GeminiRecovery.Trigger)
	r = runRecovery(t, false, true, textBody, []string{events(answer("等你。", ""), `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED"}}`)}, nil)
	require.Len(t, r.requests, 1)
	require.True(t, r.info.StreamStatus.ResponseFailed())
	require.Empty(t, r.finish)
}

func TestRecoveryBudgetAndReplay(t *testing.T) {
	body := strings.Replace(textBody, `"stopSequences"`, `"maxOutputTokens":64,"stopSequences"`, 1)
	r := runRecovery(t, false, false, body, []string{answer("等你", ""), answer("。", "STOP")}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, int64(57), gjson.Get(r.requests[1], "generationConfig.maxOutputTokens").Int())
	require.Equal(t, "等你。", r.text)
	r = runRecovery(t, true, true, textBody, []string{"", events(answer("再见", "STOP"))}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, r.requests[0], r.requests[1])
	require.Equal(t, 17, r.usage.TotalTokens)
}

func TestRecoveryStopSuffix(t *testing.T) {
	for _, input := range []string{"甲方：晚安。用户：你好", "甲方：晚安。用", "用户：", "晚安。用晚安。END被截断"} {
		stops := []string{"用户：", "END"}
		want, _, _ := stopAt(input, stops, true)
		for n := range input {
			a, tail, hit := stopAt(input[:n], stops, false)
			if !hit {
				b, _, _ := stopAt(tail+input[n:], stops, true)
				a += b
			}
			require.Equal(t, want, a)
		}
	}
}

func TestRecoveryNoSyntheticSuccessOnEmptyRetry(t *testing.T) {
	for _, native := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			raw := answer("", "STOP")
			if stream {
				raw = events(raw)
			}
			r := runRecovery(t, native, stream, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, []string{raw, raw}, nil)
			require.Len(t, r.requests, 2)
			require.Contains(t, r.wire, `"error"`)
			require.Empty(t, r.finish)
			require.Zero(t, r.done)
			require.Equal(t, 34, r.usage.TotalTokens)
		}
	}
}

func TestRecoveryUsesOnlyLatestCheckpoint(t *testing.T) {
	checkpoint := strings.Replace(answer("窗前", ""), `"content":`, `"continuationToken":"checkpoint","content":`, 1)
	r := runRecovery(t, false, true, textBody, []string{events(checkpoint), events(answer("晚安", "STOP"))}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, "native", r.info.GeminiRecovery.Action)
	require.Equal(t, "窗前晚安", r.text)
	require.NotContains(t, r.wire, "checkpoint")
	r = runRecovery(t, false, true, textBody, []string{events(checkpoint, answer("月色", "")), events(answer("真好", "STOP"))}, nil)
	require.Equal(t, "context", r.info.GeminiRecovery.Action)
	require.Equal(t, "窗前月色真好", r.text)
	require.NotContains(t, r.requests[1], "checkpoint")
}

func TestRecoveryUnspecifiedMaxUsesSingleContinuation(t *testing.T) {
	first := strings.Replace(answer("上半", "MAX_TOKENS"), `"finishReason"`, `"continuationToken":"marker","finishReason"`, 1)
	r := runRecovery(t, false, false, textBody, []string{first, answer("下半", "MAX_TOKENS")}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, "length", r.finish)
	require.Equal(t, "上半下半", r.text)
	require.Equal(t, int64(7+continuationBudget), gjson.Get(r.requests[1], "generationConfig.maxOutputTokens").Int())
	require.Equal(t, "partial", r.info.GeminiRecovery.Result)
	r = runRecovery(t, false, true, textBody, []string{events(first), "503"}, nil)
	require.Equal(t, "上半", r.text)
	require.Equal(t, "length", r.finish)
	require.Equal(t, 1, r.done)
	require.Equal(t, string(relaycommon.ResponseOutcomeIncomplete), r.info.StreamStatus.ResponseOutcome())
}
