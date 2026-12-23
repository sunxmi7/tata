package tata

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	reviewQuotaDisplay  = 999999
	reviewMembershipTTL = 10 * 365 * 24 * time.Hour
	reviewDefaultEmail  = "demo@tata.local"
	reviewDefaultCode   = "123456"
)

// ReviewAccount is the App Store / demo login. When enabled, this email
// accepts a fixed code and skips quota, membership, follow-up, yearly, and deck gates.
type ReviewAccount struct {
	Enabled bool
	Email   string
	Code    string
}

type reviewQuery interface {
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
}

var (
	reviewMu      sync.RWMutex
	reviewAccount ReviewAccount
)

func SetReviewAccount(cfg ReviewAccount) {
	cfg.Email = normalizeEmail(cfg.Email)
	cfg.Code = strings.TrimSpace(cfg.Code)
	if cfg.Email == "" {
		cfg.Email = reviewDefaultEmail
	}
	if cfg.Code == "" {
		cfg.Code = reviewDefaultCode
	}
	if !validLoginEmail(cfg.Email) || cfg.Code == "" {
		cfg.Enabled = false
	}
	reviewMu.Lock()
	reviewAccount = cfg
	reviewMu.Unlock()
}

func currentReview() ReviewAccount {
	reviewMu.RLock()
	defer reviewMu.RUnlock()
	return reviewAccount
}

func reviewAccountEnabled() bool {
	cfg := currentReview()
	return cfg.Enabled && cfg.Email != "" && cfg.Code != ""
}

func isReviewEmail(email string) bool {
	cfg := currentReview()
	return cfg.Enabled && cfg.Email != "" && normalizeEmail(email) == cfg.Email
}

func matchReviewCode(email, code string) bool {
	cfg := currentReview()
	if !cfg.Enabled || normalizeEmail(email) != cfg.Email {
		return false
	}
	return codeEqual(cfg.Code, strings.TrimSpace(code))
}

func isReviewUser(ctx context.Context, q reviewQuery, uid int64) (bool, error) {
	if !reviewAccountEnabled() || uid <= 0 || q == nil {
		return false, nil
	}
	var email sql.NullString
	err := q.QueryRow(ctx, `SELECT email FROM app_users WHERE id=$1 AND cancelled_at IS NULL AND merged_into IS NULL`, uid).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !email.Valid {
		return false, nil
	}
	return isReviewEmail(email.String), nil
}

func (s *Store) EnsureReviewUser(ctx context.Context) error {
	cfg := currentReview()
	if !cfg.Enabled {
		return nil
	}
	if _, err := s.Exec(ctx, `DELETE FROM identity_claims WHERE kind='email' AND value=$1`, cfg.Email); err != nil {
		return err
	}
	if _, err := s.Exec(ctx, `UPDATE app_users SET cancelled_at=NULL WHERE lower(email)=lower($1) AND cancelled_at IS NOT NULL AND merged_into IS NULL`, cfg.Email); err != nil {
		return err
	}
	var id int64
	err := s.QueryRow(ctx, `SELECT id FROM app_users WHERE lower(email)=lower($1) AND merged_into IS NULL AND cancelled_at IS NULL`, cfg.Email).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.Exec(ctx, `INSERT INTO app_users(email) VALUES ($1)`, cfg.Email)
	return err
}

func (a *App) releaseReviewIdentity(ctx context.Context, email string) error {
	if !isReviewEmail(email) {
		return nil
	}
	return a.Store.EnsureReviewUser(ctx)
}

func reviewQuotaSnapshot() (remaining int, total int) {
	return reviewQuotaDisplay, reviewQuotaDisplay
}
