package i18n

import (
	"embed"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
	"gopkg.in/yaml.v3"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

const (
	LangZhCN    = common.LangZhCN
	LangEn      = common.LangEn
	DefaultLang = LangEn
)

//go:embed locales/zh-CN.yaml locales/en.yaml
var localeFS embed.FS

var localizers = make(map[string]*i18n.Localizer)

// Init loads exactly one catalog per supported language.
func Init() error { return loadCatalogs() }

var loadCatalogs = sync.OnceValue(func() error {
	bundle := i18n.NewBundle(language.English)
	bundle.RegisterUnmarshalFunc("yaml", yaml.Unmarshal)
	for _, lang := range SupportedLanguages() {
		if _, err := bundle.LoadMessageFileFS(localeFS, "locales/"+lang+".yaml"); err != nil {
			return err
		}
	}
	for _, lang := range SupportedLanguages() {
		localizers[lang] = i18n.NewLocalizer(bundle, lang)
	}
	common.TranslateMessage = T
	return nil
})

func GetLocalizer(lang string) *i18n.Localizer {
	return localizers[normalizeLang(lang)]
}

// T translates a message key in the language the reader of the request stated
func T(c *gin.Context, key string, args ...map[string]any) string {
	return Translate(StatedLang(c), key, args...)
}

// Translate respects explicit preferences and the site default. Without
// either, wallet errors use Simplified Chinese and other messages use English.
func Translate(lang, key string, args ...map[string]any) string {
	if strings.TrimSpace(lang) == "" {
		lang = common.DefaultLanguage
		if lang == "" && (key == MsgQuotaUserInsufficient || key == MsgQuotaPreConsumeInsufficient) {
			lang = LangZhCN
		}
	}
	loc := GetLocalizer(lang)

	config := &i18n.LocalizeConfig{
		MessageID: key,
	}

	if len(args) > 0 && args[0] != nil {
		config.TemplateData = args[0]
	}

	msg, err := loc.Localize(config)
	if err != nil {
		// Return key as fallback if translation not found
		return key
	}
	return msg
}

// userLangLoaderFunc is a function that loads user language from database/cache
// It's set by the model package to avoid circular imports
var userLangLoaderFunc func(userId int) string

// SetUserLangLoader sets the function to load user language (called from model package)
func SetUserLangLoader(loader func(userId int) string) {
	userLangLoaderFunc = loader
}

// StatedLang prefers the account setting, then the request header. Leave
// an absent preference empty so callers can apply the appropriate default.
func StatedLang(c *gin.Context) string {
	if c == nil {
		return ""
	}
	settings, loaded := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
	lang := settings.Language
	// A loaded setting with no language needs no extra cache or database read.
	if !loaded && userLangLoaderFunc != nil {
		if id := c.GetInt("id"); id > 0 {
			lang = userLangLoaderFunc(id)
		}
	}
	if strings.TrimSpace(lang) != "" {
		return normalizeLang(lang)
	}
	if lang := c.GetString(string(constant.ContextKeyLanguage)); lang != "" {
		return normalizeLang(lang)
	}
	return ParseAcceptLanguage(c.GetHeader("Accept-Language"))
}

// ParseAcceptLanguage returns the first language of an Accept-Language header,
// or "" when the header is absent or states no preference ("*").
func ParseAcceptLanguage(header string) string {
	first, _, _ := strings.Cut(header, ",")
	first, _, _ = strings.Cut(first, ";")
	first = strings.TrimSpace(first)
	if first == "" || first == "*" {
		return ""
	}
	return normalizeLang(first)
}

func normalizeLang(lang string) string {
	if matched := common.MatchLanguage(lang); matched != "" {
		return matched
	}
	return DefaultLang
}

// InterfaceLanguage uses the same preference codes as the web console.
func InterfaceLanguage(lang string) string {
	if strings.TrimSpace(lang) == "" {
		return ""
	}
	if normalizeLang(lang) == LangZhCN {
		return "zhCN"
	}
	return LangEn
}

func SupportedLanguages() []string {
	return []string{LangZhCN, LangEn}
}

func IsSupported(lang string) bool {
	return common.MatchLanguage(lang) != ""
}
