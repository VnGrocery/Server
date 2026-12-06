package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/api/idtoken"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
)

var (
	ErrInvalidCredentials  = errors.New("invalid credentials")
	ErrEmailTaken          = errors.New("email is already registered")
	ErrAccountDeleted      = errors.New("account is deleted")
	ErrAdminRequired       = errors.New("chỉ tài khoản quản trị viên (admin) mới được phép đăng nhập trang quản trị")
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
	ErrInvalidResetToken   = errors.New("invalid password reset token")
	ErrVersionConflict     = errors.New("version conflict")
)

const (
	AccountStatusActive            = "active"
	AccountStatusDeleted           = "deleted"
	RefreshTokenStatusActive       = "active"
	RefreshTokenStatusRevoked      = "revoked"
	PasswordResetTokenStatusActive = "active"
	PasswordResetTokenStatusUsed   = "used"
)

type AccountService struct {
	authUsers        repository.AuthUserRepository
	users            repository.UserRepository
	refreshTokens    repository.RefreshTokenRepository
	passwordResets   repository.PasswordResetTokenRepository
	keys             AccountKeyStore
	audit            AuditLogger
	googleTokens     GoogleTokenValidator
	jwt              Issuer
	jwtTTL           time.Duration
	refreshTTL       time.Duration
	passwordResetTTL time.Duration
	googleClientID   string
	bootstrapAdmins  map[string]struct{}
}

type AccountKey struct {
	PublicKey  string
	Algorithm  string
	VaultPath  string
	PrivateKey string
}

type AccountKeyStore interface {
	CreateAccountKey(ctx context.Context, userID string) (AccountKey, error)
	DeleteAccountKey(ctx context.Context, vaultPath string) error
}

type GoogleIdentity struct {
	Subject string
	Email   string
}

type GoogleTokenValidator interface {
	Validate(ctx context.Context, idToken, audience string) (GoogleIdentity, error)
}

type AuditLogger interface {
	Log(ctx context.Context, input audit.Input) error
}

type DeleteResult struct {
	UserID string
	Status string
}

type UpdateProfileInput struct {
	UserID          string
	ExpectedVersion int
	DisplayName     string
	FirstName       string
	LastName        string
}

type AuthResult struct {
	AccessToken  string
	RefreshToken string
	Principal    Principal
	DisplayName  string
	FirstName    string
	LastName     string
	PublicKey    string
	Version      int
}

type PasswordResetResult struct {
	ResetToken string
}

type googleTokenValidator struct{}

func (googleTokenValidator) Validate(ctx context.Context, idToken, audience string) (GoogleIdentity, error) {
	payload, err := idtoken.Validate(ctx, idToken, audience)
	if err != nil {
		return GoogleIdentity{}, err
	}

	email, _ := payload.Claims["email"].(string)
	return GoogleIdentity{
		Subject: payload.Subject,
		Email:   email,
	}, nil
}

func NewAccountService(authUsers repository.AuthUserRepository, users repository.UserRepository, refreshTokens repository.RefreshTokenRepository, passwordResets repository.PasswordResetTokenRepository, keys AccountKeyStore, auditLogger AuditLogger, googleTokens GoogleTokenValidator, jwt Issuer, jwtTTL, refreshTTL time.Duration, googleClientID string, bootstrapAdminEmails ...string) *AccountService {
	if googleTokens == nil {
		googleTokens = googleTokenValidator{}
	}
	if refreshTTL <= 0 {
		refreshTTL = 30 * 24 * time.Hour
	}
	return &AccountService{
		authUsers:        authUsers,
		users:            users,
		refreshTokens:    refreshTokens,
		passwordResets:   passwordResets,
		keys:             keys,
		audit:            auditLogger,
		googleTokens:     googleTokens,
		jwt:              jwt,
		jwtTTL:           jwtTTL,
		refreshTTL:       refreshTTL,
		passwordResetTTL: time.Hour,
		googleClientID:   googleClientID,
		bootstrapAdmins:  normalizeBootstrapAdmins(bootstrapAdminEmails),
	}
}

func (s *AccountService) Register(ctx context.Context, email, password, displayName, firstName, lastName string) (AuthResult, error) {
	emailLower := strings.ToLower(strings.TrimSpace(email))
	if emailLower == "" || password == "" {
		return AuthResult{}, fmt.Errorf("%w: email and password are required", ErrInvalidCredentials)
	}
	if len(password) < 8 {
		return AuthResult{}, fmt.Errorf("%w: password must be at least 8 characters", ErrInvalidCredentials)
	}

	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.keys == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	existing, err := s.authUsers.GetByEmail(ctx, emailLower)
	if err == nil && existing.UserID != "" {
		return AuthResult{}, ErrEmailTaken
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return AuthResult{}, fmt.Errorf("failed to hash password: %w", err)
	}

	userID := s.authUsers.NewUserID()
	now := time.Now().UTC()
	role := s.roleForNewUser(emailLower)
	key, err := s.keys.CreateAccountKey(ctx, userID)
	if err != nil {
		return AuthResult{}, fmt.Errorf("failed to create account key: %w", err)
	}

	authUser := domain.AuthUser{
		UserID:       userID,
		EmailLower:   emailLower,
		PasswordHash: string(passwordHash),
		Providers:    []string{"password"},
		Status:       AccountStatusActive,
		Version:      1,
		PublicKey:    key.PublicKey,
		KeyAlgorithm: key.Algorithm,
		VaultKeyPath: key.VaultPath,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := s.authUsers.Save(ctx, authUser); err != nil {
		s.cleanupAccountKey(ctx, key.VaultPath)
		return AuthResult{}, err
	}

	firstName = strings.TrimSpace(firstName)
	lastName = strings.TrimSpace(lastName)
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = strings.TrimSpace(strings.Join([]string{lastName, firstName}, " "))
	}

	user := domain.User{
		UserID:      userID,
		Email:       emailLower,
		DisplayName: displayName,
		FirstName:   firstName,
		LastName:    lastName,
		Role:        role,
		Status:      AccountStatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.users.Save(ctx, user); err != nil {
		// Roll back partial auth_users row so the email is not permanently
		// locked out on transient users-save errors.
		authUser.Status = AccountStatusDeleted
		authUser.EmailLower = ""
		authUser.UpdatedAt = time.Now().UTC()
		_ = s.authUsers.Save(ctx, authUser)
		s.cleanupAccountKey(ctx, key.VaultPath)
		return AuthResult{}, err
	}
	if err := s.logAccountCreated(ctx, authUser); err != nil {
		return AuthResult{}, err
	}

	principal := Principal{UserID: userID, Email: emailLower, Role: role}
	return s.issueAuthResult(ctx, principal, key.PublicKey, user)
}

func (s *AccountService) Login(ctx context.Context, email, password string) (AuthResult, error) {
	emailLower := strings.ToLower(strings.TrimSpace(email))
	if emailLower == "" || password == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByEmail(ctx, emailLower)
	if err != nil || authUser.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if authUser.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}
	if authUser.PasswordHash == "" {
		return AuthResult{}, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(authUser.PasswordHash), []byte(password)); err != nil {
		return AuthResult{}, ErrInvalidCredentials
	}

	user, err := s.users.GetByID(ctx, authUser.UserID)
	if err != nil || user.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}

	principal := Principal{UserID: authUser.UserID, Email: emailLower, Role: user.Role}
	return s.issueAuthResult(ctx, principal, authUser.PublicKey, user)
}

// AdminLogin authenticates an administrator for the web admin console and
// rejects non-admin accounts before issuing any access or refresh token.
func (s *AccountService) AdminLogin(ctx context.Context, email, password string) (AuthResult, error) {
	emailLower := strings.ToLower(strings.TrimSpace(email))
	if emailLower == "" || password == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByEmail(ctx, emailLower)
	if err != nil || authUser.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if authUser.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}
	if authUser.PasswordHash == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(authUser.PasswordHash), []byte(password)); err != nil {
		return AuthResult{}, ErrInvalidCredentials
	}

	user, err := s.users.GetByID(ctx, authUser.UserID)
	if err != nil || user.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}
	if !strings.EqualFold(strings.TrimSpace(user.Role), "admin") {
		return AuthResult{}, ErrAdminRequired
	}

	principal := Principal{UserID: authUser.UserID, Email: emailLower, Role: user.Role}
	return s.issueAuthResult(ctx, principal, authUser.PublicKey, user)
}

func (s *AccountService) GoogleLogin(ctx context.Context, googleIDToken string) (AuthResult, error) {
	if strings.TrimSpace(googleIDToken) == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if s.googleClientID == "" {
		return AuthResult{}, fmt.Errorf("GOOGLE_CLIENT_ID is required for google login")
	}
	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.keys == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	payload, err := s.googleTokens.Validate(ctx, googleIDToken, s.googleClientID)
	if err != nil {
		return AuthResult{}, ErrInvalidCredentials
	}

	emailLower := strings.ToLower(strings.TrimSpace(payload.Email))
	googleSub := strings.TrimSpace(payload.Subject)
	if googleSub == "" {
		return AuthResult{}, ErrInvalidCredentials
	}

	authUser, err := s.authUsers.GetByGoogleSub(ctx, googleSub)
	if err != nil || authUser.UserID == "" {
		// Link to an existing active email account before creating a duplicate.
		if emailLower != "" {
			if byEmail, emailErr := s.authUsers.GetByEmail(ctx, emailLower); emailErr == nil && byEmail.UserID != "" {
				if byEmail.Status != AccountStatusActive {
					return AuthResult{}, ErrAccountDeleted
				}
				byEmail.GoogleSub = googleSub
				hasGoogle := false
				for _, p := range byEmail.Providers {
					if strings.EqualFold(p, "google") {
						hasGoogle = true
						break
					}
				}
				if !hasGoogle {
					byEmail.Providers = append(byEmail.Providers, "google")
				}
				byEmail.UpdatedAt = time.Now().UTC()
				if err := s.authUsers.Save(ctx, byEmail); err != nil {
					return AuthResult{}, err
				}
				authUser = byEmail
			}
		}
	}
	if authUser.UserID == "" {
		userID := s.authUsers.NewUserID()
		now := time.Now().UTC()
		role := s.roleForNewUser(emailLower)
		key, err := s.keys.CreateAccountKey(ctx, userID)
		if err != nil {
			return AuthResult{}, fmt.Errorf("failed to create account key: %w", err)
		}

		authUser = domain.AuthUser{
			UserID:       userID,
			EmailLower:   emailLower,
			GoogleSub:    googleSub,
			Providers:    []string{"google"},
			Status:       AccountStatusActive,
			Version:      1,
			PublicKey:    key.PublicKey,
			KeyAlgorithm: key.Algorithm,
			VaultKeyPath: key.VaultPath,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := s.authUsers.Save(ctx, authUser); err != nil {
			s.cleanupAccountKey(ctx, key.VaultPath)
			return AuthResult{}, err
		}
		if err := s.users.Save(ctx, domain.User{
			UserID:      userID,
			Email:       emailLower,
			DisplayName: "",
			Role:        role,
			Status:      AccountStatusActive,
			Version:     1,
			CreatedAt:   now,
			UpdatedAt:   now,
		}); err != nil {
			authUser.Status = AccountStatusDeleted
			authUser.EmailLower = ""
			authUser.GoogleSub = ""
			authUser.UpdatedAt = time.Now().UTC()
			_ = s.authUsers.Save(ctx, authUser)
			s.cleanupAccountKey(ctx, key.VaultPath)
			return AuthResult{}, err
		}
		if err := s.logAccountCreated(ctx, authUser); err != nil {
			return AuthResult{}, err
		}
	}
	if authUser.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}

	user, err := s.users.GetByID(ctx, authUser.UserID)
	if err != nil || user.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}

	principal := Principal{UserID: authUser.UserID, Email: emailLower, Role: user.Role}
	return s.issueAuthResult(ctx, principal, authUser.PublicKey, user)
}

func normalizeBootstrapAdmins(emails []string) map[string]struct{} {
	if len(emails) == 0 {
		return nil
	}
	result := make(map[string]struct{}, len(emails))
	for _, email := range emails {
		normalized := strings.ToLower(strings.TrimSpace(email))
		if normalized == "" {
			continue
		}
		result[normalized] = struct{}{}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func (s *AccountService) roleForNewUser(email string) string {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized != "" && s.bootstrapAdmins != nil {
		if _, ok := s.bootstrapAdmins[normalized]; ok {
			return "admin"
		}
	}
	return "user"
}

func (s *AccountService) Refresh(ctx context.Context, refreshToken string) (AuthResult, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return AuthResult{}, ErrInvalidRefreshToken
	}
	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	stored, err := s.refreshTokens.GetByTokenHash(ctx, hashRefreshToken(refreshToken))
	if err != nil || stored.TokenID == "" {
		return AuthResult{}, ErrInvalidRefreshToken
	}
	if stored.Status != RefreshTokenStatusActive || time.Now().UTC().After(stored.ExpiresAt) {
		return AuthResult{}, ErrInvalidRefreshToken
	}
	authUser, err := s.authUsers.GetByID(ctx, stored.UserID)
	if err != nil || authUser.UserID == "" {
		return AuthResult{}, ErrInvalidRefreshToken
	}
	if authUser.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}
	user, err := s.users.GetByID(ctx, stored.UserID)
	if err != nil || user.UserID == "" {
		return AuthResult{}, ErrInvalidRefreshToken
	}
	if user.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}

	// Rotate refresh tokens on use so a stolen token cannot be replayed after
	// the legitimate session has moved on.
	now := time.Now().UTC()
	stored.Status = RefreshTokenStatusRevoked
	stored.RevokedAt = &now
	stored.UpdatedAt = now
	if err := s.refreshTokens.Save(ctx, stored); err != nil {
		return AuthResult{}, err
	}

	return s.issueAuthResult(ctx, Principal{UserID: authUser.UserID, Email: authUser.EmailLower, Role: user.Role}, authUser.PublicKey, user)
}

func (s *AccountService) Logout(ctx context.Context, refreshToken string) error {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return ErrInvalidRefreshToken
	}
	if s.refreshTokens == nil {
		return fmt.Errorf("auth service is not configured")
	}

	stored, err := s.refreshTokens.GetByTokenHash(ctx, hashRefreshToken(refreshToken))
	if err != nil || stored.TokenID == "" {
		return ErrInvalidRefreshToken
	}
	if stored.Status == RefreshTokenStatusRevoked {
		return nil
	}

	now := time.Now().UTC()
	stored.Status = RefreshTokenStatusRevoked
	stored.RevokedAt = &now
	stored.UpdatedAt = now
	return s.refreshTokens.Save(ctx, stored)
}

func (s *AccountService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" || currentPassword == "" || newPassword == "" {
		return fmt.Errorf("%w: userId, currentPassword, and newPassword are required", ErrInvalidCredentials)
	}
	if len(newPassword) < 8 {
		return fmt.Errorf("%w: newPassword must be at least 8 characters", ErrInvalidCredentials)
	}
	if s.authUsers == nil {
		return fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByID(ctx, userID)
	if err != nil || authUser.UserID == "" {
		return ErrInvalidCredentials
	}
	if authUser.Status != AccountStatusActive {
		return ErrAccountDeleted
	}
	if authUser.PasswordHash == "" {
		return ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(authUser.PasswordHash), []byte(currentPassword)); err != nil {
		return ErrInvalidCredentials
	}

	return s.updatePassword(ctx, authUser, newPassword, "account.password_changed")
}

func (s *AccountService) RequestPasswordReset(ctx context.Context, email string) (PasswordResetResult, error) {
	emailLower := strings.ToLower(strings.TrimSpace(email))
	if emailLower == "" {
		return PasswordResetResult{}, fmt.Errorf("%w: email is required", ErrInvalidCredentials)
	}
	if s.authUsers == nil || s.passwordResets == nil {
		return PasswordResetResult{}, fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByEmail(ctx, emailLower)
	if err != nil || authUser.UserID == "" || authUser.Status != AccountStatusActive {
		return PasswordResetResult{}, ErrInvalidCredentials
	}

	resetToken, err := newRefreshToken()
	if err != nil {
		return PasswordResetResult{}, err
	}
	now := time.Now().UTC()
	if err := s.passwordResets.Save(ctx, domain.PasswordResetToken{
		TokenID:   uuid.NewString(),
		UserID:    authUser.UserID,
		TokenHash: hashSecret(resetToken),
		Status:    PasswordResetTokenStatusActive,
		ExpiresAt: now.Add(s.passwordResetTTL),
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return PasswordResetResult{}, err
	}

	return PasswordResetResult{ResetToken: resetToken}, nil
}

func (s *AccountService) ResetPassword(ctx context.Context, resetToken, newPassword string) error {
	resetToken = strings.TrimSpace(resetToken)
	if resetToken == "" || newPassword == "" {
		return fmt.Errorf("%w: resetToken and newPassword are required", ErrInvalidResetToken)
	}
	if len(newPassword) < 8 {
		return fmt.Errorf("%w: newPassword must be at least 8 characters", ErrInvalidCredentials)
	}
	if s.authUsers == nil || s.passwordResets == nil {
		return fmt.Errorf("auth service is not configured")
	}

	stored, err := s.passwordResets.GetByTokenHash(ctx, hashSecret(resetToken))
	if err != nil || stored.TokenID == "" {
		return ErrInvalidResetToken
	}
	if stored.Status != PasswordResetTokenStatusActive || time.Now().UTC().After(stored.ExpiresAt) {
		return ErrInvalidResetToken
	}
	authUser, err := s.authUsers.GetByID(ctx, stored.UserID)
	if err != nil || authUser.UserID == "" {
		return ErrInvalidResetToken
	}
	if authUser.Status != AccountStatusActive {
		return ErrAccountDeleted
	}

	if err := s.updatePassword(ctx, authUser, newPassword, "account.password_reset"); err != nil {
		return err
	}

	now := time.Now().UTC()
	stored.Status = PasswordResetTokenStatusUsed
	stored.UsedAt = &now
	stored.UpdatedAt = now
	return s.passwordResets.Save(ctx, stored)
}

func (s *AccountService) issueAuthResult(ctx context.Context, principal Principal, publicKey string, user domain.User) (AuthResult, error) {
	accessToken, err := s.jwt.IssueToken(principal, s.jwtTTL)
	if err != nil {
		return AuthResult{}, err
	}

	refreshToken, err := newRefreshToken()
	if err != nil {
		return AuthResult{}, err
	}
	now := time.Now().UTC()
	if err := s.refreshTokens.Save(ctx, domain.RefreshToken{
		TokenID:   uuid.NewString(),
		UserID:    principal.UserID,
		TokenHash: hashSecret(refreshToken),
		Status:    RefreshTokenStatusActive,
		ExpiresAt: now.Add(s.refreshTTL),
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		Principal:    principal,
		DisplayName:  strings.TrimSpace(user.DisplayName),
		FirstName:    strings.TrimSpace(user.FirstName),
		LastName:     strings.TrimSpace(user.LastName),
		PublicKey:    publicKey,
		Version:      user.Version,
	}, nil
}

func (s *AccountService) Me(ctx context.Context, userID string) (domain.User, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.User{}, ErrInvalidCredentials
	}
	if s.users == nil {
		return domain.User{}, fmt.Errorf("auth service is not configured")
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil || user.UserID == "" {
		return domain.User{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return domain.User{}, ErrAccountDeleted
	}
	return user, nil
}

func (s *AccountService) UpdateMe(ctx context.Context, input UpdateProfileInput) (domain.User, error) {
	userID := strings.TrimSpace(input.UserID)
	if userID == "" {
		return domain.User{}, fmt.Errorf("%w: userId is required", ErrInvalidCredentials)
	}
	if input.ExpectedVersion <= 0 {
		return domain.User{}, fmt.Errorf("%w: expectedVersion must be positive", ErrInvalidCredentials)
	}
	if s.users == nil {
		return domain.User{}, fmt.Errorf("auth service is not configured")
	}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil || user.UserID == "" {
		return domain.User{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return domain.User{}, ErrAccountDeleted
	}
	if user.Version != input.ExpectedVersion {
		return domain.User{}, ErrVersionConflict
	}

	firstName := strings.TrimSpace(input.FirstName)
	lastName := strings.TrimSpace(input.LastName)
	displayName := strings.TrimSpace(input.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(strings.Join([]string{lastName, firstName}, " "))
	}
	if firstName == "" && lastName == "" && displayName == "" {
		return domain.User{}, fmt.Errorf("%w: at least one profile field is required", ErrInvalidCredentials)
	}

	now := time.Now().UTC()
	user.FirstName = firstName
	user.LastName = lastName
	user.DisplayName = displayName
	user.Version++
	user.UpdatedAt = now
	if err := s.users.Save(ctx, user); err != nil {
		return domain.User{}, err
	}
	if s.authUsers != nil {
		if authUser, authErr := s.authUsers.GetByID(ctx, userID); authErr == nil && authUser.UserID != "" {
			authUser.Version = user.Version
			authUser.UpdatedAt = now
			_ = s.authUsers.Save(ctx, authUser)
		}
	}

	return user, nil
}

func (s *AccountService) Delete(ctx context.Context, userID string, expectedVersion int) (DeleteResult, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return DeleteResult{}, fmt.Errorf("%w: userId is required", ErrInvalidCredentials)
	}
	if expectedVersion <= 0 {
		return DeleteResult{}, fmt.Errorf("%w: expectedVersion must be positive", ErrInvalidCredentials)
	}
	if s.authUsers == nil || s.users == nil {
		return DeleteResult{}, fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByID(ctx, userID)
	if err != nil {
		return DeleteResult{}, err
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return DeleteResult{}, err
	}
	if authUser.Version != expectedVersion && user.Version != expectedVersion {
		return DeleteResult{}, ErrVersionConflict
	}
	if authUser.Status == AccountStatusDeleted && user.Status == AccountStatusDeleted {
		return DeleteResult{UserID: userID, Status: AccountStatusDeleted}, nil
	}

	now := time.Now().UTC()
	nextVersion := authUser.Version
	if user.Version > nextVersion {
		nextVersion = user.Version
	}
	nextVersion++
	authUser.Status = AccountStatusDeleted
	authUser.Version = nextVersion
	authUser.UpdatedAt = now
	if err := s.authUsers.Save(ctx, authUser); err != nil {
		return DeleteResult{}, err
	}

	user.Status = AccountStatusDeleted
	user.Version = nextVersion
	user.UpdatedAt = now
	if err := s.users.Save(ctx, user); err != nil {
		return DeleteResult{}, err
	}
	s.revokeAllRefreshTokens(ctx, userID, now)

	if s.audit != nil {
		if err := s.audit.Log(ctx, audit.Input{
			ActorUserID:     userID,
			ResourceType:    "account",
			ResourceID:      userID,
			ResourceVersion: authUser.Version,
			Action:          "account.deleted",
			Status:          "deleted",
			PublicKey:       authUser.PublicKey,
			KeyAlgorithm:    authUser.KeyAlgorithm,
			SignerVaultKey:  authUser.VaultKeyPath,
			Payload: audit.MutationPayload{
				After: map[string]any{
					"userId":  userID,
					"status":  AccountStatusDeleted,
					"version": authUser.Version,
				},
			},
		}); err != nil {
			return DeleteResult{}, err
		}
	}

	return DeleteResult{UserID: userID, Status: AccountStatusDeleted}, nil
}

func (s *AccountService) cleanupAccountKey(ctx context.Context, vaultPath string) {
	if s.keys == nil || strings.TrimSpace(vaultPath) == "" {
		return
	}
	_ = s.keys.DeleteAccountKey(ctx, vaultPath)
}

type refreshTokenBulkRevoker interface {
	RevokeByUserID(ctx context.Context, userID string, revokedAt time.Time) error
}

func (s *AccountService) revokeAllRefreshTokens(ctx context.Context, userID string, now time.Time) {
	if s.refreshTokens == nil || strings.TrimSpace(userID) == "" {
		return
	}
	if revoker, ok := s.refreshTokens.(refreshTokenBulkRevoker); ok {
		_ = revoker.RevokeByUserID(ctx, userID, now)
	}
}

// BecomeSeller lets an active buyer opt into opening a stall in-app instead of
// waiting for manual admin intervention. Admins retain their admin role.
func (s *AccountService) BecomeSeller(ctx context.Context, userID string) (AuthResult, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if s.authUsers == nil || s.users == nil || s.refreshTokens == nil || s.jwt == nil {
		return AuthResult{}, fmt.Errorf("auth service is not configured")
	}

	authUser, err := s.authUsers.GetByID(ctx, userID)
	if err != nil || authUser.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if authUser.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil || user.UserID == "" {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.Status != AccountStatusActive {
		return AuthResult{}, ErrAccountDeleted
	}

	if strings.EqualFold(strings.TrimSpace(user.Role), "user") || strings.TrimSpace(user.Role) == "" {
		before := user
		now := time.Now().UTC()
		user.Role = "seller"
		user.Version++
		user.UpdatedAt = now
		if err := s.users.Save(ctx, user); err != nil {
			return AuthResult{}, err
		}
		authUser.Version = user.Version
		authUser.UpdatedAt = now
		_ = s.authUsers.Save(ctx, authUser)
		if s.audit != nil {
			_ = s.audit.Log(ctx, audit.Input{
				ActorUserID:     userID,
				ResourceType:    "account",
				ResourceID:      userID,
				ResourceVersion: user.Version,
				Action:          "account.became_seller",
				Status:          "updated",
				PublicKey:       authUser.PublicKey,
				KeyAlgorithm:    authUser.KeyAlgorithm,
				SignerVaultKey:  authUser.VaultKeyPath,
				Payload:         audit.MutationPayload{Before: before, After: user},
			})
		}
	}

	return s.issueAuthResult(ctx, Principal{UserID: authUser.UserID, Email: authUser.EmailLower, Role: user.Role}, authUser.PublicKey, user)
}

func newRefreshToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to generate refresh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashRefreshToken(token string) string {
	return hashSecret(token)
}

func hashSecret(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func (s *AccountService) updatePassword(ctx context.Context, authUser domain.AuthUser, newPassword, action string) error {
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	authUser.PasswordHash = string(passwordHash)
	authUser.Version++
	now := time.Now().UTC()
	authUser.UpdatedAt = now
	if err := s.authUsers.Save(ctx, authUser); err != nil {
		return err
	}
	if s.users != nil {
		if user, userErr := s.users.GetByID(ctx, authUser.UserID); userErr == nil && user.UserID != "" {
			if authUser.Version > user.Version {
				user.Version = authUser.Version
			} else {
				user.Version++
				authUser.Version = user.Version
				_ = s.authUsers.Save(ctx, authUser)
			}
			user.UpdatedAt = now
			_ = s.users.Save(ctx, user)
		}
	}
	s.revokeAllRefreshTokens(ctx, authUser.UserID, now)
	if s.audit == nil {
		return nil
	}
	return s.audit.Log(ctx, audit.Input{
		ActorUserID:     authUser.UserID,
		ResourceType:    "account",
		ResourceID:      authUser.UserID,
		ResourceVersion: authUser.Version,
		Action:          action,
		Status:          "updated",
		PublicKey:       authUser.PublicKey,
		KeyAlgorithm:    authUser.KeyAlgorithm,
		SignerVaultKey:  authUser.VaultKeyPath,
		Payload: audit.MutationPayload{
			After: map[string]any{
				"userId":  authUser.UserID,
				"status":  authUser.Status,
				"version": authUser.Version,
			},
		},
	})
}

func (s *AccountService) logAccountCreated(ctx context.Context, authUser domain.AuthUser) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Log(ctx, audit.Input{
		ActorUserID:     authUser.UserID,
		ResourceType:    "account",
		ResourceID:      authUser.UserID,
		ResourceVersion: authUser.Version,
		Action:          "account.created",
		Status:          "created",
		PublicKey:       authUser.PublicKey,
		KeyAlgorithm:    authUser.KeyAlgorithm,
		SignerVaultKey:  authUser.VaultKeyPath,
		Payload: audit.MutationPayload{
			After: map[string]any{
				"userId":       authUser.UserID,
				"emailLower":   authUser.EmailLower,
				"providers":    authUser.Providers,
				"status":       authUser.Status,
				"version":      authUser.Version,
				"publicKey":    authUser.PublicKey,
				"keyAlgorithm": authUser.KeyAlgorithm,
			},
		},
	})
}
