// Package textrecovery shares bounded text continuation helpers across adaptors.
package textrecovery

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Missing punctuation alone is common in chat, headings and code. Only act
// on a narrow set of unfinished clauses, and only with explicit opt-in.
func LooksInterrupted(text string) bool {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) < 12 || strings.Contains(text, "```") {
		return false
	}
	for _, ending := range []string{"，", "、", ",", "缓缓地", "轻轻地", "然后", "但是", "因为", "所以", "正准备", "正要", "仿佛"} {
		if strings.HasSuffix(text, ending) {
			return true
		}
	}
	last := strings.LastIndexAny(text, " \t\n")
	if last >= 0 {
		switch strings.ToLower(text[last+1:]) {
		case "and", "but", "because", "although", "while", "with", "the":
			return true
		}
	}
	return false
}

func ContinuationPrompt(text string) string {
	switch {
	case strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }):
		return "从上一条回复中断处接着写，只输出缺失的后文。保持原有语言、角色、视角和文风，不要重复前文、添加开场白或替用户发言。"
	default:
		return "Continue exactly where the previous reply stopped. Keep its language, role, point of view and style. Output only the missing continuation, without repeating text, adding a preface or speaking for the user."
	}
}

// Wait only while a longer overlap is possible. Bound both the suffix and
// the amount held across SSE frames, even for highly repetitive generations.
func TrimRepeatedPrefix(previous, next string, final bool) (string, bool) {
	const maxOverlap = 16 << 10
	if len(previous) > maxOverlap {
		previous = previous[len(previous)-maxOverlap:]
		for len(previous) > 0 && !utf8.RuneStart(previous[0]) {
			previous = previous[1:]
		}
	}
	if previous == "" {
		return next, false
	}
	if !final && len(next) < len(previous) && strings.Contains(previous[:len(previous)-1], next) {
		return next, true
	}
	n := overlapBytes(previous, next)
	if n == 0 {
		return next, false
	}
	overlap := next[:n]
	// Repeated laughter, formatting and punctuation can be intentional.
	first, _ := utf8.DecodeRuneInString(overlap)
	if !strings.ContainsFunc(overlap, func(r rune) bool { return r != first }) ||
		!strings.ContainsFunc(overlap, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return next, false
	}
	// Never remove a fragment from inside a Latin word, e.g. "the" + "hero".
	left, _ := utf8.DecodeLastRuneInString(previous[:len(previous)-n])
	if unicode.Is(unicode.Latin, first) && unicode.Is(unicode.Latin, left) {
		return next, false
	}
	last, _ := utf8.DecodeLastRuneInString(overlap)
	if unicode.Is(unicode.Latin, last) {
		if !final && len(next) == n {
			return next, true
		}
		right, _ := utf8.DecodeRuneInString(next[n:])
		if unicode.Is(unicode.Latin, right) {
			return next, false
		}
	}
	return next[n:], false
}

// KMP prefix lengths find the longest exact suffix/prefix match in linear
// time, including multi-paragraph replies and repeated prefixes.
func overlapBytes(previous, next string) int {
	n := min(len(previous), len(next))
	if n == 0 {
		return 0
	}
	prefix := make([]int, n)
	advance := func(matched int, b byte) int {
		for matched > 0 && next[matched] != b {
			matched = prefix[matched-1]
		}
		if next[matched] == b {
			matched++
		}
		return matched
	}
	for i := 1; i < n; i++ {
		prefix[i] = advance(prefix[i-1], next[i])
	}
	matched := 0
	for i := len(previous) - n; i < len(previous); i++ {
		matched = advance(matched, previous[i])
	}
	return matched
}

// A stop may straddle two frames or even the seam between two requests.
// Hold only a suffix that can still become a complete stop string.
func StopAt(s string, stops []string, final bool) (output, pending string, matched string) {
	end, hold := len(s), 0
	for _, stop := range stops {
		if stop == "" {
			continue
		}
		if i := strings.Index(s, stop); i >= 0 {
			if i < end {
				end, matched = i, stop
			}
			continue
		}
		if !final {
			for i := min(len(s), len(stop)-1); i > hold; i-- {
				if strings.HasSuffix(s, stop[:i]) {
					hold = i
					break
				}
			}
		}
	}
	if end < len(s) {
		return s[:end], "", matched
	}
	return s[:end-hold], s[end-hold:], ""
}
