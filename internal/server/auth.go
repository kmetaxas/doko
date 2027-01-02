// Browser authentication against an external OIDC identity provider
// (authorization-code flow with PKCE), gated by group membership.
//
// Doko itself stays stateless: the login in flight and the logged-in
// session are HMAC-signed cookies, nothing is stored server-side. ID tokens
// are verified against the issuer's published keys (discovery via
// go-oidc); the configured groups claim is checked against
// auth.allowed_groups, so only members of a permitted group ever reach the
// API or the Web UI.

package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/labstack/echo/v4"
	"golang.org/x/oauth2"

	"github.com/kmetaxas/doko/internal/config"
)

const (
	// sessionCookie carries the logged-in session.
	sessionCookie = "doko_session"
	// flowCookie carries one login attempt in flight (state + PKCE).
	flowCookie = "doko_oidc_flow"

	sessionTTL = 12 * time.Hour
	flowTTL    = 10 * time.Minute
)

// session is the signed payload of the session cookie.
type session struct {
	User string `json:"user"`
	Exp  int64  `json:"exp"`
}

// loginFlow is the signed payload of the flow cookie: the state binding,
// the PKCE verifier, and the OIDC nonce of one login attempt.
type loginFlow struct {
	State    string `json:"state"`
	Verifier string `json:"verifier"`
	Nonce    string `json:"nonce"`
	Exp      int64  `json:"exp"`
}

// oidcAuth authenticates browser users against an OIDC issuer.
type oidcAuth struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	cfg      config.OIDCConfig
	allowed  []string
	// key signs the session and flow cookies.
	key []byte
	// now is injectable for tests.
	now func() time.Time
}

// newOIDCAuth builds the authenticator from configuration, discovering the
// issuer's endpoints and keys. It fails fast at startup: a misconfigured
// issuer must not yield a silently open server.
func newOIDCAuth(ctx context.Context, cfg config.AuthConfig) (*oidcAuth, error) {
	if cfg.OIDC == nil {
		return nil, errors.New("server: auth middleware requires auth.oidc")
	}
	o := *cfg.OIDC
	if o.GroupsClaim == "" {
		o.GroupsClaim = "groups"
	}
	if o.UsernameClaim == "" {
		o.UsernameClaim = "preferred_username"
	}

	client := &http.Client{Timeout: 15 * time.Second}
	if o.CAFile != "" || o.Insecure {
		tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if o.CAFile != "" {
			pem, err := os.ReadFile(o.CAFile)
			if err != nil {
				return nil, fmt.Errorf("server: auth.oidc.ca_file: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("server: auth.oidc.ca_file: no certificates found in %q", o.CAFile)
			}
			tlsCfg.RootCAs = pool
		}
		if o.Insecure {
			tlsCfg.InsecureSkipVerify = true
		}
		client.Transport = &http.Transport{TLSClientConfig: tlsCfg}
	}

	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), o.Issuer)
	if err != nil {
		return nil, fmt.Errorf("server: discover oidc issuer %q: %w", o.Issuer, err)
	}

	secret := ""
	if o.ClientSecretFile != "" {
		raw, err := os.ReadFile(o.ClientSecretFile)
		if err != nil {
			return nil, fmt.Errorf("server: auth.oidc.client_secret_file: %w", err)
		}
		secret = strings.TrimSpace(string(raw))
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("server: generate session key: %w", err)
	}

	return &oidcAuth{
		oauth: &oauth2.Config{
			ClientID:     o.ClientID,
			ClientSecret: secret,
			RedirectURL:  o.RedirectURL,
			Endpoint:     provider.Endpoint(),
			Scopes:       []string{oidc.ScopeOpenID},
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: o.ClientID}),
		cfg:      o,
		allowed:  cfg.AllowedGroups,
		key:      key,
		now:      time.Now,
	}, nil
}

// register mounts the auth middleware and the OIDC routes on the router.
func (a *oidcAuth) register(e *echo.Echo) {
	e.Use(a.middleware)
	e.GET("/oidc/login", a.login)
	e.GET("/oidc/callback", a.callback)
	e.GET("/oidc/logout", a.logout)
}

// publicPath reports whether a request path is reachable without a session:
// the health probe and the login flow itself.
func publicPath(p string) bool {
	switch p {
	case "/healthz", "/oidc/login", "/oidc/callback", "/oidc/logout":
		return true
	}
	return false
}

// middleware gates every request behind a valid session. API requests are
// answered with 401 JSON; browser navigations are redirected to the IdP.
func (a *oidcAuth) middleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		p := c.Request().URL.Path
		if publicPath(p) {
			return next(c)
		}
		if s, ok := a.sessionFrom(c); ok {
			c.Set("username", s.User)
			return next(c)
		}
		if strings.HasPrefix(p, "/api/") {
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		}
		return c.Redirect(http.StatusFound, "/oidc/login")
	}
}

// login starts the authorization-code flow: state, PKCE verifier, and nonce
// are bound in a short-lived signed cookie, then the browser is sent to
// the issuer's authorization endpoint.
func (a *oidcAuth) login(c echo.Context) error {
	state, err := randomToken(16)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "login failed")
	}
	verifier, err := randomToken(32)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "login failed")
	}
	nonce, err := randomToken(16)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "login failed")
	}

	fl := loginFlow{
		State:    state,
		Verifier: verifier,
		Nonce:    nonce,
		Exp:      a.now().Add(flowTTL).Unix(),
	}
	challenge := base64.RawURLEncoding.EncodeToString(sha256Sum([]byte(verifier)))
	authURL := a.oauth.AuthCodeURL(state,
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
		oidc.Nonce(nonce))

	a.setCookie(c, flowCookie, a.sign(fl), a.now().Add(flowTTL))
	return c.Redirect(http.StatusFound, authURL)
}

// callback completes the login: it exchanges the code (with the PKCE
// verifier from the flow cookie), verifies the ID token, enforces the
// group restriction, and installs the session cookie.
func (a *oidcAuth) callback(c echo.Context) error {
	ck, err := c.Cookie(flowCookie)
	if err != nil || ck.Value == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "no login in progress")
	}
	var fl loginFlow
	if err := a.unsign(ck.Value, &fl); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "login session invalid")
	}
	if fl.Exp < a.now().Unix() {
		return echo.NewHTTPError(http.StatusBadRequest, "login attempt expired; try again")
	}
	if qp := c.QueryParam("error"); qp != "" {
		return echo.NewHTTPError(http.StatusBadRequest, "identity provider rejected the login")
	}
	if c.QueryParam("state") != fl.State {
		return echo.NewHTTPError(http.StatusBadRequest, "login state mismatch")
	}

	tok, err := a.oauth.Exchange(c.Request().Context(), c.QueryParam("code"),
		oauth2.SetAuthURLParam("code_verifier", fl.Verifier))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "code exchange failed")
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok || rawID == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "no id token from identity provider")
	}
	idToken, err := a.verifier.Verify(c.Request().Context(), rawID)
	if err != nil {
		return echo.NewHTTPError(http.StatusUnauthorized, "id token verification failed")
	}
	if idToken.Nonce != fl.Nonce {
		return echo.NewHTTPError(http.StatusUnauthorized, "id token nonce mismatch")
	}

	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return echo.NewHTTPError(http.StatusUnauthorized, "unreadable id token claims")
	}
	user := claimString(claims, a.cfg.UsernameClaim)
	if user == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "id token carries no username claim")
	}
	if len(a.allowed) > 0 {
		groups := claimStrings(claims, a.cfg.GroupsClaim)
		if !anyAllowed(a.allowed, groups) {
			return echo.NewHTTPError(http.StatusForbidden,
				"access denied: you are not a member of a permitted group")
		}
	}

	s := session{User: user, Exp: a.now().Add(sessionTTL).Unix()}
	a.setCookie(c, sessionCookie, a.sign(s), a.now().Add(sessionTTL))
	a.clearCookie(c, flowCookie)
	return c.Redirect(http.StatusFound, "/")
}

// logout clears the session cookie.
func (a *oidcAuth) logout(c echo.Context) error {
	a.clearCookie(c, sessionCookie)
	return c.Redirect(http.StatusFound, "/")
}

// sessionFrom returns the valid session behind the request, if any.
func (a *oidcAuth) sessionFrom(c echo.Context) (session, bool) {
	ck, err := c.Cookie(sessionCookie)
	if err != nil || ck.Value == "" {
		return session{}, false
	}
	var s session
	if err := a.unsign(ck.Value, &s); err != nil {
		return session{}, false
	}
	if s.User == "" || s.Exp < a.now().Unix() {
		return session{}, false
	}
	return s, true
}

// sign produces a tamper-proof cookie value: base64(payload).base64(hmac).
func (a *oidcAuth) sign(payload any) string {
	raw, _ := json.Marshal(payload) // payload types are plain structs
	mac := hmac.New(sha256.New, a.key)
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// unsign verifies a cookie value produced by sign and decodes the payload.
func (a *oidcAuth) unsign(value string, into any) error {
	parts := strings.SplitN(value, ".", 2)
	if len(parts) != 2 {
		return errors.New("malformed cookie value")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return err
	}
	sum, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write(raw)
	if !hmac.Equal(mac.Sum(nil), sum) {
		return errors.New("cookie signature mismatch")
	}
	return json.Unmarshal(raw, into)
}

// setCookie writes a session or flow cookie. Secure is only set when Doko
// itself is served over https, so local http deployments still work.
func (a *oidcAuth) setCookie(c echo.Context, name, value string, expires time.Time) {
	c.SetCookie(&http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(a.cfg.RedirectURL, "https://"),
	})
}

func (a *oidcAuth) clearCookie(c echo.Context, name string) {
	c.SetCookie(&http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// claimString reads a string claim.
func claimString(claims map[string]any, name string) string {
	v, ok := claims[name].(string)
	if !ok {
		return ""
	}
	return v
}

// claimStrings reads a claim as a list of strings, tolerating scalar values
// and non-string entries (providers emit UUIDs as strings; a scalar is
// treated as a single-member list).
func claimStrings(claims map[string]any, name string) []string {
	v, ok := claims[name]
	if !ok {
		return nil
	}
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{t}
	default:
		return nil
	}
}

// anyAllowed reports whether the group lists intersect.
func anyAllowed(allowed, groups []string) bool {
	for _, g := range groups {
		for _, want := range allowed {
			if g == want {
				return true
			}
		}
	}
	return false
}

// randomToken returns n bytes of randomness, base64url-encoded (43+ chars
// for n >= 32, satisfying the PKCE verifier length minimum).
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}
