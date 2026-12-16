package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/model"
)

// The detection services (see model.GroupIQProviders) each speak their own
// API. A provider is what one of them needs from the gateway to run a check,
// and what it gives back once the check has finished. Every service-specific
// wire detail lives in its own file: group_iq_provider_chanshui.go for
// chanshui, group_iq_provider_manxue.go for manxue.

// GroupIQCheckRequest is what one check needs from the detection service.
// APIKey is a short-lived gateway token or a key an administrator typed in; it
// is handed to the service and never stored.
type GroupIQCheckRequest struct {
	// ProviderEndpoint is the address the service is reached at.
	ProviderEndpoint string
	APIKey           string
	// GatewayEndpoint is the address of this gateway the service calls back.
	GatewayEndpoint string
	// Model is the model name the service sends to this gateway.
	Model string
	// Scope is what to measure, one of the model.GroupIQScope values.
	Scope string
}

// GroupIQCheckResult is the outcome of one check, in the terms of the console.
// The service fills in what it measures and leaves the rest zero: chanshui
// reports a score and no baseline. The Official* fields record the baseline
// figures a retired service reported; they are kept so old runs still render.
type GroupIQCheckResult struct {
	ProviderReportID  string
	ReportExpiresAt   int64
	ProviderRecordID  string
	QuestionID        string
	Planned           int
	OK                int
	Wrong             int
	Errors            int
	ProviderErrorCode string
	ReasoningTokens   int
	MinReasoning      int
	MaxReasoning      int
	LatencyMs         int64
	OfficialOK        int
	OfficialGraded    int
	OfficialReason    int
	OfficialReasonMin int
	OfficialReasonMax int
	OfficialLatMin    int64
	OfficialLatMax    int64
	// Score is the service's own 0-100 score of the check, or 0 for none.
	Score    int
	HasScore bool
	// Tokens is how many tokens the check used, or 0 when not reported.
	Tokens int
	// ErrorMessage is a text the service attached to the outcome: why a
	// failed check failed, or what a finished one rests on.
	ErrorMessage string
	// PelicanHTML is an untrusted, self-contained animation returned by Manxue.
	PelicanHTML string `json:"-"`
	// AllFailed is set by the service when none of its attempts produced an
	// answer: the gateway could not be reached or refused the key, so the
	// check is a failure and not a score.
	AllFailed bool
}

// ErrGroupIQProviderRejected and its siblings are what a detection service
// answered when it refused a request. They carry no detail from the service:
// an answer can echo submitted values, one of which is a live gateway key.
var (
	ErrGroupIQProviderRejected = errors.New("the detection provider rejected the request")
	ErrGroupIQProviderTimeout  = errors.New("the detection provider did not finish in time")
	ErrGroupIQProviderInvalid  = errors.New("the detection provider returned an unreadable response")
	// ErrGroupIQProviderQuota is returned when the service has no room for
	// another check from this gateway for now: a daily allowance is used up,
	// or the next check must wait for a rate-limit window to pass.
	ErrGroupIQProviderQuota = errors.New("the detection provider has no room for another check right now")
)

type groupIQSubmission struct {
	RecordID  string
	ResultKey string
	ReportID  string
	ExpiresAt int64
}

// groupIQProvider is one detection service. Both functions return errors
// wrapped as described by the Err* variables above.
type groupIQProvider interface {
	// Validate checks that a request could be sent before any key exists for
	// it: the service is reachable under the outbound policy, and what is
	// asked of it is something it offers.
	Validate(request GroupIQCheckRequest) error
	// Submit starts a check and returns the service's record id and a key
	// that unlocks detail when polling, if the service issues one.
	Submit(ctx context.Context, request GroupIQCheckRequest) (groupIQSubmission, error)
	// Poll reads a check until the service finishes it.
	Poll(ctx context.Context, request GroupIQCheckRequest, recordID, resultKey string) (*GroupIQCheckResult, error)
}

// groupIQProviderFor returns the detection service named by provider, or an
// error naming the service when it is not one this gateway knows.
func groupIQProviderFor(provider string) (groupIQProvider, error) {
	switch provider {
	case model.GroupIQProviderChanshui:
		return chanshuiGroupIQProvider{}, nil
	case model.GroupIQProviderManxue:
		return manxueGroupIQProvider{}, nil
	}
	return nil, fmt.Errorf("unknown detection provider %q", provider)
}

// groupIQProviderAddresses is where each detection service is reached at.
// Nothing outside this package can change it: a check hands the service a live
// gateway key, so where that key is sent is not a setting.
var groupIQProviderAddresses = map[string]string{
	model.GroupIQProviderChanshui: "https://chanshui.dev",
	model.GroupIQProviderManxue:   "https://manxue.ai",
}

// GroupIQProviderAddress returns the address of the detection service, without
// a trailing slash. It is "" for a service this gateway does not know.
func GroupIQProviderAddress(provider string) string {
	return groupIQProviderAddresses[provider]
}
