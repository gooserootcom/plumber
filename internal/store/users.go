package store

import (
	"context"
	"time"
)

// Roles in ascending order of privilege.
const (
	RoleViewer     = "viewer"
	RoleDeveloper  = "developer"
	RoleMaintainer = "maintainer"
	RoleAdmin      = "admin"
)

// RoleRank orders roles for permission checks.
func RoleRank(r string) int {
	switch r {
	case RoleViewer:
		return 1
	case RoleDeveloper:
		return 2
	case RoleMaintainer:
		return 3
	case RoleAdmin:
		return 4
	}
	return 0
}

// User is an account.
type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
}

const userCols = `id,username,display_name,email,password_hash,role,disabled,created_at`

func scanUser(r interface{ Scan(...any) error }) (*User, error) {
	var u User
	err := r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash, &u.Role, &u.Disabled, &u.CreatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &u, nil
}

// CreateUser inserts a user.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	u.CreatedAt = now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users(username,display_name,email,password_hash,role,created_at) VALUES(?,?,?,?,?,?)`,
		u.Username, u.DisplayName, u.Email, u.PasswordHash, u.Role, u.CreatedAt)
	if err != nil {
		return err
	}
	u.ID, _ = res.LastInsertId()
	return nil
}

// UpdateUser saves profile, role and disabled flag (and password hash if non-empty).
func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET display_name=?, email=?, role=?, disabled=?, password_hash=CASE WHEN ?='' THEN password_hash ELSE ? END WHERE id=?`,
		u.DisplayName, u.Email, u.Role, u.Disabled, u.PasswordHash, u.PasswordHash, u.ID)
	return err
}

// DeleteUser removes a user.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)
	return err
}

// UserByName looks a user up by username.
func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username=?`, name))
}

// UserByID looks a user up by id.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
}

// ListUsers returns all users.
func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountUsers returns the number of users.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateSession stores a hashed session token.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, exp time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,?)`, tokenHash, userID, exp)
	return err
}

// SessionUser resolves a session token hash to its user.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT u.id,u.username,u.display_name,u.email,u.password_hash,u.role,u.disabled,u.created_at
		FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at > ?`, tokenHash, now()))
}

// DeleteSession logs a session out.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// PurgeSessions removes expired sessions.
func (s *Store) PurgeSessions(ctx context.Context) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now())
}

// APIToken is a long-lived token for scripts and the CLI.
type APIToken struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  NullTime  `json:"last_used"`
}

// CreateAPIToken stores a hashed API token.
func (s *Store) CreateAPIToken(ctx context.Context, userID int64, name, hash string) (*APIToken, error) {
	t := &APIToken{UserID: userID, Name: name, CreatedAt: now()}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO api_tokens(user_id,name,token_hash,created_at) VALUES(?,?,?,?)`, userID, name, hash, t.CreatedAt)
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

// APITokenUser resolves an API token hash to its user and bumps last_used.
func (s *Store) APITokenUser(ctx context.Context, hash string) (*User, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT u.id,u.username,u.display_name,u.email,u.password_hash,u.role,u.disabled,u.created_at
		FROM api_tokens t JOIN users u ON u.id=t.user_id WHERE t.token_hash=?`, hash))
	if err == nil {
		_, _ = s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used=? WHERE token_hash=?`, now(), hash)
	}
	return u, err
}

// ListAPITokens lists a user's tokens.
func (s *Store) ListAPITokens(ctx context.Context, userID int64) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,name,created_at,last_used FROM api_tokens WHERE user_id=? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.CreatedAt, &t.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteAPIToken revokes a token owned by userID.
func (s *Store) DeleteAPIToken(ctx context.Context, userID, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE id=? AND user_id=?`, id, userID)
	return err
}
