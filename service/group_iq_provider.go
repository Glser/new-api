package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// The reasoning-quality checks run on a third-party audit service. Its API is
// undocumented, so every wire detail lives in this file: when the service
// changes, only this file has to follow.

const (
	groupIQCreatePath = "/api/v1/iq/tests"
	groupIQPollPath   = "/api/v1/iq/tests/"

	// groupIQMaxResponseBody bounds a provider response so a misbehaving
	// service cannot make the gateway buffer an unbounded body.
	groupIQMaxResponseBody = 1 << 20
)

// GroupIQModel is one model the provider can check. ProviderModelID is the
// provider's own identifier; it is what a check is submitted with, while Code
// is the model name a gateway serves. The wire name matches the target's field,
// so the console reads both the same way.
type GroupIQModel struct {
	ProviderModelID string   `json:"provider_model_id"`
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	Vendor          string   `json:"vendor"`
	Efforts         []string `json:"efforts"`
}

// GroupIQModels are the models the provider publishes for reasoning checks.
// They are fixed here on purpose: the list changes rarely, and reading it from
// the provider's page would couple this gateway to that page's layout.
var GroupIQModels = []GroupIQModel{
	{ProviderModelID: "model_e4476b0032474a1bbcc00f8fced24f60", Code: "claude-opus-5-5", Name: "Claude Opus 5.5", Vendor: "Anthropic", Efforts: []string{"medium", "high"}},
	{ProviderModelID: "model_b26f9a7de76c7a199831c9fda82826fb", Code: "gpt-6-astra", Name: "GPT 6 Astra", Vendor: "OpenAI", Efforts: []string{"medium", "high"}},
	{ProviderModelID: "model_82bf9cb89285c584ef2a6cba57d808cf", Code: "gpt-6.1-sol", Name: "GPT 6.1 Sol", Vendor: "OpenAI", Efforts: []string{"medium", "high"}},
	{ProviderModelID: "model_6bbe5766cb81568f445f91f786ebfc34", Code: "gpt-6.2-astra", Name: "GPT 6.2 Astra", Vendor: "OpenAI", Efforts: []string{"medium", "high"}},
	{ProviderModelID: "model_910140285ed2ccfb56a5ca661857b37e", Code: "gpt-6.2-sol", Name: "GPT 6.2 Sol", Vendor: "OpenAI", Efforts: []string{"medium", "high"}},
}

// GroupIQReasoningQuestion is the provider's reasoning question. Only one is
// published at a time; a drawing question is not used because it takes
// minutes and is graded by eye.
const GroupIQReasoningQuestion = "iqq_candy"

// GroupIQMaxRuns is the most attempts the provider accepts for one check.
const GroupIQMaxRuns = 5

// GroupIQRunChoices are the attempt counts the provider accepts. It is not a
// range: the provider refuses 2 and 4 with "测试次数不正确".
var GroupIQRunChoices = []int{1, 3, 5}

// IsGroupIQRunChoice reports whether the provider accepts this attempt count.
func IsGroupIQRunChoice(runs int) bool {
	return slices.Contains(GroupIQRunChoices, runs)
}

func FindGroupIQModel(providerModelID string) (GroupIQModel, bool) {
	for _, item := range GroupIQModels {
		if item.ProviderModelID == providerModelID {
			return item, true
		}
	}
	return GroupIQModel{}, false
}

// ProviderFieldError names the fields the provider refused, such as
// "effort" or "planned". It never carries the submitted values.
type ProviderFieldError struct {
	Fields []string
}

func (err *ProviderFieldError) Error() string {
	return "invalid fields: " + strings.Join(err.Fields, ", ")
}

type groupIQProviderEnvelope struct {
	Data *struct {
		RecordID  string `json:"record_id"`
		ResultKey string `json:"result_key"`
		Status    string `json:"status"`
	} `json:"data"`
	Error *struct {
		Code   string            `json:"code"`
		Fields map[string]string `json:"fields"`
	} `json:"error"`
}

type groupIQProviderRun struct {
	Seq             int    `json:"seq"`
	Outcome         string `json:"outcome"`
	ReasoningTokens int    `json:"reasoning_tokens"`
	LatencyMs       int64  `json:"latency_ms"`
	ErrorCode       string `json:"error_code"`
}

type groupIQProviderResult struct {
	Data *struct {
		Test *struct {
			Status string `json:"status"`
			OK     int    `json:"ok"`
			Wrong  int    `json:"wrong"`
			Errors int    `json:"errors"`
		} `json:"test"`
		Runs  []groupIQProviderRun `json:"runs"`
		Stats *struct {
			OK              int   `json:"ok"`
			Wrong           int   `json:"wrong"`
			Errors          int   `json:"errors"`
			MedianReasoning int   `json:"median_reasoning_tokens"`
			MinReasoning    int   `json:"min_reasoning_tokens"`
			MaxReasoning    int   `json:"max_reasoning_tokens"`
			MedianLatencyMs int64 `json:"median_latency_ms"`
		} `json:"stats"`
		Official *struct {
			OK              int   `json:"ok"`
			Graded          int   `json:"graded"`
			MedianReasoning int   `json:"median_reasoning_tokens"`
			MinReasoning    int   `json:"min_reasoning_tokens"`
			MaxReasoning    int   `json:"max_reasoning_tokens"`
			MedianLatencyMs int64 `json:"median_latency_ms"`
		} `json:"official"`
		OfficialLatency *struct {
			MinMs int64 `json:"min_ms"`
			MaxMs int64 `json:"max_ms"`
		} `json:"official_latency"`
	} `json:"data"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func groupIQProviderURL(endpoint, suffix string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if base == "" {
		return "", errors.New("detection provider address is empty")
	}
	return base + suffix, nil
}

// GroupIQValidateProvider checks a detection service address the way a
// request would: it must be present and pass the outbound address policy. It
// runs before a temporary key is issued, so an address that can never be
// reached does not create a key that has to be destroyed.
func GroupIQValidateProvider(endpoint string) error {
	url, err := groupIQProviderURL(endpoint, groupIQCreatePath)
	if err != nil {
		return err
	}
	if err := ValidateSSRFProtectedFetchURL(url); err != nil {
		return fmt.Errorf("detection provider address rejected: %w", err)
	}
	return nil
}

// GroupIQNormalizeRuns maps an attempt count onto one the provider accepts.
// Targets saved before the accepted counts were enforced may hold another
// number; the nearest accepted count that is not larger is used.
func GroupIQNormalizeRuns(runs int) int {
	if IsGroupIQRunChoice(runs) {
		return runs
	}
	choice := GroupIQRunChoices[0]
	for _, candidate := range GroupIQRunChoices {
		if candidate <= runs {
			choice = candidate
		}
	}
	return choice
}

// groupIQProviderDo sends one request to the provider. Responses are read
// through a limit, and the body is returned only for successful status codes.
func groupIQProviderDo(ctx context.Context, method, url string, headers map[string]string, body []byte) ([]byte, error) {
	return groupIQProviderDoLimited(ctx, method, url, headers, body, groupIQMaxResponseBody)
}

func groupIQProviderDoLimited(ctx context.Context, method, url string, headers map[string]string, body []byte, limit int64) ([]byte, error) {
	if err := ValidateSSRFProtectedFetchURL(url); err != nil {
		return nil, fmt.Errorf("detection provider address rejected: %w", err)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := GetSSRFProtectedHTTPClient()
	if client == nil {
		return nil, errors.New("detection provider client is not initialized")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &groupIQProviderStatus{code: resp.StatusCode, body: data}
	}
	if int64(len(data)) > limit {
		return nil, ErrGroupIQProviderInvalid
	}
	return data, nil
}

type groupIQProviderStatus struct {
	code int
	body []byte
}

func (err *groupIQProviderStatus) Error() string {
	return fmt.Sprintf("detection provider returned status %d", err.code)
}

// GroupIQSubmitCheck starts one check and returns the provider's record id and
// the result key that unlocks per-attempt detail when polling.
func GroupIQSubmitCheck(ctx context.Context, request GroupIQCheckRequest) (recordID, resultKey string, err error) {
	url, err := groupIQProviderURL(request.ProviderEndpoint, groupIQCreatePath)
	if err != nil {
		return "", "", err
	}
	payload, err := common.Marshal(map[string]any{
		"question_id":  GroupIQReasoningQuestion,
		"model_id":     request.ProviderModelID,
		"effort":       request.Effort,
		"planned":      request.Runs,
		"endpoint":     request.GatewayEndpoint,
		"api_key":      request.APIKey,
		"protocol":     "auto",
		"wait_minutes": 0,
		"share":        false,
	})
	if err != nil {
		return "", "", err
	}
	body, err := groupIQProviderDo(ctx, http.MethodPost, url, nil, payload)
	if err != nil {
		return "", "", groupIQProviderCreateError(err)
	}
	var envelope groupIQProviderEnvelope
	if err := common.Unmarshal(body, &envelope); err != nil || envelope.Data == nil || envelope.Data.RecordID == "" {
		return "", "", ErrGroupIQProviderInvalid
	}
	return envelope.Data.RecordID, envelope.Data.ResultKey, nil
}

// groupIQProviderCreateError maps a failed submit to a safe error. The
// provider's own message is dropped: it can echo submitted values, and one
// of them is a live gateway token.
func groupIQProviderCreateError(err error) error {
	var status *groupIQProviderStatus
	if !errors.As(err, &status) {
		return err
	}
	if status.code == http.StatusBadRequest {
		var envelope groupIQProviderEnvelope
		if common.Unmarshal(status.body, &envelope) == nil && envelope.Error != nil {
			fields := make([]string, 0, len(envelope.Error.Fields))
			for field := range envelope.Error.Fields {
				fields = append(fields, field)
			}
			if len(fields) > 0 {
				return &ProviderFieldError{Fields: fields}
			}
		}
	}
	return fmt.Errorf("%w: status %d", ErrGroupIQProviderRejected, status.code)
}

// GroupIQPollCheck reads a check until the provider finishes it. The provider
// reports "queued" and "running" for a check in progress; any other status is
// final and is returned as read.
func GroupIQPollCheck(ctx context.Context, endpoint, recordID, resultKey string, interval time.Duration) (*GroupIQCheckResult, error) {
	url, err := groupIQProviderURL(endpoint, groupIQPollPath+recordID)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	if resultKey != "" {
		headers["X-IQ-Key"] = resultKey
	}
	if interval <= 0 {
		interval = 3 * time.Second
	}
	for {
		result, done, err := groupIQPollOnce(ctx, url, headers)
		if err != nil {
			return nil, err
		}
		if done {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ErrGroupIQProviderTimeout
		case <-time.After(interval):
		}
	}
}

func groupIQPollOnce(ctx context.Context, url string, headers map[string]string) (*GroupIQCheckResult, bool, error) {
	body, err := groupIQProviderDo(ctx, http.MethodGet, url, headers, nil)
	if err != nil {
		return nil, false, err
	}
	var envelope groupIQProviderResult
	if err := common.Unmarshal(body, &envelope); err != nil || envelope.Data == nil || envelope.Data.Test == nil {
		return nil, false, ErrGroupIQProviderInvalid
	}
	data := envelope.Data
	status := data.Test.Status
	inProgress := status == "queued" || status == "running" || status == ""
	if inProgress {
		return nil, false, nil
	}
	result := &GroupIQCheckResult{
		Planned: len(data.Runs),
		OK:      data.Test.OK,
		Wrong:   data.Test.Wrong,
		Errors:  data.Test.Errors,
	}
	// Here Planned counts every attempt, the failed ones included, so a check
	// in which each attempt failed has as many errors as attempts.
	result.AllFailed = result.Planned > 0 && result.OK == 0 && result.Wrong == 0 && result.Errors >= result.Planned
	// Report the first attempt error the provider recorded. An answerless
	// attempt is an error, not a wrong answer, and the code says which kind.
	for _, run := range data.Runs {
		if run.Outcome != "ok" && run.ErrorCode != "" {
			result.ProviderErrorCode = run.ErrorCode
			break
		}
	}
	if data.Official != nil {
		result.OfficialOK = data.Official.OK
		result.OfficialGraded = data.Official.Graded
		result.OfficialReason = data.Official.MedianReasoning
		result.OfficialReasonMin = data.Official.MinReasoning
		result.OfficialReasonMax = data.Official.MaxReasoning
	}
	if data.OfficialLatency != nil {
		result.OfficialLatMin = data.OfficialLatency.MinMs
		result.OfficialLatMax = data.OfficialLatency.MaxMs
	}
	if data.Stats != nil {
		result.ReasoningTokens = data.Stats.MedianReasoning
		result.MinReasoning = data.Stats.MinReasoning
		result.MaxReasoning = data.Stats.MaxReasoning
		result.LatencyMs = data.Stats.MedianLatencyMs
	}
	return result, true, nil
}

// ztestGroupIQProvider is ztest.ai behind the provider interface. It wraps the
// functions above, which is what the tests of this file call directly.
type ztestGroupIQProvider struct{}

func (ztestGroupIQProvider) Validate(request GroupIQCheckRequest) error {
	return GroupIQValidateProvider(request.ProviderEndpoint)
}

func (ztestGroupIQProvider) Submit(ctx context.Context, request GroupIQCheckRequest) (groupIQSubmission, error) {
	id, key, err := GroupIQSubmitCheck(ctx, request)
	return groupIQSubmission{RecordID: id, ResultKey: key}, err
}

func (ztestGroupIQProvider) Poll(ctx context.Context, request GroupIQCheckRequest, recordID, resultKey string) (*GroupIQCheckResult, error) {
	return GroupIQPollCheck(ctx, request.ProviderEndpoint, recordID, resultKey, groupIQPollInterval)
}
