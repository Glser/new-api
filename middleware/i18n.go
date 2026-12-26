package middleware

import (
	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
)

// I18n middleware detects and sets the language preference for the request
func I18n() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(string(constant.ContextKeyLanguage), i18n.StatedLang(c))
		c.Next()
	}
}
