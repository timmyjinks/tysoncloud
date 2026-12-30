package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	clerkhttp "github.com/clerk/clerk-sdk-go/v2/http"
	"github.com/clerk/clerk-sdk-go/v2/jwks"
	clerkjwt "github.com/clerk/clerk-sdk-go/v2/jwt"
)

const clerkKeyTTL = time.Hour

var errOAuthClientNotAllowed = errors.New("oauth access token was not issued to the tysoncloud cli")

type oauthClaims struct {
	ClientID string `json:"client_id"`
}

// RequireAuth accepts Clerk session tokens, and OAuth access tokens issued to
// the TYSONCLOUD CLI. Clerk's middleware rejects every OAuth access token, so
// those are verified here instead.
func (app *Application) RequireAuth(next http.Handler) http.Handler {
	session := clerkhttp.RequireHeaderAuthorization()(next)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
		if !isOAuthAccessToken(r.Context(), token) {
			session.ServeHTTP(w, r)
			return
		}

		claims, err := app.verifyOAuthAccessToken(r.Context(), token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, msgUnauthorized, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(clerk.ContextWithSessionClaims(r.Context(), claims)))
	})
}

// RequireSocketAuth is RequireAuth for websockets, which carry the token as a
// subprotocol because browsers can't set headers on them.
func (app *Application) RequireSocketAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := wsSessionToken(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
			return
		}
		claims, err := app.verifyToken(r.Context(), token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, msgUnauthorized, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(clerk.ContextWithSessionClaims(r.Context(), claims)))
	})
}

func (app *Application) verifyToken(ctx context.Context, token string) (*clerk.SessionClaims, error) {
	if isOAuthAccessToken(ctx, token) {
		return app.verifyOAuthAccessToken(ctx, token)
	}
	key, err := app.clerkKey(ctx, token)
	if err != nil {
		return nil, err
	}
	return clerkjwt.Verify(ctx, &clerkjwt.VerifyParams{Token: token, JWK: key})
}

func (app *Application) clerkKey(ctx context.Context, token string) (*clerk.JSONWebKey, error) {
	decoded, err := clerkjwt.Decode(ctx, &clerkjwt.DecodeParams{Token: token})
	if err != nil {
		return nil, err
	}
	return app.clerkKeys.get(ctx, decoded.KeyID)
}

func isOAuthAccessToken(ctx context.Context, token string) bool {
	decoded, err := clerkjwt.Decode(ctx, &clerkjwt.DecodeParams{Token: token})
	if err != nil {
		return false
	}
	return strings.TrimPrefix(strings.ToLower(decoded.Type), "application/") == "at+jwt"
}

func (app *Application) verifyOAuthAccessToken(ctx context.Context, token string) (*clerk.SessionClaims, error) {
	allowed := app.Config.Server.ClerkOAuthClientID
	if allowed == "" {
		return nil, errOAuthClientNotAllowed
	}

	key, err := app.clerkKey(ctx, token)
	if err != nil {
		return nil, err
	}

	claims, err := clerkjwt.Verify(ctx, &clerkjwt.VerifyParams{
		Token:                   token,
		JWK:                     key,
		CustomClaimsConstructor: func(context.Context) any { return &oauthClaims{} },
	})
	if err != nil {
		return nil, err
	}
	if custom, ok := claims.Custom.(*oauthClaims); !ok || custom.ClientID != allowed {
		return nil, errOAuthClientNotAllowed
	}
	if claims.Subject == "" {
		return nil, errors.New("oauth access token has no subject")
	}
	return claims, nil
}

type clerkKeyCache struct {
	mu        sync.Mutex
	keys      map[string]*clerk.JSONWebKey
	expiresAt time.Time
}

func (c *clerkKeyCache) get(ctx context.Context, kid string) (*clerk.JSONWebKey, error) {
	if kid == "" {
		return nil, errors.New("token has no key id")
	}

	c.mu.Lock()
	key := c.keys[kid]
	fresh := time.Now().Before(c.expiresAt)
	c.mu.Unlock()
	if key != nil && fresh {
		return key, nil
	}

	set, err := jwks.Get(ctx, &jwks.GetParams{})
	if err != nil {
		return nil, err
	}
	keys := make(map[string]*clerk.JSONWebKey, len(set.Keys))
	for _, k := range set.Keys {
		if k != nil && k.KeyID != "" {
			keys[k.KeyID] = k
		}
	}

	c.mu.Lock()
	c.keys, c.expiresAt = keys, time.Now().Add(clerkKeyTTL)
	c.mu.Unlock()

	if key = keys[kid]; key == nil {
		return nil, errors.New("no clerk key matches the token")
	}
	return key, nil
}
