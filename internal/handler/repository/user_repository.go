package repository

import (
	"context"
	"errors"
	"fmt"
	"goProjectStructure/internal/handler/model"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var (
	ErrUserNotFound   = errors.New("user not found")
	ErrDuplicateEmail = errors.New("email already registered")
)

type UserRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewUserRepo(db *pgxpool.Pool, logger *zap.Logger) *UserRepo {
	return &UserRepo{
		db:     db,
		logger: logger,
	}
}

// Create inserts a new user record into the database
func (r *UserRepo) Create(ctx context.Context, u *model.User) (*model.User, error) {
	query := `
		INSERT INTO users (email, password_hash, full_name, phone, role, is_active, created_at, updated_at)
		VALUES (LOWER($1), $2, $3, NULLIF(TRIM($4), ''), $5, $6, NOW(), NOW())
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
	`
	created := &model.User{}
	err := r.db.QueryRow(ctx, query,
		u.Email,
		u.PasswordHash,
		u.FullName,
		u.Phone,
		u.Role,
		u.IsActive,
	).Scan(
		&created.ID,
		&created.Email,
		&created.PasswordHash,
		&created.FullName,
		&created.Phone,
		&created.AvatarURL,
		&created.Role,
		&created.IsActive,
		&created.CreatedAt,
		&created.UpdatedAt,
	)

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "email") || strings.Contains(pgErr.Message, "email") {
				return nil, ErrDuplicateEmail
			}
		}
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	return created, nil
}

// FindByEmail retrieves a user by their unique email
func (r *UserRepo) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER($1)
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, email).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.CreatedAt,
		&u.UpdatedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to find user by email: %w", err)
	}

	return u, nil
}

// FindByID retrieves a user by their primary key ID
func (r *UserRepo) FindByID(ctx context.Context, id string) (*model.User, error) {
	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
		FROM users
		WHERE id::text = $1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, id).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.CreatedAt,
		&u.UpdatedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to find user by id: %w", err)
	}

	return u, nil
}

// UpsertGoogleUser finds an existing user by google_sub or email, or creates a new Google user.
func (r *UserRepo) UpsertGoogleUser(ctx context.Context, email, fullName, avatarURL, googleSub string) (*model.User, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	fullName = strings.TrimSpace(fullName)
	avatarURL = strings.TrimSpace(avatarURL)
	googleSub = strings.TrimSpace(googleSub)
	if fullName == "" {
		if at := strings.Index(email, "@"); at > 0 {
			fullName = email[:at]
		} else {
			fullName = "Student"
		}
	}

	// 1. Try matching by google_sub first, then by email
	findQuery := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
		FROM users
		WHERE (NULLIF($1, '') IS NOT NULL AND google_sub = $1)
		   OR LOWER(email) = LOWER($2)
		LIMIT 1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, findQuery, googleSub, email).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err == nil {
		updateQuery := `
			UPDATE users
			SET google_sub = COALESCE(NULLIF(google_sub, ''), NULLIF($2, '')),
			    avatar_url = CASE WHEN COALESCE(avatar_url, '') = '' THEN NULLIF($3, '') ELSE avatar_url END,
			    full_name  = CASE WHEN COALESCE(full_name, '') = '' THEN $4 ELSE full_name END,
			    updated_at = NOW()
			WHERE id = $1
			RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
		`
		updated := &model.User{}
		if uErr := r.db.QueryRow(ctx, updateQuery, u.ID, googleSub, avatarURL, fullName).Scan(
			&updated.ID,
			&updated.Email,
			&updated.PasswordHash,
			&updated.FullName,
			&updated.Phone,
			&updated.AvatarURL,
			&updated.Role,
			&updated.IsActive,
			&updated.CreatedAt,
			&updated.UpdatedAt,
		); uErr == nil {
			return updated, nil
		}
		return u, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("failed to query google user: %w", err)
	}

	// 2. Insert new Google user (password_hash left empty; auth_provider = 'google')
	insertQuery := `
		INSERT INTO users (email, password_hash, full_name, avatar_url, auth_provider, google_sub, role, is_active, created_at, updated_at)
		VALUES (LOWER($1), '', $2, NULLIF($3, ''), 'google', NULLIF($4, ''), 'user', true, NOW(), NOW())
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, created_at, updated_at
	`
	created := &model.User{}
	if insErr := r.db.QueryRow(ctx, insertQuery, email, fullName, avatarURL, googleSub).Scan(
		&created.ID,
		&created.Email,
		&created.PasswordHash,
		&created.FullName,
		&created.Phone,
		&created.AvatarURL,
		&created.Role,
		&created.IsActive,
		&created.CreatedAt,
		&created.UpdatedAt,
	); insErr != nil {
		return nil, fmt.Errorf("failed to create google user: %w", insErr)
	}
	return created, nil
}