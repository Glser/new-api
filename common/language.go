package common

import "strings"

const (
	LangZhCN = "zh-CN"
	LangEn   = "en"
)

// MatchLanguage maps browser tags and saved interface codes to the two
// supported languages. An empty result lets the caller choose its default.
func MatchLanguage(value string) string {
	tag := strings.ToLower(strings.TrimSpace(value))
	base, _, _ := strings.Cut(strings.ReplaceAll(tag, "_", "-"), "-")
	switch base {
	case "zh", "zhcn", "zhtw":
		return LangZhCN
	case "en":
		return LangEn
	default:
		return ""
	}
}
