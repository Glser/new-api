package claude

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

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

// Each upstream stream has its own cumulative usage. The downstream stream
// keeps the original message ID and a single sequence of content indexes.
type streamLeg struct {
	state                               ClaudeResponseInfo
	reason, delta, stop                 string
	started, unsafe, transient, invalid bool
	stopSequence                        bool
}

type recoveryStream struct {
	*claudeRecovery
	c                                   *gin.Context
	client                              *ClaudeResponseInfo
	started, failed, second, added      bool
	open                                string
	index                               int
	visible                             strings.Builder
	previous, overlap, pending, matched string
}

func (s *recoveryStream) send(frame dto.ClaudeResponse, raw string) {
	if s.failed {
		return
	}
	if handleClaudeStreamFrame(s.c, s.info, s.client, frame, raw, true) != nil || s.c.IsAborted() {
		s.failed = true
	}
}

func (s *recoveryStream) emit(raw string) {
	var frame dto.ClaudeResponse
	if common.UnmarshalJsonStr(raw, &frame) != nil {
		s.failed = true
		return
	}
	s.send(frame, raw)
}

func (s *recoveryStream) closeBlock() {
	if s.open != "" {
		s.emit(fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, s.index))
		s.open = ""
	}
}

func (s *recoveryStream) writeText(text string, final bool) {
	if s.matched != "" {
		return
	}
	if s.previous != "" {
		trimmed, wait := trimClaudeOverlap(s.previous, s.overlap+text, final)
		if wait {
			s.overlap = trimmed
			return
		}
		s.previous, s.overlap, text = "", "", trimmed
	}
	if s.second && strings.TrimSpace(text) != "" {
		s.added = true
	}
	text, s.pending, s.matched = textrecovery.StopAt(s.pending+text, s.stops, final)
	if text == "" {
		return
	}
	s.markText(text)
	if s.open != "text" {
		s.closeBlock()
		s.index++
		s.open = "text"
		s.emit(fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"text","text":""}}`, s.index))
	}
	raw, _ := common.Marshal(gin.H{"type": "content_block_delta", "index": s.index, "delta": gin.H{"type": "text_delta", "text": text}})
	s.emit(string(raw))
}

// Keep only an ambiguous stop suffix, an overlap prefix and the pending
// terminal. Ordinary text is delivered immediately, including on the retry.
func (s *recoveryStream) frame(leg *streamLeg, f dto.ClaudeResponse, raw string) {
	if f.Type == "error" || f.Error != nil {
		kind := gjson.Get(raw, "error.type").String()
		leg.transient = kind == "overloaded_error" || kind == "api_error" || kind == "timeout_error"
		if isClaudeRejection(kind) || isClaudeRejection(gjson.Get(raw, "error.code").String()) {
			maybeMarkClaudeRefusal(s.c, s.info, "content_filter")
			leg.transient = false
		}
		leg.invalid = true
		return
	}
	if f.StopReason != "" {
		// Non-standard top-level reasons must also suppress a replay.
		leg.unsafe = true
		maybeMarkClaudeRefusal(s.c, s.info, f.StopReason)
	}
	if f.Type == "ping" {
		s.send(f, raw)
		return
	}
	if f.Type == "message_start" {
		if leg.started || f.Message == nil {
			leg.invalid = true
			return
		}
		leg.started = true
		if f.Message.StopReason != nil && *f.Message.StopReason != "" || hasServerTools(f.Message.Usage) {
			leg.unsafe = true
		}
	} else if !leg.started {
		leg.invalid = true
		return
	}
	FormatClaudeResponseInfo(&f, nil, &leg.state)
	switch f.Type {
	case "message_start":
		if !s.started {
			s.started = true
			s.send(f, raw)
		}
	case "message_delta":
		// A usage-only snapshot must not erase an earlier stop reason.
		reason := ""
		if f.Delta != nil && f.Delta.StopReason != nil {
			reason = *f.Delta.StopReason
		}
		if effective := claudeStopReason(reason, gjson.Get(raw, "delta.stop_details")); effective != reason {
			reason = effective
			raw, _ = sjson.Set(raw, "delta.stop_reason", reason)
		}
		if reason != "" && !isClaudeRejection(leg.reason) {
			leg.delta = raw
			leg.reason = reason
			maybeMarkClaudeRefusal(s.c, s.info, leg.reason)
		} else if leg.reason != "" && f.Usage != nil {
			leg.delta = patchCombinedUsage(leg.delta, leg.state.Usage)
		}
		if gjson.Get(raw, "delta.stop_sequence").String() != "" {
			leg.stopSequence = true
		}
		if hasServerTools(f.Usage) {
			leg.unsafe = true
		}
	case "message_stop":
		leg.stop = raw
	case "content_block_start":
		if f.ContentBlock == nil || f.Index == nil {
			leg.invalid = true
			return
		}
		b := f.ContentBlock
		if b.Type != "text" && b.Type != "thinking" && b.Type != "redacted_thinking" || hasCitations(b) {
			leg.unsafe = true
		}
		if !s.second {
			s.closeBlock()
			s.index, s.open = *f.Index, b.Type
		}
		if b.Type == "text" && !leg.unsafe {
			text := b.GetText()
			leg.state.ResponseText.WriteString(text)
			if !s.second {
				s.visible.WriteString(text)
				if text != "" {
					raw, _ = sjson.Set(raw, "content_block.text", "")
					b.SetText("")
				}
				s.send(f, raw)
			}
			if text != "" {
				s.writeText(text, false)
			}
		} else if !s.second {
			s.send(f, raw)
		}
	case "content_block_delta":
		if f.Delta == nil {
			leg.invalid = true
			return
		}
		switch f.Delta.Type {
		case "text_delta":
			if !leg.unsafe {
				text := f.Delta.GetText()
				if !s.second {
					s.visible.WriteString(text)
					// With no stop sequences the original delta is already
					// safe to send, including any vendor-specific fields.
					if s.open == "text" && len(s.stops) == 0 {
						s.markText(text)
						s.send(f, raw)
						return
					}
				}
				s.writeText(text, false)
				return
			}
		case "thinking_delta", "signature_delta":
		default:
			leg.unsafe = true
		}
		if !s.second {
			s.send(f, raw)
		}
	case "content_block_stop":
		// Hold the final text block open across a seam. Additional
		// thinking blocks from a second message do not belong in it.
		if !s.second && (s.open != "text" || leg.unsafe) {
			s.open = ""
			s.send(f, raw)
		}
	default:
		leg.unsafe = true
		if !s.second {
			s.send(f, raw)
		}
	}
}

func (s *recoveryStream) scan(resp *http.Response, promptEstimate int) *streamLeg {
	leg := &streamLeg{state: ClaudeResponseInfo{Usage: &dto.Usage{}}}
	helper.StreamScannerHandler(s.c, resp, s.info, func(raw string, sr *helper.StreamResult) {
		var f dto.ClaudeResponse
		if common.UnmarshalJsonStr(raw, &f) != nil {
			leg.invalid = true
			leg.transient = leg.started && !strings.Contains(raw, `"error"`)
		} else {
			s.frame(leg, f, raw)
		}
		if s.failed || leg.invalid || s.matched != "" || leg.stop != "" {
			sr.Done()
		}
	})
	status := s.info.StreamStatus
	status.RequireTerminal()
	if s.failed || s.c.Request.Context().Err() != nil || status.EndReason == relaycommon.StreamEndReasonClientGone || status.EndReason == relaycommon.StreamEndReasonPingFail {
		status.MarkCancelled()
		s.failed = true
	}
	if status.EndReason == relaycommon.StreamEndReasonPanic {
		leg.invalid = true
	}
	if leg.started && (leg.state.ResponseText.Len() > 0 || dto.HasOpenAIUsageTokens(leg.state.Usage)) {
		if leg.reason == "" {
			leg.state.Done = false
		}
		completeClaudeUsage(s.c, s.info, &leg.state, promptEstimate)
	}
	return leg
}

func (s *recoveryStream) fail() {
	status, payload := s.failure()
	s.info.StreamStatus.MarkFailed(payload.Error.Code, payload.Error.Type, status)
	if s.info.RelayFormat == types.RelayFormatClaude {
		raw, _ := common.Marshal(payload)
		_ = helper.NamedEventData(s.c, "error", string(raw))
	} else {
		_ = helper.ObjectData(s.c, payload)
	}
}

func (g *claudeRecovery) stream(c *gin.Context, resp *http.Response, client *ClaudeResponseInfo) *dto.Usage {
	s := &recoveryStream{claudeRecovery: g, c: c, client: client, index: -1}
	first := s.scan(resp, g.info.GetEstimatePromptTokens())
	usage := first.state.Usage
	recordClaudeInitial(g.report, first.reason, usage.CompletionTokens)
	g.report.FirstVisibleChars = utf8.RuneCountInString(s.visible.String())
	if s.failed {
		g.skip("cancelled")
		return usage
	}
	leg := first
	switch {
	case g.info.PerformanceBusinessRejection:
		g.skip("upstream_refusal")
	case first.stopSequence:
		g.skip("stop_sequence")
	case first.unsafe:
		g.skip("unsupported_response")
	case first.invalid && !first.transient:
		g.skip("upstream_error")
	case s.matched == "":
		text := s.visible.String()
		if next, cancel := g.follow(c, text, first.reason, usage.CompletionTokens, first.transient); next != nil {
			defer cancel()
			s.second = true
			if g.report.Action == "context" {
				s.previous = text
			}
			leg = s.scan(next, g.promptEstimate(text))
			usage = g.combine(usage, leg.state.Usage)
			if s.failed {
				return usage
			}
		}
	}
	if c.Request.Context().Err() != nil {
		g.info.StreamStatus.MarkCancelled()
		return usage
	}
	s.writeText("", true)
	s.closeBlock()
	if s.failed {
		g.info.StreamStatus.MarkCancelled()
		return usage
	}
	noProgress := !s.added && s.matched == "" && !isClaudeRejection(leg.reason) && leg.reason != "stop_sequence"
	if s.second && noProgress && !g.info.PerformanceBusinessRejection {
		// An optional continuation that failed or only echoed the prompt
		// must not replace a valid original terminal.
		leg = first
	}
	if s.matched != "" {
		leg = &streamLeg{reason: "stop_sequence", delta: `{"type":"message_delta","delta":{"stop_reason":"stop_sequence"}}`}
		leg.delta, _ = sjson.Set(leg.delta, "delta.stop_sequence", s.matched)
	} else if !s.started || leg.invalid || leg.reason == "" || s.second && leg != first && leg.unsafe ||
		g.report.Action == "retry" && noProgress {
		s.fail()
		return usage
	}
	if s.second || s.matched != "" {
		leg.delta = patchCombinedUsage(leg.delta, usage)
		g.finish(leg.reason, s.matched, s.added || leg.reason == "stop_sequence")
	}
	// message_delta with an explicit reason is authoritative even when
	// only the trailing message_stop was lost in transport.
	s.emit(leg.delta)
	if leg.stop == "" {
		leg.stop = `{"type":"message_stop"}`
	}
	s.emit(leg.stop)
	if s.failed {
		g.info.StreamStatus.MarkCancelled()
		return usage
	}
	if leg.reason == "max_tokens" || leg.reason == "model_context_window_exceeded" {
		g.info.StreamStatus.MarkIncomplete(leg.reason)
	} else {
		g.info.StreamStatus.MarkCompleted()
	}
	client.Usage = usage
	sendClaudeFinal(c, g.info, client)
	return usage
}
