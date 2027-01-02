package server

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/kmetaxas/doko/internal/config"
)

// testIdP is a minimal OIDC identity provider: discovery, JWKS, and a
// token endpoint that issues RSA-signed ID tokens. It is enough to drive
// Doko's full authorization-code + PKCE flow without a browser.
type testIdP struct {
	ts        *httptest.Server
	key       *rsa.PrivateKey
	clientID  string
	claims    map[string]any
	tokenSeen map[string]string // form values of the last token request
	nonces    map[string]string // code -> nonce, captured at /authorize
}

func newTestIdP(t *testing.T, clientID string) *testIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &testIdP{key: key, clientID: clientID, tokenSeen: map[string]string{}, nonces: map[string]string{}}
	mux := echo.New()
	mux.HideBanner = true

	mux.GET("/.well-known/openid-configuration", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]any{
			"issuer":                                idp.ts.URL,
			"authorization_endpoint":                idp.ts.URL + "/authorize",
			"token_endpoint":                        idp.ts.URL + "/token",
			"jwks_uri":                              idp.ts.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	mux.GET("/jwks", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"alg": "RS256",
				"use": "sig",
				"kid": "test-key",
				"n":   base64.RawURLEncoding.EncodeToString(idp.key.N.Bytes()),
				"e":   "AQAB",
			}},
		})
	})

	mux.GET("/authorize", func(c echo.Context) error {
		if c.QueryParam("client_id") != idp.clientID {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "unauthorized_client"})
		}
		if c.QueryParam("code_challenge") == "" || c.QueryParam("code_challenge_method") != "S256" {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "pkce required"})
		}
		state := c.QueryParam("state")
		if state == "" {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "missing state"})
		}
		code := "code-" + state
		idp.nonces[code] = c.QueryParam("nonce")
		redirect := c.QueryParam("redirect_uri") +
			"?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(state)
		return c.Redirect(http.StatusFound, redirect)
	})

	mux.POST("/token", func(c echo.Context) error {
		if err := c.Request().ParseForm(); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid_form"})
		}
		for k, vals := range c.Request().PostForm {
			if len(vals) > 0 {
				idp.tokenSeen[k] = vals[0]
			}
		}
		if idp.tokenSeen["client_id"] != idp.clientID {
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		}
		if idp.tokenSeen["grant_type"] != "authorization_code" {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "unsupported_grant"})
		}
		if idp.tokenSeen["code_verifier"] == "" {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		}
		token, err := idp.idToken(idp.nonces[idp.tokenSeen["code"]])
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "server_error"})
		}
		return c.JSON(http.StatusOK, map[string]any{
			"access_token": "test-access",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token":     token,
		})
	})

	idp.ts = httptest.NewServer(mux)
	t.Cleanup(idp.ts.Close)
	return idp
}

// idToken issues a signed ID token with the IdP's claims plus the standard
// required ones.
func (idp *testIdP) idToken(nonce string) (string, error) {
	now := time.Now()
	claims := map[string]any{
		"iss": idp.ts.URL,
		"sub": "00000000-0000-0000-0000-000000000001",
		"aud": idp.clientID,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour).Unix(),
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	for k, v := range idp.claims {
		claims[k] = v
	}
	header := map[string]any{"alg": "RS256", "kid": "test-key"}
	return signJWT(idp.key, header, claims)
}

// signJWT produces a compact RSA-signed JWT (RS256).
func signJWT(key *rsa.PrivateKey, header, claims map[string]any) (string, error) {
	enc := func(v any) (string, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(raw), nil
	}
	h, err := enc(header)
	if err != nil {
		return "", err
	}
	p, err := enc(claims)
	if err != nil {
		return "", err
	}
	signing := h + "." + p
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// authedRouter builds the server with OIDC auth against the test IdP.
func authedRouter(t *testing.T, idp *testIdP, allowed []string) (*echo.Echo, *oidcAuth) {
	t.Helper()
	e, err := newRouter(config.Config{
		Auth: config.AuthConfig{
			AllowedGroups: allowed,
			OIDC: &config.OIDCConfig{
				Issuer:      idp.ts.URL,
				ClientID:    idp.clientID,
				RedirectURL: "http://doko.test/oidc/callback",
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The router registers the middleware first in the chain; find it by
	// driving a request instead of digging into echo internals.
	return e, nil
}

// get runs one request against the router and returns the recorder.
func get(t *testing.T, e *echo.Echo, path string, cookies ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if len(cookies) > 0 {
		req.Header.Set("Cookie", strings.Join(cookies, "; "))
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// cookieOf extracts the first Set-Cookie with the given name.
func cookieOf(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, v := range rec.Header().Values("Set-Cookie") {
		if strings.HasPrefix(v, name+"=") {
			parts := strings.SplitN(v, ";", 2)
			return strings.TrimPrefix(parts[0], name+"=")
		}
	}
	return ""
}

func TestOIDCFlowEndToEnd(t *testing.T) {
	idp := newTestIdP(t, "doko-web")
	idp.claims = map[string]any{
		"preferred_username": "alice",
		"groups":             []any{"family", "other"},
	}
	e, _ := authedRouter(t, idp, []string{"family"})

	// Public paths stay open.
	if rec := get(t, e, "/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200 (health must stay public)", rec.Code)
	}

	// Unauthenticated API requests get 401 JSON, not a redirect.
	rec := get(t, e, "/api/batches")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("api without session = %d, want 401", rec.Code)
	}

	// Unauthenticated browser navigations redirect to the IdP.
	rec = get(t, e, "/")
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/oidc/login") {
		t.Fatalf("browser without session = %d %q, want redirect to login", rec.Code, rec.Header().Get("Location"))
	}

	// Login starts the flow: signed flow cookie + PKCE challenge in the URL.
	rec = get(t, e, "/oidc/login")
	if rec.Code != http.StatusFound {
		t.Fatalf("login = %d", rec.Code)
	}
	authURL, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if authURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("authorization request must use PKCE S256")
	}
	state := authURL.Query().Get("state")
	if state == "" {
		t.Fatal("no state in authorization request")
	}
	flowCookie := "doko_oidc_flow=" + cookieOf(t, rec, "doko_oidc_flow")
	if flowCookie == "doko_oidc_flow=" {
		t.Fatal("no flow cookie set")
	}

	// The IdP redirects back with code + state; the callback exchanges the
	// code, verifies the ID token, and installs the session.
	callback := followAuthorize(t, idp, rec.Header().Get("Location"))
	rec = get(t, e, callback, flowCookie)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback = %d: %s", rec.Code, rec.Body.String())
	}
	session := cookieOf(t, rec, "doko_session")
	if session == "" {
		t.Fatal("no session cookie after callback")
	}
	// The PKCE verifier was sent to the token endpoint.
	if idp.tokenSeen["code_verifier"] == "" {
		t.Fatal("token exchange carried no PKCE verifier")
	}

	// The session now grants access to the UI.
	rec = get(t, e, "/", "doko_session="+session)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated / = %d, want 200", rec.Code)
	}

	// A tampered session is rejected.
	rec = get(t, e, "/", "doko_session="+session+"x")
	if rec.Code != http.StatusFound {
		t.Fatalf("tampered session = %d, want redirect to login", rec.Code)
	}

	// Logout clears the session.
	rec = get(t, e, "/oidc/logout", "doko_session="+session)
	if rec.Code != http.StatusFound {
		t.Fatalf("logout = %d", rec.Code)
	}
	rec = get(t, e, "/")
	if rec.Code != http.StatusFound {
		t.Fatalf("after logout / = %d, want redirect to login", rec.Code)
	}
}

func TestOIDCGroupRestriction(t *testing.T) {
	idp := newTestIdP(t, "doko-web")
	idp.claims = map[string]any{
		"preferred_username": "mallory",
		"groups":             []any{"strangers"},
	}
	e, _ := authedRouter(t, idp, []string{"family"})

	rec := get(t, e, "/oidc/login")
	flowCookie := "doko_oidc_flow=" + cookieOf(t, rec, "doko_oidc_flow")

	callback := followAuthorize(t, idp, rec.Header().Get("Location"))
	rec = get(t, e, callback, flowCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("callback for non-member = %d, want 403", rec.Code)
	}
	if cookieOf(t, rec, "doko_session") != "" {
		t.Fatal("non-member must not receive a session")
	}
}

func TestOIDCCallbackRejectsStateMismatch(t *testing.T) {
	idp := newTestIdP(t, "doko-web")
	e, _ := authedRouter(t, idp, nil)

	rec := get(t, e, "/oidc/login")
	flowCookie := "doko_oidc_flow=" + cookieOf(t, rec, "doko_oidc_flow")

	rec = get(t, e, "/oidc/callback?code=test-code&state=forged", flowCookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("forged state = %d, want 400", rec.Code)
	}

	// Without a flow cookie at all.
	rec = get(t, e, "/oidc/callback?code=test-code&state=x")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("callback without flow cookie = %d, want 400", rec.Code)
	}
}

// followAuthorize visits the IdP's authorization endpoint like a browser
// (one hop, no further redirects) and returns the path+query of the
// redirect back to Doko's callback.
func followAuthorize(t *testing.T, idp *testIdP, authURL string) string {
	t.Helper()
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize = %d, want 302", resp.StatusCode)
	}
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return back.Path + "?" + back.RawQuery
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
