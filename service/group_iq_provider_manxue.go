package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// manxue.ai runs the "pelican ride" check: it asks a model through this
// gateway's Responses API to draw a single-file HTML pelican-on-a-bicycle
// animation, then classifies the source as normal, degraded or unknown. The
// wire details of that service live in this file.

const (
	groupIQManxueCreatePath = "/api/v1/tests"
	groupIQManxuePollPath   = "/api/v1/tests/"
	// groupIQManxueBenchmarkPelican is the generation-and-classification mode
	// the board checks a group with.
	groupIQManxueBenchmarkPelican = "pelican"
	// groupIQManxuePollInterval is how often a submitted test is read. The
	// service's own doc suggests every 2-5 seconds.
	groupIQManxuePollInterval = 3 * time.Second
)

type manxueGroupIQProvider struct{}

// groupIQManxueTest is one submitted test as the service answers both a
// submit and a poll. Keep only the artwork, metrics and classification.
type groupIQManxueTest struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Phase  string `json:"phase"`
	Error  string `json:"error"`
	Assess *struct {
		// Quality is the classification: normal, degraded or unknown.
		Quality string `json:"quality"`
		Label   string `json:"label"`
		Reason  string `json:"reason"`
	} `json:"assessment"`
	Result *struct {
		HTML         string `json:"html"`
		DurationMs   int64  `json:"duration_ms"`
		InputTokens  int    `json:"input_tokens"`
		OutputTokens int    `json:"output_tokens"`
	} `json:"result"`
}

// Validate checks that a request could be sent: the model is named, and the
// service address passes the outbound policy.
func (manxueGroupIQProvider) Validate(request GroupIQCheckRequest) error {
	if strings.TrimSpace(request.Model) == "" {
		return errors.New("the model to check is required")
	}
	url, err := groupIQProviderURL(request.ProviderEndpoint, groupIQManxueCreatePath)
	if err != nil {
		return err
	}
	if err := ValidateSSRFProtectedFetchURL(url); err != nil {
		return fmt.Errorf("detection provider address rejected: %w", err)
	}
	return nil
}

// groupIQManxueBaseURL is the address the service calls this gateway at. Its
// API takes an OpenAI-style base URL and appends "/responses" to it as it
// stands, so the address has to end in "/v1". The gateway address is kept
// without that suffix, because chanshui appends the protocol path of its own
// choosing; without it here the service asked for "<site root>/responses",
// which this gateway answers with its front page.
func groupIQManxueBaseURL(gatewayEndpoint string) string {
	address := strings.TrimRight(strings.TrimSpace(gatewayEndpoint), "/")
	if strings.HasSuffix(strings.ToLower(address), "/v1") {
		return address
	}
	return address + "/v1"
}

// Submit starts one pelican-ride test. The service calls this gateway back at
// the given address with the submitted key, so the key is the credential of
// the check the way it is for every other service.
func (manxueGroupIQProvider) Submit(ctx context.Context, request GroupIQCheckRequest) (groupIQSubmission, error) {
	address, err := groupIQProviderURL(request.ProviderEndpoint, groupIQManxueCreatePath)
	if err != nil {
		return groupIQSubmission{}, err
	}
	baseURL := groupIQManxueBaseURL(request.GatewayEndpoint)
	payload, err := common.Marshal(map[string]any{
		"benchmark": groupIQManxueBenchmarkPelican,
		"base_url":  baseURL,
		"api_key":   request.APIKey,
		"model":     request.Model,
	})
	if err != nil {
		return groupIQSubmission{}, err
	}
	body, err := groupIQProviderDo(ctx, http.MethodPost, address, nil, payload)
	if err != nil {
		return groupIQSubmission{}, groupIQManxueSubmitError(err)
	}
	var test groupIQManxueTest
	if err := common.Unmarshal(body, &test); err != nil || test.ID == "" {
		return groupIQSubmission{}, ErrGroupIQProviderInvalid
	}
	return groupIQSubmission{RecordID: test.ID}, nil
}

// groupIQManxueSubmitError maps a refused submit to a safe error. The
// service's message is dropped: it can echo submitted values, one of which is
// a live gateway key.
func groupIQManxueSubmitError(err error) error {
	var status *groupIQProviderStatus
	if !errors.As(err, &status) {
		return err
	}
	if status.code == http.StatusTooManyRequests || status.code == http.StatusServiceUnavailable {
		return fmt.Errorf("%w (status %d)", ErrGroupIQProviderQuota, status.code)
	}
	return fmt.Errorf("%w: status %d", ErrGroupIQProviderRejected, status.code)
}

// Poll reads a test until the service finishes it and returns what it found.
func (manxueGroupIQProvider) Poll(ctx context.Context, request GroupIQCheckRequest, recordID, _ string) (*GroupIQCheckResult, error) {
	url, err := groupIQProviderURL(request.ProviderEndpoint, groupIQManxuePollPath+recordID)
	if err != nil {
		return nil, err
	}
	for {
		test, err := groupIQManxuePollOnce(ctx, url)
		if err != nil {
			return nil, err
		}
		if test != nil {
			result := groupIQManxueResult(test)
			// Never archive an echoed detection credential with the artwork.
			if key := strings.TrimPrefix(request.APIKey, "sk-"); key != "" && strings.Contains(result.PelicanHTML, key) {
				result.PelicanHTML = ""
			}
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ErrGroupIQProviderTimeout
		case <-time.After(groupIQManxuePollInterval):
		}
	}
}

// groupIQManxuePollOnce reads a test once. It returns nil while the service
// is still working on it.
func groupIQManxuePollOnce(ctx context.Context, url string) (*groupIQManxueTest, error) {
	// Allow for JSON escaping while keeping a separate limit on stored HTML.
	body, err := groupIQProviderDoLimited(ctx, http.MethodGet, url, nil, nil, 4<<20)
	if err != nil {
		// A test can vanish when the service restarts; the doc says a 404
		// names a test that no longer exists.
		var status *groupIQProviderStatus
		if errors.As(err, &status) && status.code == http.StatusNotFound {
			return nil, fmt.Errorf("the detection service lost the test %s", url)
		}
		return nil, err
	}
	var test groupIQManxueTest
	if err := json.Unmarshal(body, &test); err != nil {
		return nil, ErrGroupIQProviderInvalid
	}
	if test.Phase != "complete" && test.Status != "succeeded" && test.Status != "failed" {
		return nil, nil
	}
	return &test, nil
}

// groupIQManxueResult turns a finished test into what the board shows. The
// classification is the score: normal reads as 100, degraded as 50 and
// anything else as 0, so the card's colour bands mean the same as they do
// for a scored check.
func groupIQManxueResult(test *groupIQManxueTest) *GroupIQCheckResult {
	result := &GroupIQCheckResult{
		ProviderRecordID: test.ID,
	}
	if test.Result != nil {
		result.Tokens = test.Result.InputTokens + test.Result.OutputTokens
		result.LatencyMs = test.Result.DurationMs
		if test.Status == "succeeded" && len(test.Result.HTML) <= 1<<20 {
			result.PelicanHTML = strings.TrimSpace(test.Result.HTML)
		}
	}
	if test.Status != "succeeded" || test.Assess == nil {
		// The service's own error text is kept: it names the upstream's
		// refusal ("API Key 验证失败…"), which is exactly what an
		// administrator needs, and it carries no gateway credential.
		if test.Error != "" {
			result.ProviderErrorCode = "MANXUE_FAILED"
			result.AllFailed = true
			result.ErrorMessage = test.Error
		}
		return result
	}
	// One answered work is the measurement, whatever its classification.
	result.Planned = 1
	result.OK = 1
	switch test.Assess.Quality {
	case "normal":
		result.HasScore = true
		result.Score = 100
	case "degraded":
		result.HasScore = true
		result.Score = 50
	default:
		// Unknown is a finished check the classifier could not judge.
		result.HasScore = false
	}
	if test.Assess.Reason != "" {
		result.ErrorMessage = test.Assess.Reason
	}
	return result
}
