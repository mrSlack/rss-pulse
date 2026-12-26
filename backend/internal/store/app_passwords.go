package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AppPassword lets a feed reader app use the owner's library through the Google Reader
// compatible API, and nothing else. Only its hash is stored.
type AppPassword struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

const MaxAppPasswordsPerUser = 20

var ErrAppPasswordLimitReached = errors.New("the user has reached the app password limit")

func (s *Store) ListAppPasswords(ctx context.Context, userID int64) ([]AppPassword, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,name,created_at,last_used_at FROM app_passwords WHERE user_id=$1 ORDER BY created_at DESC,id DESC`, userID)
	if err != nil {
		return nil, err
	}
	passwords, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AppPassword, error) {
		var password AppPassword
		err := row.Scan(&password.ID, &password.Name, &password.CreatedAt, &password.LastUsedAt)
		return password, err
	})
	if passwords == nil {
		passwords = []AppPassword{}
	}
	return passwords, err
}

func (s *Store) CreateAppPassword(ctx context.Context, userID int64, name, tokenHash string) (AppPassword, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AppPassword{}, err
	}
	defer tx.Rollback(ctx)
	// Lock the user so concurrent requests cannot both pass the count.
	if _, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, userID); err != nil {
		return AppPassword{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM app_passwords WHERE user_id=$1`, userID).Scan(&count); err != nil {
		return AppPassword{}, err
	}
	if count >= MaxAppPasswordsPerUser {
		return AppPassword{}, ErrAppPasswordLimitReached
	}
	password := AppPassword{Name: name}
	if err := tx.QueryRow(ctx, `INSERT INTO app_passwords (user_id,name,token_hash) VALUES ($1,$2,$3) RETURNING id,created_at`, userID, name, tokenHash).
		Scan(&password.ID, &password.CreatedAt); err != nil {
		return AppPassword{}, err
	}
	return password, tx.Commit(ctx)
}

func (s *Store) DeleteAppPassword(ctx context.Context, userID, id int64) error {
	command, err := s.pool.Exec(ctx, `DELETE FROM app_passwords WHERE id=$1 AND user_id=$2`, id, userID)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UserForAppPassword returns the enabled user an app password belongs to. The time of
// use is stored at most once an hour, so most requests only read.
func (s *Store) UserForAppPassword(ctx context.Context, tokenHash string) (User, error) {
	var user User
	var stale bool
	err := s.pool.QueryRow(ctx, `SELECT u.id,u.email,u.role,p.last_used_at IS NULL OR p.last_used_at < NOW() - INTERVAL '1 hour'
		FROM app_passwords p JOIN users u ON u.id=p.user_id WHERE p.token_hash=$1 AND u.disabled_at IS NULL`, tokenHash).
		Scan(&user.ID, &user.Email, &user.Role, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil || !stale {
		return user, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE app_passwords SET last_used_at=NOW() WHERE token_hash=$1`, tokenHash)
	return user, err
}

// revokeCredentials ends every session of a user except keepSession ("" keeps none) and
// deletes their app passwords.
func revokeCredentials(ctx context.Context, tx pgx.Tx, userID int64, keepSession string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1 AND token_hash<>$2`, userID, keepSession); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM app_passwords WHERE user_id=$1`, userID)
	return err
}
