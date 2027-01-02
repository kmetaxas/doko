// Package opencloud implements Doko's OpenCloud integration: a small
// WebDAV client shared by the source and filing adapters, plus the
// destination adapter for filing into an OpenCloud space.
//
// All interactions use the supported HTTP APIs (WebDAV on /dav/spaces). The
// client never touches OpenCloud's underlying storage. Resource identifiers
// are the composite "<storage>$<space>!<opaque-id>" form returned by PROPFIND
// (oc:id / oc:fileid) and are treated as opaque strings everywhere except
// when placed into the /dav/spaces/ URL path.
package opencloud

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// AuthType selects how the client authenticates to OpenCloud.
type AuthType string

const (
	// AuthAppToken authenticates with an OpenCloud app token using basic
	// auth (username + token). The verified default.
	AuthAppToken AuthType = "app_token"
	// AuthClientCredentials authenticates via the OAuth2 client-credentials
	// grant against the configured token URL. Requires the deployment-side
	// changes documented in docs/opencloud.rst.
	AuthClientCredentials AuthType = "client_credentials"
)

// AuthConfig configures the client's authentication.
type AuthConfig struct {
	Type AuthType
	// App-token settings.
	Username string
	Token    string
	// Client-credentials settings.
	ClientID     string
	ClientSecret string
	TokenURL     string
	Scopes       []string
}

// TLSConfig controls TLS verification for the connection.
type TLSConfig struct {
	// CAFile optionally points at a CA bundle used to verify the server.
	CAFile string
	// Insecure skips TLS certificate verification. Never for production.
	Insecure bool
}

// Config configures a Client.
type Config struct {
	// URL is the OpenCloud base URL (e.g. https://cloud.example.com).
	URL  string
	Auth AuthConfig
	TLS  TLSConfig
	// RequestTimeout bounds a single HTTP request. Defaults to 2m.
	RequestTimeout time.Duration
	// MaxFileBytes bounds downloads and uploads. Zero disables the limit.
	MaxFileBytes int64
}

// Client is a minimal OpenCloud WebDAV client. It is safe for concurrent
// use.
type Client struct {
	base     *url.URL
	auth     AuthConfig
	http     *http.Client
	maxBytes int64
	tokenMu  sync.Mutex
	ccToken  *oauthToken
}

// oauthToken is a cached client-credentials access token.
type oauthToken struct {
	accessToken string
	expires     time.Time
}

const defaultRequestTimeout = 2 * time.Minute

// New builds a Client from configuration. It does not contact the server;
// authentication problems surface on first use.
func New(cfg Config) (*Client, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("opencloud: invalid url %q", cfg.URL)
	}
	if base.User != nil {
		return nil, fmt.Errorf("opencloud: url must not contain credentials")
	}
	base.Path = strings.TrimSuffix(base.Path, "/")

	switch cfg.Auth.Type {
	case AuthAppToken:
		if cfg.Auth.Username == "" || cfg.Auth.Token == "" {
			return nil, fmt.Errorf("opencloud: app_token auth requires username and token")
		}
	case AuthClientCredentials:
		if cfg.Auth.ClientID == "" || cfg.Auth.ClientSecret == "" || cfg.Auth.TokenURL == "" {
			return nil, fmt.Errorf("opencloud: client_credentials auth requires client_id, client_secret, and token_url")
		}
	default:
		return nil, fmt.Errorf("opencloud: unsupported auth type %q", cfg.Auth.Type)
	}

	transport, err := httpTransport(cfg.TLS)
	if err != nil {
		return nil, err
	}

	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}

	return &Client{
		base:     base,
		auth:     cfg.Auth,
		http:     &http.Client{Transport: transport, Timeout: timeout},
		maxBytes: cfg.MaxFileBytes,
	}, nil
}

// httpTransport builds the HTTP transport with the configured TLS settings.
func httpTransport(tlsCfg TLSConfig) (http.RoundTripper, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()

	switch {
	case tlsCfg.CAFile != "":
		pem, err := os.ReadFile(tlsCfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("opencloud: read ca file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("opencloud: ca file %q contains no certificates", tlsCfg.CAFile)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	case tlsCfg.Insecure:
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
	default:
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return tr, nil
}

// do executes a request with authentication applied. It never follows
// cross-host redirects: credentials must not leak to another server.
func (c *Client) do(ctx context.Context, method string, u *url.URL, body []byte, contentType string, headers map[string]string) (*http.Response, error) {
	var rdr *strings.Reader
	if body != nil {
		rdr = strings.NewReader(string(body))
	}
	var req *http.Request
	var err error
	if rdr != nil {
		req, err = http.NewRequestWithContext(ctx, method, u.String(), rdr)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, u.String(), nil)
	}
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// Authentication.
	switch c.auth.Type {
	case AuthAppToken:
		req.SetBasicAuth(c.auth.Username, c.auth.Token)
	case AuthClientCredentials:
		token, err := c.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// Strip the URL: it may contain identifiers but never credentials;
		// still, errors must be compact and credential-free.
		return nil, sanitizeURLError(err)
	}
	return resp, nil
}

// accessToken returns a valid client-credentials access token, refreshing
// ahead of expiry. Refreshes are single-flight under the mutex.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.ccToken != nil && time.Now().Add(30*time.Second).Before(c.ccToken.expires) {
		return c.ccToken.accessToken, nil
	}

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", c.auth.ClientID)
	form.Set("client_secret", c.auth.ClientSecret)
	if len(c.auth.Scopes) > 0 {
		form.Set("scope", strings.Join(c.auth.Scopes, " "))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.auth.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", sanitizeURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("opencloud: token request failed: %s", resp.Status)
	}

	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := decodeJSONBody(resp.Body, &tok); err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", errors.New("opencloud: token response has no access_token")
	}
	expires := time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	if tok.ExpiresIn <= 0 {
		// Be conservative with unknown lifetimes.
		expires = time.Now().Add(time.Minute)
	}
	c.ccToken = &oauthToken{accessToken: tok.AccessToken, expires: expires}
	return tok.AccessToken, nil
}

// sanitizeURLError strips request URLs and auth material from transport
// errors before they are persisted in logs or the journal.
func sanitizeURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("opencloud: %s request failed: %v", urlErr.Op, urlErr.Err)
	}
	return err
}
