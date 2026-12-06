package middleware

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/repository"
	authservice "vngrocery/internal/service/auth"
)

const principalContextKey = "auth.principal"

type AuthRequired struct {
	verifier authservice.Verifier
	users    repository.UserRepository
}

func NewAuthRequired(verifier authservice.Verifier) *AuthRequired {
	return &AuthRequired{verifier: verifier}
}

// SetUserRepository enables live account-status & role checks on every
// authenticated request so suspended/deleted or demoted accounts lose access
// immediately instead of waiting for JWT expiry.
func (m *AuthRequired) SetUserRepository(users repository.UserRepository) {
	m.users = users
}

func (m *AuthRequired) Handle() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := extractBearerToken(c.GetHeader("Authorization"))
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": err.Error(),
			})
			c.Abort()
			return
		}

		principal, err := m.verifier.Verify(c.Request.Context(), token)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, authservice.ErrUnauthorized) {
				status = http.StatusUnauthorized
			}

			c.JSON(status, gin.H{
				"error": err.Error(),
			})
			c.Abort()
			return
		}

		if m.users != nil && strings.TrimSpace(principal.UserID) != "" {
			user, userErr := m.users.GetByID(c.Request.Context(), strings.TrimSpace(principal.UserID))
			if userErr != nil || user.UserID == "" {
				c.JSON(http.StatusUnauthorized, gin.H{"error": "account not found"})
				c.Abort()
				return
			}
			if status := strings.TrimSpace(user.Status); status != "" && !strings.EqualFold(status, "active") {
				c.JSON(http.StatusForbidden, gin.H{"error": "account is not active"})
				c.Abort()
				return
			}
			if role := strings.TrimSpace(user.Role); role != "" {
				principal.Role = role
			}
		}

		c.Set(principalContextKey, principal)
		c.Next()
	}
}

// Optional populates the principal when a valid Bearer token is sent and
// otherwise lets the request proceed as an unauthenticated guest.
func (m *AuthRequired) Optional() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := extractBearerToken(c.GetHeader("Authorization"))
		if err == nil && m != nil && m.verifier != nil {
			if principal, verifyErr := m.verifier.Verify(c.Request.Context(), token); verifyErr == nil {
				if m.users != nil && strings.TrimSpace(principal.UserID) != "" {
					if user, userErr := m.users.GetByID(c.Request.Context(), strings.TrimSpace(principal.UserID)); userErr == nil && user.UserID != "" {
						if status := strings.TrimSpace(user.Status); status != "" && !strings.EqualFold(status, "active") {
							c.Next()
							return
						}
						if role := strings.TrimSpace(user.Role); role != "" {
							principal.Role = role
						}
					}
				}
				c.Set(principalContextKey, principal)
			}
		}
		c.Next()
	}
}

func GetPrincipal(c *gin.Context) (authservice.Principal, bool) {
	value, ok := c.Get(principalContextKey)
	if !ok {
		return authservice.Principal{}, false
	}

	principal, ok := value.(authservice.Principal)
	return principal, ok
}

func extractBearerToken(header string) (string, error) {
	if strings.TrimSpace(header) == "" {
		return "", authservice.ErrUnauthorized
	}

	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", authservice.ErrUnauthorized
	}

	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", authservice.ErrUnauthorized
	}

	return token, nil
}
