package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
)

var (
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInvalidSession     = errors.New("invalid or expired session")
	ErrInvalidRole        = errors.New("invalid role")
)

type Service struct {
	queries    *sqlcgen.Queries
	sessionTTL time.Duration
}

func NewService(queries *sqlcgen.Queries, sessionTTL time.Duration) *Service {
	if sessionTTL <= 0 {
		sessionTTL = 24 * time.Hour
	}
	return &Service{queries: queries, sessionTTL: sessionTTL}
}

type LoginResult struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	User      Principal `json:"user"`
}

func (s *Service) CreateUser(ctx context.Context, email, fullName, password string, role Role) (Principal, error) {
	switch role {
	case RoleAdmin, RoleCA, RoleManager, RoleTrainee:
	default:
		return Principal{}, ErrInvalidRole
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Principal{}, err
	}
	row, err := s.queries.CreateUser(ctx, sqlcgen.CreateUserParams{
		Email:        strings.ToLower(strings.TrimSpace(email)),
		FullName:     strings.TrimSpace(fullName),
		PasswordHash: hash,
		Role:         sqlcgen.UserRole(role),
	})
	if err != nil {
		return Principal{}, fmt.Errorf("create user: %w", err)
	}
	return Principal{
		UserID:   row.ID,
		Email:    row.Email,
		FullName: row.FullName,
		Role:     Role(row.Role),
	}, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	user, err := s.queries.GetUserByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, err
	}
	if !user.IsActive {
		return LoginResult{}, ErrInvalidCredentials
	}
	ok, err := VerifyPassword(password, user.PasswordHash)
	if err != nil || !ok {
		return LoginResult{}, ErrInvalidCredentials
	}

	plainToken, digest, err := GenerateSessionToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}
	expiresAt := time.Now().UTC().Add(s.sessionTTL)
	_, err = s.queries.CreateSession(ctx, sqlcgen.CreateSessionParams{
		UserID:      user.ID,
		TokenSha256: digest,
		ExpiresAt:   pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("create session: %w", err)
	}
	return LoginResult{
		Token:     plainToken,
		ExpiresAt: expiresAt,
		User: Principal{
			UserID:   user.ID,
			Email:    user.Email,
			FullName: user.FullName,
			Role:     Role(user.Role),
		},
	}, nil
}

func (s *Service) AuthenticateToken(ctx context.Context, plainToken string) (Principal, error) {
	if strings.TrimSpace(plainToken) == "" {
		return Principal{}, ErrInvalidSession
	}
	digest := HashSessionToken(plainToken)
	row, err := s.queries.GetActiveSessionByHash(ctx, digest)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, ErrInvalidSession
		}
		return Principal{}, err
	}
	return Principal{
		UserID:   row.UserID,
		Email:    row.Email,
		FullName: row.FullName,
		Role:     Role(row.Role),
	}, nil
}

func (s *Service) Logout(ctx context.Context, plainToken string) error {
	if strings.TrimSpace(plainToken) == "" {
		return nil
	}
	return s.queries.RevokeSessionByHash(ctx, HashSessionToken(plainToken))
}

func (s *Service) ListUsers(ctx context.Context) ([]Principal, error) {
	rows, err := s.queries.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Principal, 0, len(rows))
	for _, r := range rows {
		out = append(out, Principal{
			UserID:   r.ID,
			Email:    r.Email,
			FullName: r.FullName,
			Role:     Role(r.Role),
		})
	}
	return out, nil
}

// SeedDefaultUsers bootstraps demo accounts for all 4 roles when the users table is empty.
func (s *Service) SeedDefaultUsers(ctx context.Context) error {
	count, err := s.queries.CountUsers(ctx)
	if err != nil || count > 0 {
		return err
	}
	defaults := []struct {
		email, name, pass string
		role              Role
	}{
		{"admin@firm.local", "Firm Admin", "Admin@1234", RoleAdmin},
		{"ca@firm.local", "Partner CA", "PartnerCA@1234", RoleCA},
		{"manager@firm.local", "Audit Manager", "Manager@1234", RoleManager},
		{"trainee@firm.local", "Article Trainee", "Trainee@1234", RoleTrainee},
	}
	for _, d := range defaults {
		if _, err := s.CreateUser(ctx, d.email, d.name, d.pass, d.role); err != nil {
			return err
		}
	}
	return nil
}

func UUIDPtr(id uuid.UUID) *uuid.UUID {
	return &id
}
