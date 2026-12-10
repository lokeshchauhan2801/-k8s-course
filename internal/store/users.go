package store

import (
	"context"
	"time"

	"helpdesk-ai/internal/models"
)

const userCols = `id, email, name, role, password_hash, created_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanUser(r rowScanner) (models.User, error) {
	var u models.User
	err := r.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	return u, notFound(err)
}

// CreateUser inserts a user. ErrDuplicate is returned when the email is taken.
func (s *Store) CreateUser(ctx context.Context, email, name, passwordHash, role string) (models.User, error) {
	row := s.db.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, role)
		VALUES ($1, $2, $3, $4) RETURNING `+userCols, email, name, passwordHash, role)
	u, err := scanUser(row)
	if isUniqueViolation(err) {
		return models.User{}, ErrDuplicate
	}
	return u, err
}

// UserByID loads a user by id.
func (s *Store) UserByID(ctx context.Context, id int64) (models.User, error) {
	return scanUser(s.db.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

// UserByEmail loads a user by email (case-insensitive).
func (s *Store) UserByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(s.db.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = lower($1)`, email))
}

// ListUsers returns users ordered by id, optionally filtered by role.
func (s *Store) ListUsers(ctx context.Context, role string, limit, offset int) ([]models.User, int, error) {
	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM users WHERE ($1 = '' OR role = $1)`, role).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, `SELECT `+userCols+` FROM users WHERE ($1 = '' OR role = $1)
		ORDER BY id LIMIT $2 OFFSET $3`, role, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	users := []models.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, u)
	}
	return users, total, rows.Err()
}

// SetUserRole changes a user's role.
func (s *Store) SetUserRole(ctx context.Context, id int64, role string) (models.User, error) {
	return scanUser(s.db.QueryRow(ctx, `UPDATE users SET role = $2, updated_at = now()
		WHERE id = $1 RETURNING `+userCols, id, role))
}

// EnsureAdmin creates the admin account if no user has that email yet.
// It returns created=false when the account already exists.
func (s *Store) EnsureAdmin(ctx context.Context, email, name, passwordHash string) (models.User, bool, error) {
	u, err := s.UserByEmail(ctx, email)
	if err == nil {
		return u, false, nil
	}
	if err != ErrNotFound {
		return models.User{}, false, err
	}
	u, err = s.CreateUser(ctx, email, name, passwordHash, models.RoleAdmin)
	if err == ErrDuplicate { // created concurrently
		u, err = s.UserByEmail(ctx, email)
		return u, false, err
	}
	return u, err == nil, err
}

// SaveRefreshToken stores the hash of a refresh token.
func (s *Store) SaveRefreshToken(ctx context.Context, hash string, userID int64, expiresAt time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO refresh_tokens (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		hash, userID, expiresAt)
	return err
}

// ConsumeRefreshToken revokes a valid refresh token and returns its owner.
// A token can be used once; expired, revoked or unknown tokens give ErrNotFound.
func (s *Store) ConsumeRefreshToken(ctx context.Context, hash string) (int64, error) {
	var userID int64
	err := s.db.QueryRow(ctx, `UPDATE refresh_tokens SET revoked_at = now()
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
		RETURNING user_id`, hash).Scan(&userID)
	return userID, notFound(err)
}

// RevokeRefreshToken revokes a token (logout). Unknown tokens are ignored.
func (s *Store) RevokeRefreshToken(ctx context.Context, hash string) error {
	_, err := s.db.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`, hash)
	return err
}
