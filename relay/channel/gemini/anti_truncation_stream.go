package gemini

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/internal/textrecovery"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type geminiEmit func(string, *dto.GeminiChatResponse) bool

// The same downstream writer spans both upstream streams. Only hold possible
// stop/overlap prefixes and a resumable terminal, never buffer a whole SSE leg.
type recoveryStream struct {
	*textRecovery
	emit         geminiEmit
	leg          *generation
	pending      string
	previous     string
	overlap      string
	deferred     string
	deferredText string
	sentTerminal bool
	writeFailed  bool
	firstUsage   *dto.Usage
	currentUsage *dto.Usage
	addedText    bool
}

func geminiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, emit geminiEmit) (*dto.Usage, *types.NewAPIError) {
	guard := newTextRecovery(info, resp)
	if guard == nil {
		return scanGeminiStream(c, info, resp, emit, nil)
	}
	s := &recoveryStream{textRecovery: guard, emit: emit, leg: &generation{}}
	usage, err := scanGeminiStream(c, info, resp, emit, s)
	if isGeminiDownstreamStop(c, info) || s.writeFailed || info.StreamStatus.EndReason == relaycommon.StreamEndReasonPingFail {
		return usage, nil
	}
	if err != nil {
		s.leg.streamError = true
	}
	if !s.sentTerminal {
		if next, cancel := guard.follow(c, s.leg, usage); next != nil {
			defer cancel()
			// A terminal already read on the first leg must not close the
			// client's stream before the continuation arrives.
			if s.deferred != "" {
				raw, _ := sjson.Delete(s.deferred, "candidates.0.finishReason")
				raw, _ = sjson.Delete(raw, "candidates.0.continuationToken")
				s.deferred = ""
				if !s.send(raw, nil) {
					next.Body.Close()
					return usage, nil
				}
			}
			if guard.report.Action == "context" {
				s.previous = s.leg.text.String()
			}
			s.firstUsage = usage
			guard.report.FinishReason = ""
			s.leg = &generation{}
			extra, scanErr := scanGeminiStream(c, info, next, emit, s)
			usage = guard.sumUsage(usage, extra)
			if isGeminiDownstreamStop(c, info) || s.writeFailed {
				return usage, nil
			}
			if scanErr != nil {
				s.leg.streamError = true
			}
			if s.sentTerminal && !s.leg.streamError {
				switch {
				case !s.leg.plainText() || info.PerformanceBusinessRejection:
					guard.report.Result = "rejected"
				case s.leg.reason == "STOP" || guard.report.LocalStop:
					guard.report.Result = "recovered"
				default:
					guard.report.Result = "partial"
				}
			}
		}
	}
	// A suspected mid-sentence STOP is still a valid original response if
	// the budget or an upstream failure prevents the optional continuation.
	if s.deferred != "" && (s.leg.reason != "STOP" || strings.TrimSpace(s.leg.text.String()) != "") {
		if s.pending != "" {
			s.deferred = replaceVisible(s.deferred, s.deferredText+s.pending)
		}
		s.sentTerminal = s.send(s.deferred, nil)
	}
	if s.sentTerminal && !s.leg.streamError {
		if !guard.report.LocalStop && (s.leg.reason == "MAX_TOKENS" || s.leg.reason == "CONTINUATION") {
			info.StreamStatus.MarkIncomplete("max_tokens")
		} else {
			info.StreamStatus.MarkCompleted()
		}
		return usage, nil
	}
	// No trustworthy terminal after recovery. Do not invent a successful
	// finish or replay the request through the outer channel retry loop.
	if s.pending != "" || s.overlap != "" {
		rest, _ := textrecovery.TrimRepeatedPrefix(s.previous, s.overlap, true)
		text, _, _ := stopAt(s.pending+rest, s.stops, true)
		if text != "" {
			s.send(replaceVisible(`{"candidates":[{"index":0,"content":{"role":"model"}}]}`, text), nil)
		}
	}
	if guard.report.Action == "retry" && guard.report.Result == "quota_denied" {
		info.StreamStatus.MarkFailed(string(types.ErrorCodeInsufficientUserQuota), "insufficient_quota", http.StatusForbidden)
		_ = helper.ObjectData(c, guard.emptyRetryQuotaError())
		return usage, nil
	}
	info.StreamStatus.MarkFailed("incomplete_response", "upstream_error", http.StatusBadGateway)
	if guard.report.Result != "quota_denied" {
		guard.report.Result = "incomplete"
	}
	_ = helper.ObjectData(c, gin.H{"error": gin.H{"message": "Gemini stream ended before completion", "code": "incomplete_response", "type": "upstream_error"}})
	return usage, nil
}

func (s *recoveryStream) send(raw string, frame *dto.GeminiChatResponse) bool {
	if frame == nil {
		frame = &dto.GeminiChatResponse{}
		if common.UnmarshalJsonStr(raw, frame) != nil {
			return false
		}
	}
	if s.info.RelayFormat == types.RelayFormatOpenAI {
		// Chat receives one aggregate usage chunk at the very end. Split a
		// mixed Gemini frame so a thought never swallows visible text.
		frame.HasUsageMetadata = false
		frame.UsageMetadata = dto.GeminiUsageMetadata{}
		if len(frame.Candidates) == 1 {
			candidate := &frame.Candidates[0]
			// Intermediate Gemini frames have no Chat finish reason.
			if reason := candidate.FinishReason; reason != nil && (*reason == "" || *reason == "FINISH_REASON_UNSPECIFIED") {
				candidate.FinishReason = nil
			}
			var thoughts, plain []dto.GeminiPart
			for _, p := range candidate.Content.Parts {
				if p.Thought {
					thoughts = append(thoughts, p)
				} else {
					plain = append(plain, p)
				}
			}
			if len(thoughts) > 0 && len(plain) > 0 {
				thought := dto.GeminiChatCandidate{Index: candidate.Index, Content: dto.GeminiChatContent{Role: "model", Parts: thoughts}}
				if !s.emit("", &dto.GeminiChatResponse{Candidates: []dto.GeminiChatCandidate{thought}}) {
					return false
				}
				candidate.Content.Parts = plain
			}
		}
	} else if s.firstUsage != nil && s.currentUsage != nil && frame.HasUsageMetadata {
		// Use the complete snapshot even if the current frame contains only
		// the output count, or was rewritten to remove an overlapping prefix.
		total := combineGeminiUsage(s.firstUsage, s.currentUsage)
		if total.BillingUsage != nil {
			raw, _ = sjson.Set(raw, "usageMetadata", total.BillingUsage.GeminiUsageMetadata)
		}
	}
	return s.emit(raw, frame)
}

func (s *recoveryStream) frame(raw string, frame *dto.GeminiChatResponse, sr *helper.StreamResult) bool {
	if err := gjson.Get(raw, "error"); err.Exists() && err.Type != gjson.Null {
		// Only transient server failures are eligible for one more call. Do
		// not spin on rate limits, rejected prompts or unknown error types.
		code := err.Get("code").Int()
		s.leg.skip = s.leg.skip || code < 500 || code >= 600
		s.leg.streamError = true
		sr.Stop(errors.New("Gemini upstream error event"))
		return true
	}
	original := s.leg.observe(frame)
	if s.leg.reason != "" {
		s.report.FinishReason = s.leg.reason
	}
	if s.sentTerminal && s.info.RelayFormat == types.RelayFormatOpenAI {
		return true
	}
	if !s.leg.plainText() || s.info.PerformanceBusinessRejection {
		s.sentTerminal = s.info.PerformanceBusinessRejection || s.leg.reason != ""
		if s.info.PerformanceBusinessRejection && len(frame.Candidates) == 0 && s.info.RelayFormat == types.RelayFormatOpenAI {
			return s.send(`{"candidates":[{"finishReason":"SAFETY"}]}`, nil)
		}
		return s.send(raw, frame)
	}
	if len(frame.Candidates) == 0 {
		if s.info.RelayFormat == types.RelayFormatGemini {
			return s.send(raw, frame)
		}
		return true
	}
	text := original
	if s.previous != "" {
		var wait bool
		text, wait = textrecovery.TrimRepeatedPrefix(s.previous, s.overlap+text, s.leg.reason != "")
		if wait {
			s.overlap = text
			// Wait on visible text only. Thoughts, signatures and native
			// metadata still belong to this frame.
			if original != "" {
				return s.send(replaceVisible(raw, ""), nil)
			}
			return s.send(raw, frame)
		}
		s.previous, s.overlap = "", ""
	}
	terminal := s.leg.reason != ""
	deferEnd := terminal && s.firstUsage == nil && s.action(s.leg, 0) != ""
	if s.firstUsage != nil && strings.TrimSpace(text) != "" {
		s.addedText = true
	}
	var hit bool
	text, s.pending, hit = stopAt(s.pending+text, s.stops, terminal && !deferEnd)
	if text != original {
		raw = replaceVisible(raw, text)
		frame = nil
	}
	s.markText(text)
	if hit {
		s.report.LocalStop = true
		s.sentTerminal = true
		sr.Done()
		raw = stoppedResponse(raw)
		frame = nil
	} else if deferEnd {
		s.deferred = raw
		s.deferredText = text
		return true
	} else if terminal {
		if s.leg.reason == "STOP" && s.firstUsage != nil && !s.addedText {
			// An empty or entirely echoed continuation made no progress.
			// Preserve any buffered suffix and thoughts without claiming STOP.
			raw, _ = sjson.Delete(raw, "candidates.0.finishReason")
			return s.send(raw, nil)
		}
		s.sentTerminal = true
	}
	return s.send(raw, frame)
}
