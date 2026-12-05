package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// The website detection flow issues a report ID for the graphical history page.
const (
	groupIQChanshuiCreatePath = "/api/detect"
	groupIQChanshuiPollPath   = "/api/detect/"
	// groupIQChanshuiSectionIQ is the reasoning paper on its own.
	groupIQChanshuiSectionIQ = "iq"
	// groupIQChanshuiRequestTimeout bounds one call the service makes to this
	// gateway, in seconds. A reasoning question can take a model half a
	// minute; an audit runs many, some of them long.
	groupIQChanshuiRequestTimeout = 360
)

type chanshuiGroupIQProvider struct{}

// groupIQChanshuiBaseURL is the address the service calls this gateway at. The
// service accepts the address with or without "/v1" and appends the protocol
// path itself; the gateway address is stored without it.
func groupIQChanshuiBaseURL(gatewayEndpoint string) string {
	return strings.TrimRight(strings.TrimSpace(gatewayEndpoint), "/")
}

// Validate checks that a request could be sent. The service offers every
// model and both scopes, so only the model and the address are checked.
func (chanshuiGroupIQProvider) Validate(request GroupIQCheckRequest) error {
	if strings.TrimSpace(request.Model) == "" {
		return errors.New("the model to check is required")
	}
	url, err := groupIQProviderURL(request.ProviderEndpoint, groupIQChanshuiCreatePath)
	if err != nil {
		return err
	}
	if err := ValidateSSRFProtectedFetchURL(url); err != nil {
		return fmt.Errorf("detection provider address rejected: %w", err)
	}
	return nil
}

// groupIQChanshuiQuestion is one question of the reasoning paper as the
// service reports on it.
type groupIQChanshuiQuestion struct {
	ID      string `json:"id"`
	Max     int    `json:"max"`
	Earned  int    `json:"earned"`
	Half    bool   `json:"half"`
	Ms      int    `json:"ms"`
	Metrics struct {
		Status         int    `json:"Status"`
		Err            string `json:"Err"`
		ThinkingTokens int    `json:"ThinkingTokens"`
		InputTokens    int    `json:"InputTokens"`
		OutputTokens   int    `json:"OutputTokens"`
	} `json:"metrics"`
}

// groupIQChanshuiReport is the answer to a poll. Only what a check reports on
// is read; the paper's questions and the model's answers are left unread.
type groupIQChanshuiReport struct {
	Status  string `json:"status"`
	Verdict *struct {
		Total *struct {
			Score *int `json:"score"`
		} `json:"total"`
		IQ *struct {
			Complete       bool                      `json:"complete"`
			DoneCount      int                       `json:"done_count"`
			Score          *int                      `json:"score"`
			TotalQuestions int                       `json:"total_questions"`
			PerQuestion    []groupIQChanshuiQuestion `json:"per_question"`
		} `json:"iq"`
		Usage *struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	} `json:"verdict"`
}

// groupIQChanshuiDone reports whether a status is final. The service reports
// "queued" and "running" while it works; anything else is a result.
func groupIQChanshuiDone(status string) bool {
	switch status {
	case "", "queued", "running":
		return false
	}
	return true
}

// sealChanshuiPayload uses the same envelope as the website: an ephemeral AES-GCM
// key wrapped with the service's RSA-OAEP/SHA-256 public key from /api/seal.
func sealChanshuiPayload(ctx context.Context, endpoint string, payload []byte) ([]byte, error) {
	address, err := groupIQProviderURL(endpoint, "/api/seal")
	if err != nil {
		return nil, err
	}
	body, err := groupIQProviderDo(ctx, http.MethodGet, address, nil, nil)
	if err != nil {
		return nil, groupIQChanshuiSubmitError(err)
	}
	var seal struct {
		SPKI []byte `json:"spki"`
	}
	if err := common.Unmarshal(body, &seal); err != nil {
		return nil, ErrGroupIQProviderInvalid
	}
	parsed, err := x509.ParsePKIXPublicKey(seal.SPKI)
	if err != nil {
		return nil, ErrGroupIQProviderInvalid
	}
	publicKey, ok := parsed.(*rsa.PublicKey)
	if !ok || publicKey.N.BitLen() < 2048 {
		return nil, ErrGroupIQProviderInvalid
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, publicKey, key, nil)
	if err != nil {
		return nil, err
	}
	return common.Marshal(map[string]any{"v": 1, "ek": wrapped, "iv": iv, "ct": gcm.Seal(nil, iv, payload, nil)})
}

func (chanshuiGroupIQProvider) Submit(ctx context.Context, request GroupIQCheckRequest) (groupIQSubmission, error) {
	address, err := groupIQProviderURL(request.ProviderEndpoint, groupIQChanshuiCreatePath)
	if err != nil {
		return groupIQSubmission{}, err
	}
	payload, err := common.Marshal(map[string]any{
		"base_url": groupIQChanshuiBaseURL(request.GatewayEndpoint),
		"key":      request.APIKey, "model": request.Model, "protocol": "auto", "timeout": groupIQChanshuiRequestTimeout,
		"iq_vision_only": request.Scope != model.GroupIQScopeAudit,
		"cache":          request.Scope == model.GroupIQScopeAudit,
	})
	if err != nil {
		return groupIQSubmission{}, err
	}
	sealed, err := sealChanshuiPayload(ctx, request.ProviderEndpoint, payload)
	if err != nil {
		return groupIQSubmission{}, err
	}
	body, err := groupIQProviderDo(ctx, http.MethodPost, address, nil, sealed)
	if err != nil {
		return groupIQSubmission{}, groupIQChanshuiSubmitError(err)
	}
	var created struct {
		TaskID    string `json:"task_id"`
		ReportID  string `json:"report_id"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := common.Unmarshal(body, &created); err != nil || created.TaskID == "" || created.ReportID == "" {
		return groupIQSubmission{}, ErrGroupIQProviderInvalid
	}
	return groupIQSubmission{RecordID: created.TaskID, ReportID: created.ReportID, ExpiresAt: created.ExpiresAt}, nil
}

// groupIQChanshuiSubmitError maps a refused submit to a safe error. The
// service's own message is dropped: it can echo submitted values, and one of
// them is a live gateway key.
func groupIQChanshuiSubmitError(err error) error {
	var status *groupIQProviderStatus
	if !errors.As(err, &status) {
		return err
	}
	if status.code == http.StatusTooManyRequests || status.code == http.StatusServiceUnavailable {
		return fmt.Errorf("%w (status %d)", ErrGroupIQProviderQuota, status.code)
	}
	return fmt.Errorf("%w: status %d", ErrGroupIQProviderRejected, status.code)
}

// Poll reads a check until the service finishes it and returns what it found.
func (chanshuiGroupIQProvider) Poll(ctx context.Context, request GroupIQCheckRequest, recordID, _ string) (*GroupIQCheckResult, error) {
	url, err := groupIQProviderURL(request.ProviderEndpoint, groupIQChanshuiPollPath+url.PathEscape(recordID))
	if err != nil {
		return nil, err
	}
	for {
		report, err := groupIQChanshuiPollOnce(ctx, url)
		if err != nil {
			return nil, err
		}
		if report != nil {
			return groupIQChanshuiResult(report), nil
		}
		select {
		case <-ctx.Done():
			return nil, ErrGroupIQProviderTimeout
		case <-time.After(groupIQPollInterval):
		}
	}
}

// groupIQChanshuiPollOnce reads a check once. It returns nil while the service
// is still working on it.
func groupIQChanshuiPollOnce(ctx context.Context, url string) (*groupIQChanshuiReport, error) {
	// Website reports can include an inline chart and full model answers.
	body, err := groupIQProviderDoLimited(ctx, http.MethodGet, url, nil, nil, 16<<20)
	if err != nil {
		return nil, err
	}
	var report groupIQChanshuiReport
	if err := common.Unmarshal(body, &report); err != nil {
		return nil, ErrGroupIQProviderInvalid
	}
	if !groupIQChanshuiDone(report.Status) {
		return nil, nil
	}
	return &report, nil
}

// groupIQChanshuiMedian returns the middle value of a non-empty list of
// numbers, or the mean of the two middle ones when the count is even. A nil
// or empty list yields 0.
func groupIQChanshuiMedian(values []int) int {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}

// groupIQChanshuiResult turns a finished report into what the console shows.
// The service grades each question out of 10 or 12 points rather than right or
// wrong, so a question earning at least half of its points counts as answered
// correctly. A question the model never answered, because the call to this
// gateway failed, is an error and not a wrong answer.
func groupIQChanshuiResult(report *groupIQChanshuiReport) *GroupIQCheckResult {
	result := &GroupIQCheckResult{}
	verdict := report.Verdict
	if verdict == nil {
		return result
	}
	if verdict.Usage != nil {
		result.Tokens = verdict.Usage.TotalTokens
	}
	if verdict.Total != nil && verdict.Total.Score != nil {
		result.HasScore = true
		result.Score = *verdict.Total.Score
	}
	if verdict.IQ == nil {
		return result
	}
	paper := verdict.IQ
	result.QuestionID = groupIQChanshuiSectionIQ
	if !result.HasScore && paper.Score != nil {
		result.HasScore = true
		result.Score = *paper.Score
	}
	var thinking []int
	var latency []int
	for _, question := range paper.PerQuestion {
		if question.Metrics.Status != http.StatusOK || question.Metrics.Err != "" {
			result.Errors++
			continue
		}
		result.Planned++
		if question.Earned*2 >= question.Max {
			result.OK++
		} else {
			result.Wrong++
		}
		thinking = append(thinking, question.Metrics.ThinkingTokens)
		latency = append(latency, question.Ms)
	}
	result.ReasoningTokens = groupIQChanshuiMedian(thinking)
	result.LatencyMs = int64(groupIQChanshuiMedian(latency))
	// Here Planned counts only the questions the model answered, so a check in
	// which it answered none has no answered questions and some errors.
	result.AllFailed = result.Planned == 0 && result.Errors > 0
	return result
}
