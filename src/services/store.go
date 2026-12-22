package services

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type User struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Extension string    `json:"extension"`
	LampURL   string    `json:"lamp_url"`
	LampKey   string    `json:"lamp_key,omitempty"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

type APIKey struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

var ErrNotFound = errors.New("not found")

// Store is the persistence interface used by the API (mockable in tests).
type Store interface {
	ListUsers(ctx context.Context) ([]User, error)
	CreateUser(ctx context.Context, u User) (User, error)
	UpdateUser(ctx context.Context, u User) error
	DeleteUser(ctx context.Context, id int) error
	UserByExtension(ctx context.Context, ext string) (User, error)
	SetStatus(ctx context.Context, id int, status string) error
	ListKeys(ctx context.Context) ([]APIKey, error)
	CreateKey(ctx context.Context, label, hash string) (APIKey, error)
	DeleteKey(ctx context.Context, id int) error
	KeyExists(ctx context.Context, hash string) (bool, error)
}

type PgStore struct{ Pool *pgxpool.Pool }

func (s *PgStore) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id,name,extension,lamp_url,status,updated_at FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Name, &u.Extension, &u.LampURL, &u.Status, &u.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *PgStore) CreateUser(ctx context.Context, u User) (User, error) {
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO users(name,extension,lamp_url,lamp_key) VALUES($1,$2,$3,$4) RETURNING id,status`,
		u.Name, u.Extension, u.LampURL, u.LampKey).Scan(&u.ID, &u.Status)
	u.LampKey = ""
	return u, err
}

// UpdateUser leaves the lamp key untouched when u.LampKey is empty.
func (s *PgStore) UpdateUser(ctx context.Context, u User) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE users SET name=$2, extension=$3, lamp_url=$4,
		 lamp_key=CASE WHEN $5='' THEN lamp_key ELSE $5 END WHERE id=$1`,
		u.ID, u.Name, u.Extension, u.LampURL, u.LampKey)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *PgStore) DeleteUser(ctx context.Context, id int) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *PgStore) UserByExtension(ctx context.Context, ext string) (User, error) {
	var u User
	err := s.Pool.QueryRow(ctx,
		`SELECT id,name,extension,lamp_url,lamp_key,status FROM users WHERE extension=$1`, ext).
		Scan(&u.ID, &u.Name, &u.Extension, &u.LampURL, &u.LampKey, &u.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *PgStore) SetStatus(ctx context.Context, id int, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET status=$2, updated_at=now() WHERE id=$1`, id, status)
	return err
}

func (s *PgStore) ListKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id,label FROM api_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.Label); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *PgStore) CreateKey(ctx context.Context, label, hash string) (APIKey, error) {
	k := APIKey{Label: label}
	err := s.Pool.QueryRow(ctx, `INSERT INTO api_keys(label,key_hash) VALUES($1,$2) RETURNING id`, label, hash).Scan(&k.ID)
	return k, err
}

func (s *PgStore) DeleteKey(ctx context.Context, id int) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM api_keys WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *PgStore) KeyExists(ctx context.Context, hash string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM api_keys WHERE key_hash=$1)`, hash).Scan(&ok)
	return ok, err
}
