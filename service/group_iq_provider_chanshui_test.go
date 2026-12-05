package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupIQChanshuiMedian(t *testing.T) {
	cases := map[string]struct {
		values []int
		want   int
	}{
		"nothing":        {nil, 0},
		"one":            {[]int{7}, 7},
		"odd count":      {[]int{900, 100, 500}, 500},
		"even count":     {[]int{100, 900, 500, 300}, 400},
		"unsorted input": {[]int{30, 10, 20}, 20},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, item.want, groupIQChanshuiMedian(item.values))
		})
	}
}

// groupIQChanshuiResultFrom builds the adapter's report type from JSON shaped
// like the service's answer to a poll.
func groupIQChanshuiResultFrom(t *testing.T, body string) *groupIQChanshuiReport {
	t.Helper()
	report := &groupIQChanshuiReport{}
	require.NoError(t, json.Unmarshal([]byte(body), report))
	return report
}

// The reasoning paper is graded per question out of 10 or 12 points. A
// question worth at least half its points counts as answered correctly, and a
// question the model never answered is an error.
func TestGroupIQChanshuiResultReadsAPaper(t *testing.T) {
	report := groupIQChanshuiResultFrom(t, `{"status":"done","verdict":{"total":{"score":82},"iq":{"score":82,"per_question":[
		{"id":"Q1","max":10,"earned":10,"ms":12000,"metrics":{"Status":200,"ThinkingTokens":900,"InputTokens":400,"OutputTokens":900}},
		{"id":"Q2","max":12,"earned":6,"ms":20000,"metrics":{"Status":200,"ThinkingTokens":400,"InputTokens":400,"OutputTokens":900}},
		{"id":"Q3","max":12,"earned":5,"ms":8000,"metrics":{"Status":200,"ThinkingTokens":600,"InputTokens":400,"OutputTokens":900}},
		{"id":"Q4","max":10,"earned":0,"ms":15,"metrics":{"Status":401,"Err":"HTTP 401 invalid api key"}}
	]},"usage":{"total_tokens":12345}}}`)

	result := groupIQChanshuiResult(report)
	assert.Equal(t, 82, result.Score)
	assert.Equal(t, 12345, result.Tokens)
	assert.Equal(t, 3, result.Planned, "only answered questions are planned")
	assert.Equal(t, 2, result.OK, "10 of 10 and half of 12 count as correct")
	assert.Equal(t, 1, result.Wrong, "5 of 12 is below half")
	assert.Equal(t, 1, result.Errors, "a failed call is an error")
	assert.Equal(t, 600, result.ReasoningTokens, "the median of 900, 400 and 600")
	assert.Equal(t, int64(12000), result.LatencyMs, "the median of 12000, 20000 and 8000")
	assert.Equal(t, "iq", result.QuestionID)
	assert.False(t, result.AllFailed)
}

// A paper on which the model answered nothing is not a score: the calls to
// this gateway failed. chanshui counts only answered questions as planned, so
// such a paper has no planned questions and some errors.
func TestGroupIQChanshuiPaperWithNoAnswersIsAFailedCheck(t *testing.T) {
	report := groupIQChanshuiResultFrom(t, `{"status":"done","verdict":{"total":{"score":0},"iq":{"score":0,"per_question":[
		{"id":"Q1","max":10,"earned":0,"ms":11,"metrics":{"Status":401,"Err":"HTTP 401 invalid api key"}},
		{"id":"Q2","max":10,"earned":0,"ms":12,"metrics":{"Status":401,"Err":"HTTP 401 invalid api key"}}
	]}}}`)
	result := groupIQChanshuiResult(report)
	assert.True(t, result.AllFailed)
	assert.Equal(t, 0, result.Planned)
	assert.Equal(t, 2, result.Errors)
	assert.Zero(t, result.ReasoningTokens)
	assert.Zero(t, result.LatencyMs)
}

// A report with no verdict, or one without the paper, is still read: it has
// no figures, and nothing here panics on the missing parts.
func TestGroupIQChanshuiResultToleratesMissingParts(t *testing.T) {
	empty := groupIQChanshuiResult(&groupIQChanshuiReport{})
	assert.False(t, empty.AllFailed, "no verdict is not a measurement and not a failure of the gateway")
	assert.Zero(t, empty.Score)

	totalOnly := groupIQChanshuiResult(groupIQChanshuiResultFrom(t, `{"status":"done","verdict":{"total":{"score":41},"usage":{"total_tokens":99}}}`))
	assert.Equal(t, 41, totalOnly.Score, "an audit's total stands on its own")
	assert.Equal(t, 99, totalOnly.Tokens)
	assert.Equal(t, "", totalOnly.QuestionID, "no paper was run")
}

// Only a finished status ends polling.
func TestGroupIQChanshuiDone(t *testing.T) {
	for _, status := range []string{"", "queued", "running"} {
		assert.False(t, groupIQChanshuiDone(status), "%q is still in progress", status)
	}
	for _, status := range []string{"done", "partial", "cancelled"} {
		assert.True(t, groupIQChanshuiDone(status), "%q is final", status)
	}
}
