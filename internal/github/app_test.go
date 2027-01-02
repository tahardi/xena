package github_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
)

const (
	permissionsJSON = `{"checks":"read","contents":"write","metadata":"read","pull_requests":"write"}`
	tokenJSON       = `{"token":"ghs_madeup","expires_at":"2026-10-24T13:00:00Z","permissions":` + permissionsJSON + `}`
)

type jwtClaims struct {
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	Issuer    string `json:"iss"`
}

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	return key
}

func verifyJWT(t *testing.T, key *rsa.PrivateKey, jwt string) (string, jwtClaims) {
	t.Helper()

	parts := strings.Split(jwt, ".")
	require.Len(t, parts, 3)

	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)

	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)

	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require.NoError(t, rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig))

	var claims jwtClaims
	require.NoError(t, json.Unmarshal(rawClaims, &claims))

	return string(header), claims
}

func newApp(t *testing.T, key *rsa.PrivateKey, handler http.HandlerFunc) github.App {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return github.App{
		ID:             12345,
		InstallationID: 67890,
		Key:            key,
		API:            srv.URL,
		HTTP:           srv.Client(),
	}
}

func assertNoBody(t *testing.T, r *http.Request) {
	t.Helper()

	assert.Zero(t, r.ContentLength)
	assert.Empty(t, r.Header.Get("Content-Type"))
}

func requireBearerJWT(t *testing.T, key *rsa.PrivateKey, auth string) {
	t.Helper()

	jwt, ok := strings.CutPrefix(auth, "Bearer ")
	require.True(t, ok)
	verifyJWT(t, key, jwt)
}

func TestApp_JWT(t *testing.T) {
	t.Run("happy path - claims and signature", func(t *testing.T) {
		// given
		key := testKey(t)
		app := github.App{ID: 12345, Key: key}
		now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

		// when
		jwt, err := app.JWT(now)

		// then
		require.NoError(t, err)

		header, claims := verifyJWT(t, key, jwt)
		assert.JSONEq(t, `{"alg":"RS256","typ":"JWT"}`, header)
		assert.Equal(t, now.Add(-60*time.Second).Unix(), claims.IssuedAt)
		assert.Equal(t, now.Add(9*time.Minute).Unix(), claims.ExpiresAt)
		assert.Equal(t, "12345", claims.Issuer)
	})

	t.Run("error - nil key", func(t *testing.T) {
		// given
		app := github.App{ID: 12345}

		// when
		_, err := app.JWT(time.Now())

		// then
		require.ErrorIs(t, err, github.ErrInvalidKey)
	})
}

func TestApp_InstallationToken(t *testing.T) {
	t.Run("happy path - returns token", func(t *testing.T) {
		// given
		key := testKey(t)
		var auth string
		app := newApp(t, key, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/app/installations/67890/access_tokens", r.URL.Path)
			assert.Equal(t, "application/vnd.github+json", r.Header.Get("Accept"))
			assert.Equal(t, "2022-11-28", r.Header.Get("X-Github-Api-Version"))
			auth = r.Header.Get("Authorization")

			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(tokenJSON))
		})

		// when
		tok, err := app.InstallationToken(context.Background())

		// then
		require.NoError(t, err)
		requireBearerJWT(t, key, auth)
		assert.Equal(t, "ghs_madeup", tok.Value)
		assert.True(t, tok.ExpiresAt.Equal(time.Date(2026, 10, 24, 13, 0, 0, 0, time.UTC)))
	})

	t.Run("happy path - asks for four permissions", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"permissions":`+permissionsJSON+`}`, string(raw))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(tokenJSON))
		})

		// when
		tok, err := app.InstallationToken(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, "ghs_madeup", tok.Value)
	})

	t.Run("error - unexpected status", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("made-up-body"))
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrUnexpectedStatus)
		assert.Contains(t, err.Error(), "401")
		assert.NotContains(t, err.Error(), "made-up-body")
	})

	t.Run("error - permissions refused", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrPermissionsRefused)
	})

	unexpected := []struct {
		name        string
		permissions string
		revokeFails bool
		wantDetail  string
	}{
		{
			name: "error - permissions beyond the request",
			permissions: `,"permissions":{"checks":"read","contents":"write","metadata":"read",` +
				`"pull_requests":"write","workflows":"write"}`,
			wantDetail: "workflows=write",
		},
		{
			name: "error - wider level than the request",
			permissions: `,"permissions":{"checks":"write","contents":"write","metadata":"read",` +
				`"pull_requests":"write"}`,
			wantDetail: "checks=write",
		},
		{
			name:        "error - fewer permissions than the request",
			permissions: `,"permissions":{"contents":"write","metadata":"read","pull_requests":"write"}`,
		},
		{name: "error - no permissions in the response"},
		{name: "error - unexpected permissions and revoke fails", revokeFails: true},
	}
	for _, tt := range unexpected {
		t.Run(tt.name, func(t *testing.T) {
			// given
			revoked := ""
			app := newApp(t, testKey(t), func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/installation/token" {
					revoked = r.Header.Get("Authorization")
					if tt.revokeFails {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					w.WriteHeader(http.StatusNoContent)
					return
				}

				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"token":"ghs_madeup","expires_at":"2026-10-24T13:00:00Z"` + tt.permissions + `}`))
			})

			// when
			_, err := app.InstallationToken(context.Background())

			// then
			require.ErrorIs(t, err, github.ErrUnexpectedPermissions)
			assert.Equal(t, tt.revokeFails, errors.Is(err, github.ErrUnexpectedStatus))
			assert.Equal(t, "Bearer ghs_madeup", revoked)
			assert.Contains(t, err.Error(), tt.wantDetail)
			assert.NotContains(t, err.Error(), "ghs_madeup")
		})
	}

	t.Run("error - empty token", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"","expires_at":"2026-10-24T13:00:00Z"}`))
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrInvalidToken)
	})

	t.Run("error - missing expiry", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_madeup"}`))
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrInvalidToken)
		assert.NotContains(t, err.Error(), "ghs_madeup")
	})

	t.Run("error - server unreachable", func(t *testing.T) {
		// given
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		app := github.App{ID: 12345, InstallationID: 67890, Key: testKey(t), API: srv.URL, HTTP: srv.Client()}

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "requesting installation token"), err.Error())
	})

	t.Run("error - nil key sends nothing", func(t *testing.T) {
		// given
		called := false
		app := newApp(t, nil, func(w http.ResponseWriter, _ *http.Request) {
			called = true
			w.WriteHeader(http.StatusCreated)
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrInvalidKey)
		assert.False(t, called)
	})

	t.Run("error - bad json", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{"))
		})

		// when
		_, err := app.InstallationToken(context.Background())

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "decoding installation token"))
	})
}

func TestApp_Suspend(t *testing.T) {
	t.Run("happy path - suspends", func(t *testing.T) {
		// given
		key := testKey(t)
		var auth string
		app := newApp(t, key, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPut, r.Method)
			assert.Equal(t, "/app/installations/67890/suspended", r.URL.Path)
			assertNoBody(t, r)
			auth = r.Header.Get("Authorization")

			w.WriteHeader(http.StatusNoContent)
		})

		// when
		err := app.Suspend(context.Background())

		// then
		require.NoError(t, err)
		requireBearerJWT(t, key, auth)
	})

	t.Run("error - unexpected status", func(t *testing.T) {
		// given
		app := newApp(t, testKey(t), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})

		// when
		err := app.Suspend(context.Background())

		// then
		require.ErrorIs(t, err, github.ErrUnexpectedStatus)
	})
}

func TestApp_KeyAccepted(t *testing.T) {
	tests := []struct {
		name    string
		noKey   bool
		status  int
		want    bool
		wantErr error
	}{
		{name: "happy path - accepted", status: http.StatusOK, want: true},
		{name: "happy path - rejected", status: http.StatusUnauthorized, want: false},
		{name: "error - unexpected status", status: http.StatusInternalServerError, wantErr: github.ErrUnexpectedStatus},
		{name: "error - nil key sends nothing", noKey: true, wantErr: github.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			key := testKey(t)
			if tt.noKey {
				key = nil
			}
			called := false
			app := newApp(t, key, func(w http.ResponseWriter, r *http.Request) {
				called = true
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/app", r.URL.Path)
				assertNoBody(t, r)
				requireBearerJWT(t, key, r.Header.Get("Authorization"))

				w.WriteHeader(tt.status)
			})

			// when
			got, err := app.KeyAccepted(context.Background())

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, !tt.noKey, called)
				return
			}

			require.NoError(t, err)
			assert.True(t, called)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseKey(t *testing.T) {
	key := testKey(t)

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	ecPKCS8, err := x509.MarshalPKCS8PrivateKey(ecKey)
	require.NoError(t, err)

	tests := []struct {
		name    string
		data    []byte
		want    *rsa.PrivateKey
		wantErr error
	}{
		{
			name: "happy path - pkcs1 pem",
			data: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
			want: key,
		},
		{
			name: "happy path - pkcs8 pem",
			data: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}),
			want: key,
		},
		{
			name:    "error - not pem",
			data:    []byte("made-up"),
			wantErr: github.ErrInvalidKey,
		},
		{
			name:    "error - garbage in pem block",
			data:    pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("made-up")}),
			wantErr: github.ErrInvalidKey,
		},
		{
			name:    "error - ec key in pkcs8",
			data:    pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8}),
			wantErr: github.ErrInvalidKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// when
			got, err := github.ParseKey(tt.data)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.True(t, tt.want.Equal(got))
		})
	}
}

func TestApp_Suspended(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    bool
		wantErr error
	}{
		{name: "happy path - suspended", status: http.StatusOK, body: `{"suspended_at":"2026-10-24T10:00:00Z"}`, want: true},
		{name: "happy path - not suspended", status: http.StatusOK, body: `{"suspended_at":null}`, want: false},
		{name: "error - unexpected status", status: http.StatusNotFound, wantErr: github.ErrUnexpectedStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			key := testKey(t)
			app := newApp(t, key, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/app/installations/67890", r.URL.Path)
				requireBearerJWT(t, key, r.Header.Get("Authorization"))

				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			// when
			got, err := app.Suspended(context.Background())

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}
