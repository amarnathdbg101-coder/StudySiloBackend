package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
)

type mockAuthUserStore struct {
	upsertedUser *model.User
	foundUser    *model.User
	lastSub      string
	lastEmail    string
}

func (m *mockAuthUserStore) Create(_ context.Context, u *model.User) (*model.User, error) {
	return u, nil
}

func (m *mockAuthUserStore) FindByEmail(_ context.Context, _ string) (*model.User, error) {
	return m.foundUser, nil
}

func (m *mockAuthUserStore) FindByID(_ context.Context, _ string) (*model.User, error) {
	return m.foundUser, nil
}

func (m *mockAuthUserStore) UpsertGoogleUser(_ context.Context, email, fullName, avatarURL, googleSub string) (*model.User, error) {
	m.lastEmail = email
	m.lastSub = googleSub
	if m.upsertedUser != nil {
		return m.upsertedUser, nil
	}
	return &model.User{
		ID:        "google-user-1",
		Email:     email,
		FullName:  fullName,
		AvatarURL: avatarURL,
		Role:      "user",
		IsActive:  true,
	}, nil
}

func TestAuthService_GoogleLoginWithIDTokenAndAccessToken(t *testing.T) {
	tokenInfoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id_token") != "valid-id-token" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"sub-123","aud":"client-1","email":"student@studysilo.in","email_verified":"true","name":"Aarav Sharma","picture":"https://lh3.googleusercontent.com/a.png"}`))
	}))
	defer tokenInfoSrv.Close()

	userInfoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer valid-access-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"sub-456","email":"web@studysilo.in","email_verified":true,"name":"Web Student","picture":"https://lh3.googleusercontent.com/b.png"}`))
	}))
	defer userInfoSrv.Close()

	origTokenInfo := googleTokenInfoEndpoint
	origUserInfo := googleUserInfoEndpoint
	googleTokenInfoEndpoint = tokenInfoSrv.URL
	googleUserInfoEndpoint = userInfoSrv.URL
	defer func() {
		googleTokenInfoEndpoint = origTokenInfo
		googleUserInfoEndpoint = origUserInfo
	}()

	store := &mockAuthUserStore{}
	svc := &AuthService{userRepo: store}

	// 1. Mobile / GIS ID token login
	resp1, err := svc.GoogleLogin(context.Background(), dto.GoogleLoginRequest{IDToken: "valid-id-token"})
	if err != nil {
		t.Fatalf("expected IDToken login success, got %v", err)
	}
	if resp1.Token == "" || resp1.User == nil || resp1.User.Email != "student@studysilo.in" {
		t.Fatalf("unexpected IDToken auth response: %+v", resp1)
	}
	if store.lastSub != "sub-123" {
		t.Errorf("expected google_sub sub-123, got %q", store.lastSub)
	}

	// 2. Web OAuth2 access token login
	resp2, err := svc.GoogleLogin(context.Background(), dto.GoogleLoginRequest{AccessToken: "valid-access-token"})
	if err != nil {
		t.Fatalf("expected AccessToken login success, got %v", err)
	}
	if resp2.Token == "" || resp2.User == nil || resp2.User.Email != "web@studysilo.in" {
		t.Fatalf("unexpected AccessToken auth response: %+v", resp2)
	}

	// 3. Google-only user attempting password login gets helpful message
	store.foundUser = &model.User{ID: "u1", Email: "student@studysilo.in", PasswordHash: "", IsActive: true}
	_, loginErr := svc.Login(context.Background(), dto.LoginRequest{Email: "student@studysilo.in", Password: "secret"})
	if loginErr == nil || !strings.Contains(loginErr.Error(), "Google Sign-In") {
		t.Fatalf("expected helpful Google Sign-In message, got %v", loginErr)
	}
}
