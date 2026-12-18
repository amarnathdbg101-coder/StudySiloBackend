package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/handler/repository"
	"goProjectStructure/internal/reuse"
	"goProjectStructure/internal/utils"
)

type authUserStore interface {
	Create(ctx context.Context, u *model.User) (*model.User, error)
	FindByEmail(ctx context.Context, email string) (*model.User, error)
	FindByID(ctx context.Context, id string) (*model.User, error)
	UpsertGoogleUser(ctx context.Context, email, fullName, avatarURL, googleSub string) (*model.User, error)
}

var (
	googleTokenInfoEndpoint = "https://oauth2.googleapis.com/tokeninfo"
	googleUserInfoEndpoint  = "https://www.googleapis.com/oauth2/v3/userinfo"
	googleAuthHTTPClient    = &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				network := strings.ToLower(strings.TrimSpace(envx.Get("HTTP_NETWORK", "tcp4")))
				switch network {
				case "tcp", "tcp4", "tcp6":
				default:
					network = "tcp4"
				}
				return (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
			},
			MaxIdleConns:    20,
			IdleConnTimeout: 60 * time.Second,
		},
	}
)

type AuthService struct {
	userRepo authUserStore
}

func NewAuthService(userRepo *repository.UserRepo) *AuthService {
	return &AuthService{
		userRepo: userRepo,
	}
}

// Register creates a new user account with hashed password
func (s *AuthService) Register(ctx context.Context, req dto.RegisterRequest) (*dto.AuthResponse, error) {
	hashedPassword, err := reuse.HashPassword(req.Password)
	if err != nil {
		return nil, fmt.Errorf("failed to hash password: %w", err)
	}

	user := &model.User{
		Email:        req.Email,
		PasswordHash: hashedPassword,
		FullName:     req.FullName,
		Phone:        req.Phone,
		Role:         "user",
		IsActive:     true,
	}

	created, err := s.userRepo.Create(ctx, user)
	if err != nil {
		return nil, err
	}

	token, err := reuse.GenerateJwt(created.ID, created.Email, created.Role)
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}

	return &dto.AuthResponse{
		Token: token,
		User:  created,
	}, nil
}

// Login authenticates credentials and returns a JWT token
func (s *AuthService) Login(ctx context.Context, req dto.LoginRequest) (*dto.AuthResponse, error) {
	user, err := s.userRepo.FindByEmail(ctx, req.Email)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return nil, errors.New("invalid email or password")
		}
		return nil, err
	}

	if !user.IsActive {
		return nil, errors.New("account is deactivated; please contact support")
	}

	if user.PasswordHash == "" {
		return nil, errors.New("this account uses Google Sign-In; please continue with Google")
	}

	if !reuse.CheckPasswordHash(req.Password, user.PasswordHash) {
		return nil, errors.New("invalid email or password")
	}

	token, err := reuse.GenerateJwt(user.ID, user.Email, user.Role)
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}

	return &dto.AuthResponse{
		Token: token,
		User:  user,
	}, nil
}

// GetProfile retrieves the profile for the current authenticated user with in-memory caching
func (s *AuthService) GetProfile(ctx context.Context, userID string) (*model.User, error) {
	cacheKey := "user_profile:" + userID
	cache := reuse.GetCache()
	if val, found := cache.Get(cacheKey); found {
		if u, ok := val.(*model.User); ok {
			return u, nil
		}
	}

	user, err := s.userRepo.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	cache.Set(cacheKey, user, 3*time.Minute)
	return user, nil
}

type googleIdentity struct {
	Sub           string
	Email         string
	EmailVerified bool
	FullName      string
	AvatarURL     string
}

// GoogleLogin verifies a Google ID token (mobile/GIS) or OAuth access token (web)
// and signs the user into StudySilo with a standard JWT session.
func (s *AuthService) GoogleLogin(ctx context.Context, req dto.GoogleLoginRequest) (*dto.AuthResponse, error) {
	idToken := strings.TrimSpace(req.IDToken)
	accessToken := strings.TrimSpace(req.AccessToken)
	if idToken == "" && accessToken == "" {
		return nil, errors.New("google id_token or access_token is required")
	}

	var (
		ident *googleIdentity
		err   error
	)
	if idToken != "" {
		ident, err = verifyGoogleIDToken(ctx, idToken, utils.MustLoad().GoogleClientIDs)
	} else {
		ident, err = verifyGoogleAccessToken(ctx, accessToken)
	}
	if err != nil {
		return nil, err
	}
	if ident.Email == "" || !ident.EmailVerified {
		return nil, errors.New("google account email is not verified")
	}

	user, err := s.userRepo.UpsertGoogleUser(ctx, ident.Email, ident.FullName, ident.AvatarURL, ident.Sub)
	if err != nil {
		return nil, err
	}
	if !user.IsActive {
		return nil, errors.New("account is deactivated; please contact support")
	}

	token, err := reuse.GenerateJwt(user.ID, user.Email, user.Role)
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}

	return &dto.AuthResponse{
		Token: token,
		User:  user,
	}, nil
}

func verifyGoogleIDToken(ctx context.Context, idToken string, allowedClientIDs []string) (*googleIdentity, error) {
	endpoint := googleTokenInfoEndpoint + "?id_token=" + url.QueryEscape(idToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build google token request: %w", err)
	}

	resp, err := googleAuthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to verify google token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("invalid or expired Google sign-in token")
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, fmt.Errorf("failed to read google token response: %w", err)
	}

	var payload struct {
		Sub           string `json:"sub"`
		Aud           string `json:"aud"`
		Email         string `json:"email"`
		EmailVerified string `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("invalid Google token response")
	}

	if len(allowedClientIDs) > 0 {
		matched := false
		for _, cid := range allowedClientIDs {
			if strings.TrimSpace(cid) == strings.TrimSpace(payload.Aud) {
				matched = true
				break
			}
		}
		if !matched {
			return nil, errors.New("google token audience mismatch")
		}
	}

	return &googleIdentity{
		Sub:           strings.TrimSpace(payload.Sub),
		Email:         strings.TrimSpace(payload.Email),
		EmailVerified: strings.EqualFold(strings.TrimSpace(payload.EmailVerified), "true"),
		FullName:      strings.TrimSpace(payload.Name),
		AvatarURL:     strings.TrimSpace(payload.Picture),
	}, nil
}

func verifyGoogleAccessToken(ctx context.Context, accessToken string) (*googleIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoEndpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build google userinfo request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := googleAuthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to verify google access token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("invalid or expired Google access token")
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, fmt.Errorf("failed to read google userinfo response: %w", err)
	}

	var payload struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("invalid Google userinfo response")
	}

	return &googleIdentity{
		Sub:           strings.TrimSpace(payload.Sub),
		Email:         strings.TrimSpace(payload.Email),
		EmailVerified: payload.EmailVerified,
		FullName:      strings.TrimSpace(payload.Name),
		AvatarURL:     strings.TrimSpace(payload.Picture),
	}, nil
}