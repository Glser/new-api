package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// groupIQManxueTestFrom builds the adapter's test type from JSON shaped like
// the service's answer to a poll.
func groupIQManxueTestFrom(t *testing.T, body string) *groupIQManxueTest {
	t.Helper()
	test := &groupIQManxueTest{}
	require.NoError(t, json.Unmarshal([]byte(body), test))
	return test
}

// The classification is the score: normal reads as 100, degraded as 50, and
// an unknown classification is a finished check with no score.
func TestGroupIQManxueResultReadsTheClassification(t *testing.T) {
	normal := groupIQManxueResult(groupIQManxueTestFrom(t, `{"id":"t1","benchmark":"pelican","status":"succeeded","phase":"complete",
		"assessment":{"quality":"normal","label":"正常","reason":"分类结果为正常"},
		"result":{"duration_ms":87218,"input_tokens":113,"output_tokens":4073}}`))
	assert.True(t, normal.HasScore)
	assert.Equal(t, 100, normal.Score)
	assert.Equal(t, 1, normal.Planned)
	assert.Equal(t, 1, normal.OK)
	assert.False(t, normal.AllFailed)
	assert.Equal(t, 4186, normal.Tokens)
	assert.Equal(t, int64(87218), normal.LatencyMs)
	assert.Equal(t, "t1", normal.ProviderRecordID)
	assert.Equal(t, "分类结果为正常", normal.ErrorMessage)

	degraded := groupIQManxueResult(groupIQManxueTestFrom(t, `{"id":"t2","benchmark":"pelican","status":"succeeded","phase":"complete",
		"assessment":{"quality":"degraded","label":"疑似降智","reason":"分类结果为疑似降智"}}`))
	assert.True(t, degraded.HasScore)
	assert.Equal(t, 50, degraded.Score)

	unknown := groupIQManxueResult(groupIQManxueTestFrom(t, `{"id":"t3","benchmark":"pelican","status":"succeeded","phase":"complete",
		"assessment":{"quality":"unknown","label":"无法判定","reason":"未能判定"}}`))
	assert.False(t, unknown.HasScore, "an unclassifiable work is not a score")
	assert.Zero(t, unknown.Score)
}

// A failed test carries the service's error text, which names the upstream's
// refusal and holds no gateway credential.
func TestGroupIQManxueFailedTestKeepsTheErrorText(t *testing.T) {
	failed := groupIQManxueResult(groupIQManxueTestFrom(t, `{"id":"t4","benchmark":"pelican","status":"failed","phase":"complete",
		"error":"API Key 验证失败，请检查密钥是否正确或已失效"}`))
	assert.True(t, failed.AllFailed)
	assert.Zero(t, failed.Score)
	assert.Equal(t, "API Key 验证失败，请检查密钥是否正确或已失效", failed.ErrorMessage)
	assert.Equal(t, "MANXUE_FAILED", failed.ProviderErrorCode)
}

// A test with neither a final status nor a complete phase is still running,
// so no result is read from it.
func TestGroupIQManxueRunningTestHasNoResult(t *testing.T) {
	for _, body := range []string{
		`{"id":"t5","benchmark":"pelican","status":"running","phase":"generating"}`,
		`{"id":"t6","benchmark":"pelican","status":"running","phase":"classifying"}`,
	} {
		test := groupIQManxueTestFrom(t, body)
		assert.NotEqual(t, "complete", test.Phase)
		assert.NotEqual(t, "succeeded", test.Status)
		assert.NotEqual(t, "failed", test.Status)
	}
}

func TestGroupIQManxueArchivesOnlyBoundedSuccessfulArtwork(t *testing.T) {
	test := groupIQManxueTestFrom(t, `{"status":"succeeded","assessment":{"quality":"unknown"},"result":{"html":" <svg/> "}}`)
	assert.Equal(t, "<svg/>", groupIQManxueResult(test).PelicanHTML)
	test.Status = "failed"
	assert.Empty(t, groupIQManxueResult(test).PelicanHTML)
	test.Status = "succeeded"
	test.Assess.Quality = "normal"
	test.Result.HTML = strings.Repeat("x", (1<<20)+1)
	result := groupIQManxueResult(test)
	assert.Empty(t, result.PelicanHTML)
	assert.Equal(t, 100, result.Score)
}
