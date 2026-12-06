package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/repository"
)

// SellerRequired restricts seller-only endpoints (AI seller scoring, product
// clip uploads) to active seller or admin accounts.
type SellerRequired struct {
	users repository.UserRepository
}

func NewSellerRequired(users repository.UserRepository) *SellerRequired {
	return &SellerRequired{users: users}
}

func (m *SellerRequired) Handle() gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := GetPrincipal(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			c.Abort()
			return
		}
		role := strings.TrimSpace(principal.Role)
		if m != nil && m.users != nil {
			user, err := m.users.GetByID(c.Request.Context(), strings.TrimSpace(principal.UserID))
			if err != nil || user.UserID == "" {
				c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
				c.Abort()
				return
			}
			if !strings.EqualFold(strings.TrimSpace(user.Status), "active") && strings.TrimSpace(user.Status) != "" {
				c.JSON(http.StatusForbidden, gin.H{"error": "account is not active"})
				c.Abort()
				return
			}
			if strings.TrimSpace(user.Role) != "" {
				role = strings.TrimSpace(user.Role)
			}
		}
		if !strings.EqualFold(role, "seller") && !strings.EqualFold(role, "admin") {
			c.JSON(http.StatusForbidden, gin.H{"error": "seller role is required"})
			c.Abort()
			return
		}
		c.Next()
	}
}
