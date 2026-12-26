package gemini

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relay/channel/internal/textrecovery"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const plainPrompt = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`

func TestRecoveryErrorOnlyContinuationCost(t *testing.T) {
	first := events(`{"candidates":[{"content":{"parts":[{"text":"开头"}]}}],"usageMetadata":{"promptTokenCount":10000,"candidatesTokenCount":7,"totalTokenCount":10007}}`)
	for _, tc := range []struct{ name, reply string }{
		{"http503", "503"},
		{"stream503", events(`{"error":{"code":503}}`)},
		{"stream429", events(`{"error":{"code":429}}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runRecovery(t, false, true, plainPrompt, []string{first, tc.reply}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.SetEstimatePromptTokens(10000) })
			require.Len(t, r.requests, 2)
			require.True(t, r.info.StreamStatus.ResponseFailed())
			canonical, ok := r.usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			require.Equal(t, 10000, canonical.PromptTokens, "no generated content or usage was reported by the second call")
			require.Zero(t, r.info.GeminiRecovery.ExtraInput)
		})
	}
}

func TestRecoveryNoProgressAfterDedup(t *testing.T) {
	r := runRecovery(t, false, true, plainPrompt, []string{events(answer("第一句没有写完", "")), events(answer("没有写完", "STOP"))}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, "第一句没有写完", r.text)
	require.NotEqual(t, "recovered", r.info.GeminiRecovery.Result)
	require.NotEqual(t, "stop", r.finish)
}

func TestRecoveryUnexpectedEmptyRetryWithStops(t *testing.T) {
	r := runRecovery(t, false, true, textBody, []string{events(`{"candidates":[]}`), events(answer("", "STOP"))}, nil)
	require.Len(t, r.requests, 2)
	require.Empty(t, r.text)
	require.NotEqual(t, "recovered", r.info.GeminiRecovery.Result)
	require.NotEqual(t, "stop", r.finish)
}

func TestRecoveryEmptyWhenQuotaDenied(t *testing.T) {
	for _, native := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			reply := answer("", "STOP")
			if stream {
				reply = events(reply)
			}
			r := runRecovery(t, native, stream, plainPrompt, []string{reply}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) { i.Billing.(*testReservation).deny = true })
			require.Len(t, r.requests, 1)
			require.Equal(t, "quota_denied", r.info.GeminiRecovery.Result)
			require.Contains(t, r.wire, "insufficient_user_quota")
			require.Empty(t, r.finish)
			require.Zero(t, r.done)
		}
	}
}

func TestRecoveryFixedPriceReservation(t *testing.T) {
	r := runRecovery(t, false, false, plainPrompt, []string{answer("前面", ""), answer("后面", "STOP")}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) {
		i.PriceData.UsePrice = true
	})
	require.Equal(t, "前面后面", r.text)
	require.Equal(t, 30, r.info.Billing.GetPreConsumedQuota())
}

func TestRecoveryBillingWithPartialUsage(t *testing.T) {
	for _, metadata := range []string{
		`{"promptTokenCount":10,"totalTokenCount":17}`,
		`{"promptTokenCount":10,"thoughtsTokenCount":2,"totalTokenCount":17}`,
		`{"candidatesTokenCount":5,"thoughtsTokenCount":2,"totalTokenCount":17}`,
		`{"thoughtsTokenCount":2,"totalTokenCount":17}`,
	} {
		first := `{"candidates":[{"content":{"parts":[{"text":"前半句"}]}}],"usageMetadata":` + metadata + `}`
		r := runRecovery(t, false, false, plainPrompt, []string{first, answer("后半句", "STOP")}, func(i *relaycommon.RelayInfo, _ context.CancelFunc) {
			i.SetEstimatePromptTokens(10)
		})
		require.Len(t, r.requests, 2)
		u, ok := r.usage.BillingUsage.CanonicalUsage()
		require.True(t, ok)
		require.Equal(t, 34, u.TotalTokens)
		require.Equal(t, 20, u.PromptTokens)
		require.Equal(t, 14, u.CompletionTokens)
		require.Equal(t, 7, r.info.GeminiRecovery.Calls[0].CompletionTokens)
	}
}

func TestRecoveryNativeStreamCombinesSnapshots(t *testing.T) {
	r := runRecovery(t, true, true, plainPrompt, []string{
		events(answer("上半句", "")),
		events(`{"usageMetadata":{"promptTokenCount":12,"totalTokenCount":12}}`,
			`{"candidates":[{"content":{"parts":[{"text":"半句补完"}]},"finishReason":"STOP"}],"usageMetadata":{"candidatesTokenCount":3,"totalTokenCount":15}}`),
	}, nil)
	require.Equal(t, "上半句补完", r.text)
	require.Equal(t, 32, r.usage.TotalTokens)
	lines := strings.Split(strings.TrimSpace(r.wire), "\n")
	last := strings.TrimPrefix(lines[len(lines)-1], "data: ")
	require.Equal(t, int64(22), gjson.Get(last, "usageMetadata.promptTokenCount").Int())
	require.Equal(t, int64(32), gjson.Get(last, "usageMetadata.totalTokenCount").Int())
}

func TestRecoveryLatestNativeCheckpoint(t *testing.T) {
	first := strings.Replace(answer("第一段", "CONTINUATION"), `"finishReason"`, `"continuationToken":"one","finishReason"`, 1)
	second := strings.Replace(answer("", "CONTINUATION"), `"finishReason"`, `"continuationToken":"two","finishReason"`, 1)
	r := runRecovery(t, true, false, plainPrompt, []string{first, second}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, "第一段", r.text)
	require.Equal(t, "two", gjson.Get(r.wire, "candidates.0.continuationToken").String())
}

func TestRecoveryClientContinuationTokenPassThrough(t *testing.T) {
	const body = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"continuation_token":"client-token"}`
	r := runRecovery(t, true, false, body, []string{answer("第一段", "CONTINUATION"), answer("第二段", "STOP")}, nil)
	require.Len(t, r.requests, 1, "raw request body already contains a client continuation token")
}

func TestRecoveryNoIntermediateFinishReason(t *testing.T) {
	r := runRecovery(t, false, true, plainPrompt, []string{events(answer("开始", "FINISH_REASON_UNSPECIFIED"), answer("结束", "STOP"))}, nil)
	require.Equal(t, "开始结束", r.text)
	require.Equal(t, "stop", r.finish)
}

func TestRecoveryPreserveThoughtAtStartOfContinuation(t *testing.T) {
	thought := strings.Replace(answer("续写推理", ""), `"text":`, `"thought":true,"text":`, 1)
	r := runRecovery(t, false, true, plainPrompt, []string{events(answer("第一段", "")), events(thought, answer("第二段", "STOP"))}, nil)
	require.Equal(t, "第一段第二段", r.text)
	require.Equal(t, "续写推理", r.thought)
}

func TestRecoveryOptionalIncompleteStop(t *testing.T) {
	settings := model_setting.GetGeminiSettings()
	old := settings.RecoverIncompleteStopEnabled
	t.Cleanup(func() { settings.RecoverIncompleteStopEnabled = old })
	const partial = "她轻轻推开房门，看着眼前的你，缓缓地"
	const end = "笑了。"
	const exhausted = `{"contents":[],"generationConfig":{"maxOutputTokens":7}}`
	for _, native := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			reply := func(text string) string {
				raw := answer(text, "STOP")
				if stream {
					return events(raw)
				}
				return raw
			}
			settings.RecoverIncompleteStopEnabled = false
			r := runRecovery(t, native, stream, plainPrompt, []string{reply(partial)}, nil)
			require.Len(t, r.requests, 1)
			require.Equal(t, partial, r.text)
			settings.RecoverIncompleteStopEnabled = true
			r = runRecovery(t, native, stream, plainPrompt, []string{reply(partial), reply(end)}, nil)
			require.Len(t, r.requests, 2)
			require.Equal(t, partial+end, r.text)
			require.Equal(t, "incomplete_stop", r.info.GeminiRecovery.Trigger)
			require.Equal(t, "recovered", r.info.GeminiRecovery.Result)
			require.Contains(t, gjson.Get(r.requests[1], "contents.2.parts.0.text").String(), "角色")
			require.Equal(t, "stop", strings.ToLower(r.finish))
			for _, tc := range []struct{ body, response string }{
				{textBody, partial}, {exhausted, partial}, {plainPrompt, partial + end},
				{plainPrompt, "你好"}, {plainPrompt, "这里是一个没有标点的正常标题"},
			} {
				r = runRecovery(t, native, stream, tc.body, []string{reply(tc.response)}, nil)
				require.Len(t, r.requests, 1)
				require.Equal(t, tc.response, r.text)
				require.Equal(t, "stop", strings.ToLower(r.finish))
			}
			r = runRecovery(t, native, stream, plainPrompt, []string{reply(partial), "503"}, nil)
			require.Equal(t, partial, r.text)
			require.Equal(t, "stop", strings.ToLower(r.finish))
			require.Equal(t, "failed", r.info.GeminiRecovery.Result)
		}
	}
}

func TestRecoveryLongOverlapAndIntentionalRepetition(t *testing.T) {
	repeated := strings.Repeat("风吹过山间，远处的灯火逐渐亮起。", 40)
	for _, tc := range []struct{ previous, next, expected string }{
		{"窗外，" + repeated, repeated + "后文", "后文"},
		{"她笑了哈哈", "哈哈。", "哈哈。"},
		{"等等……", "……然后", "……然后"},
		{"the", "hero", "hero"},
		{"the road", "roadside", "roadside"},
		{"the long road", "long road ahead", " ahead"},
	} {
		result, wait := textrecovery.TrimRepeatedPrefix(tc.previous, tc.next, true)
		require.False(t, wait)
		require.Equal(t, tc.expected, result)
	}
	r := runRecovery(t, false, true, plainPrompt, []string{
		events(answer("窗外，"+repeated, "")),
		events(answer(repeated[:600], ""), answer(repeated[600:]+"后文", "STOP")),
	}, nil)
	require.Equal(t, "窗外，"+repeated+"后文", r.text)
	require.Equal(t, "stop", r.finish)
}

func TestRecoveryPassThroughBudgetAndStop(t *testing.T) {
	const body = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generation_config":{"max_output_tokens":40,"stop_sequences":["END"]}}`
	r := runRecovery(t, true, false, body, []string{answer("Hello", ""), answer(" worldENDextra", "STOP")}, nil)
	require.Len(t, r.requests, 2)
	require.Equal(t, int64(33), gjson.Get(r.requests[1], "generation_config.max_output_tokens").Int())
	require.False(t, gjson.Get(r.requests[1], "generationConfig").Exists())
	require.Equal(t, "Hello world", r.text)
}
