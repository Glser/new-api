package plugins_test

import (
	"testing"

	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanvasPluginQuoteSubmitPollWorkflow(t *testing.T) {
	source, err := plugins.Source("canvas")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().RegisterFactory(source, pluginruntime.Options{Key: "canvas"})
	require.NoError(t, err)

	ctx := map[string]any{
		"model":         "seedance-2.5",
		"upstreamModel": "sd2.5-qd",
		"requestBody": map[string]any{
			"model":   "seedance-2.5",
			"prompt":  "A forest at sunrise",
			"seconds": 4,
			"metadata": map[string]any{
				"params": map[string]any{"resolution": "720p", "aspectRatio": "16:9"},
			},
		},
		"baseUrl":      "https://canvas.example/api/v1/prot",
		"apiKey":       "fixture-key",
		"publicTaskId": "task_public",
	}

	quoteRequest, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
	require.NoError(t, err)
	quote := decodePluginValue(t, quoteRequest)
	assert.Equal(t, "https://canvas.example/api/v1/prot/quotes", quote["url"])
	assert.Equal(t, "text_to_video", quote["action"])
	assert.Equal(t, "sd2.5-qd", quote["rewriteModel"])

	parsedQuote, err := plugin.Engine.Call(t.Context(), "parseSubmitResponse", ctx, map[string]any{
		"statusCode": 200,
		"body": map[string]any{
			"code": "OK",
			"data": map[string]any{
				"id": "quote_1", "modelId": "sd2.5-qd", "expiresAt": "2099-01-01T00:00:00Z",
			},
		},
	})
	require.NoError(t, err)
	workflow := decodePluginValue(t, parsedQuote)
	assert.Equal(t, "task_public", workflow["taskId"])
	state := workflow["state"].(map[string]any)
	assert.Equal(t, "quote_1", state["quoteId"])
	assert.Equal(t, "task_public", state["requestId"])

	generateRequest, err := plugin.Engine.Call(t.Context(), "buildQueryRequest", map[string]any{
		"baseUrl": "https://canvas.example/api/v1/prot", "apiKey": "fixture-key", "state": state,
	})
	require.NoError(t, err)
	generate := decodePluginValue(t, generateRequest)
	assert.Equal(t, "https://canvas.example/api/v1/prot/generate", generate["url"])
	body := generate["body"].(map[string]any)
	assert.Equal(t, "quote_1", body["quoteId"])
	assert.Equal(t, "task_public", body["requestId"])

	polled, err := plugin.Engine.Call(t.Context(), "parseTaskResult", map[string]any{
		"state": state,
	}, map[string]any{
		"code": "OK",
		"data": map[string]any{
			"id": "canvas_task_1", "modelId": "sd2.5-qd", "status": "success",
			"billingStatus": "captured", "ingestStatus": "ready",
			"params":  map[string]any{"duration": 4},
			"outputs": []any{map[string]any{"kind": "video", "ingestStatus": "ready", "assetId": "asset_video_1"}},
		},
	}, map[string]any{"status": 200})
	require.NoError(t, err)
	result := decodePluginValue(t, polled)
	assert.Equal(t, "SUCCESS", result["status"])
	assert.Equal(t, "100%", result["progress"])

	contentRequest, err := plugin.Engine.Call(t.Context(), "buildContentRequest", map[string]any{
		"baseUrl": "https://canvas.example/api/v1/prot", "apiKey": "fixture-key", "artifactKey": "video",
		"data": map[string]any{"code": "OK", "data": map[string]any{
			"id": "canvas_task_1", "status": "success", "billingStatus": "captured", "ingestStatus": "ready",
			"outputs": []any{map[string]any{"kind": "video", "ingestStatus": "ready", "assetId": "asset_video_1"}},
		}},
		"clientRequest": map[string]any{"method": "GET"},
	})
	require.NoError(t, err)
	content := decodePluginValue(t, contentRequest)
	assert.Equal(t, "https://canvas.example/api/v1/prot/assets/asset_video_1/content", content["url"])
}
