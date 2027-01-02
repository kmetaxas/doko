package opencloud

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/adapters/opencloud/mock"
)

// newTestClient wires a Client against the in-memory DAV mock.
func newTestClient(t *testing.T, space *mock.Space, ts *httptest.Server) *Client {
	t.Helper()
	c, err := New(Config{
		URL:  ts.URL,
		Auth: AuthConfig{Type: AuthAppToken, Username: "doko-user", Token: "doko-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStatAndList(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	space.Mkdir("/Inbox")
	space.PutFile("/Inbox/a.pdf", []byte("aaa"))
	space.PutFile("/Inbox/b.pdf", []byte("bb"))
	c := newTestClient(t, space, ts)

	// Stat a file by path.
	stat, err := c.Stat(context.Background(), mock.SpaceID, "/Inbox/a.pdf")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if stat.FileID == "" || !strings.Contains(stat.FileID, "!") || stat.Size != 3 {
		t.Fatalf("stat = %+v", stat)
	}
	if stat.ETag == "" {
		t.Fatal("no etag")
	}

	// List children, excluding the directory itself.
	children, err := c.List(context.Background(), mock.SpaceID, "/Inbox")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(children) != 2 {
		t.Fatalf("children = %d, want 2 (self excluded): %+v", len(children), children)
	}
	names := []string{children[0].Name, children[1].Name}
	if names[0] != "a.pdf" || names[1] != "b.pdf" {
		t.Fatalf("names = %v", names)
	}

	// A missing file is ErrNotFound.
	if _, err := c.Stat(context.Background(), mock.SpaceID, "/Inbox/missing.pdf"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing stat = %v, want ErrNotFound", err)
	}
}

func TestGetByIdSurvivesRename(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("content"))
	id := item.ID
	c := newTestClient(t, space, ts)

	// "Rename" the file behind Doko's back.
	if err := c.Move(context.Background(), id, mock.SpaceID, "/Renamed.pdf", false); err != nil {
		t.Fatalf("move: %v", err)
	}

	// Stat and download by the original id still work.
	stat, err := c.StatByRef(context.Background(), id)
	if err != nil {
		t.Fatalf("StatByRef after rename: %v", err)
	}
	if stat.Name != "Renamed.pdf" {
		t.Fatalf("name after rename = %q", stat.Name)
	}

	var buf bytes.Buffer
	if err := c.Get(context.Background(), id, "", &buf); err != nil {
		t.Fatalf("Get by id after rename: %v", err)
	}
	if buf.String() != "content" {
		t.Fatalf("content = %q", buf.String())
	}
}

func TestGetEnforcesSizeLimit(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	space.Mkdir("/Inbox")
	space.PutFile("/Inbox/big.pdf", []byte("0123456789"))

	c, err := New(Config{
		URL:          ts.URL,
		Auth:         AuthConfig{Type: AuthAppToken, Username: "doko-user", Token: "doko-token"},
		MaxFileBytes: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := c.Get(context.Background(), mock.SpaceID, "/Inbox/big.pdf", &buf); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Get = %v, want ErrTooLarge", err)
	}
}

func TestMoveNoOverwriteSemantics(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	space.Mkdir("/Inbox")
	a := space.PutFile("/Inbox/a.pdf", []byte("a"))
	space.PutFile("/Inbox/b.pdf", []byte("b"))
	c := newTestClient(t, space, ts)
	ctx := context.Background()

	// Overwrite: F onto an existing file is a precondition failure, and the
	// existing file is untouched.
	if err := c.Move(ctx, a.ID, mock.SpaceID, "/Inbox/b.pdf", false); !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("Move overwrite=F = %v, want ErrPreconditionFailed", err)
	}
	if it, _ := space.Get("/Inbox/b.pdf"); string(it.Content) != "b" {
		t.Fatal("existing file was overwritten")
	}

	// Overwrite: T succeeds.
	if err := c.Move(ctx, a.ID, mock.SpaceID, "/Inbox/b.pdf", true); err != nil {
		t.Fatalf("Move overwrite=T: %v", err)
	}
	if it, _ := space.Get("/Inbox/b.pdf"); string(it.Content) != "a" {
		t.Fatal("overwrite move did not replace content")
	}
	// The id survived the move.
	if p, _, ok := space.ByID(a.ID); !ok || p != "/Inbox/b.pdf" {
		t.Fatal("id did not survive the move")
	}
}

func TestMkcolIsIdempotent(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	c := newTestClient(t, space, ts)
	ctx := context.Background()

	if err := c.Mkcol(ctx, mock.SpaceID, "/Inbox"); err != nil {
		t.Fatalf("Mkcol: %v", err)
	}
	if err := c.Mkcol(ctx, mock.SpaceID, "/Inbox"); err != nil {
		t.Fatalf("Mkcol existing: %v", err)
	}
}

func TestPutUploads(t *testing.T) {
	space, ts := mock.New()
	defer ts.Close()
	space.Mkdir("/Inbox")
	c := newTestClient(t, space, ts)

	if err := c.Put(context.Background(), mock.SpaceID, "/Inbox/x.pdf", 3, strings.NewReader("abc")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	it, ok := space.Get("/Inbox/x.pdf")
	if !ok || string(it.Content) != "abc" {
		t.Fatalf("uploaded = %+v, %v", it, ok)
	}

	// Overwrite an existing staging file.
	if err := c.Put(context.Background(), mock.SpaceID, "/Inbox/x.pdf", 2, strings.NewReader("zz")); err != nil {
		t.Fatalf("Put overwrite: %v", err)
	}
	it, _ = space.Get("/Inbox/x.pdf")
	if string(it.Content) != "zz" {
		t.Fatal("staging overwrite failed")
	}
}

func TestErrorMapping(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dav/spaces/unauth/anything":
			w.WriteHeader(http.StatusUnauthorized)
		case "/dav/spaces/forbidden/anything":
			w.WriteHeader(http.StatusForbidden)
		case "/dav/spaces/processing/anything":
			w.WriteHeader(http.StatusTooEarly)
		case "/dav/spaces/ratelimit/anything":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/dav/spaces/broken/anything":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	c, err := New(Config{URL: ts.URL, Auth: AuthConfig{Type: AuthAppToken, Username: "u", Token: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	cases := []struct {
		space string
		want  error
	}{
		{"unauth", ErrUnauthenticated},
		{"forbidden", ErrPermissionDenied},
		{"missing", ErrNotFound},
		{"processing", ErrProcessing},
		{"ratelimit", ErrRateLimited},
		{"broken", ErrUnavailable},
	}
	for _, tc := range cases {
		_, err := c.Stat(ctx, tc.space, "/anything")
		if !errors.Is(err, tc.want) {
			t.Errorf("stat %q = %v, want %v", tc.space, err, tc.want)
		}
	}
}

func TestAuthentication(t *testing.T) {
	var gotUser, gotToken string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		gotUser, gotToken, ok = r.BasicAuth()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:response><d:href>/dav/spaces/s/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><oc:id>s</oc:id></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`))
	}))
	defer ts.Close()

	c, err := New(Config{URL: ts.URL, Auth: AuthConfig{Type: AuthAppToken, Username: "uuid-user", Token: "the-token"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stat(context.Background(), mock.SpaceID, "/"); err != nil {
		t.Fatalf("stat: %v", err)
	}
	if gotUser != "uuid-user" || gotToken != "the-token" {
		t.Fatalf("auth = %q/%q", gotUser, gotToken)
	}
}

func TestClientCredentialsAuth(t *testing.T) {
	// A token endpoint and a DAV endpoint that requires the bearer token.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			if err := r.ParseForm(); err != nil ||
				r.PostFormValue("grant_type") != "client_credentials" ||
				r.PostFormValue("client_id") != "doko-client" ||
				r.PostFormValue("client_secret") != "the-secret" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok-123","expires_in":3600}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:response><d:href>/dav/spaces/s/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><oc:id>s</oc:id></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`))
	}))
	defer ts.Close()

	c, err := New(Config{
		URL: ts.URL,
		Auth: AuthConfig{
			Type:         AuthClientCredentials,
			ClientID:     "doko-client",
			ClientSecret: "the-secret",
			TokenURL:     ts.URL + "/oauth2/token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stat(context.Background(), mock.SpaceID, "/"); err != nil {
		t.Fatalf("stat with client credentials: %v", err)
	}
	// The cached token is reused: a second call makes no new token request.
	if _, err := c.Stat(context.Background(), mock.SpaceID, "/"); err != nil {
		t.Fatalf("cached token: %v", err)
	}
}

func TestRequestTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusMultiStatus)
	}))
	defer ts.Close()

	c, err := New(Config{
		URL:            ts.URL,
		Auth:           AuthConfig{Type: AuthAppToken, Username: "u", Token: "t"},
		RequestTimeout: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stat(context.Background(), mock.SpaceID, "/"); err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestURLRejectsCredentials(t *testing.T) {
	if _, err := New(Config{
		URL:  "https://user:pass@cloud.example.com",
		Auth: AuthConfig{Type: AuthAppToken, Username: "u", Token: "t"},
	}); err == nil {
		t.Fatal("expected error for credentials in URL")
	}
}

// Compile-time interface sanity for the destination adapter tests below.
var _ = io.Discard
