// Package mock is an in-memory WebDAV server for testing Doko's OpenCloud
// adapters against the wire protocol they really speak: PROPFIND
// multistatus envelopes, resource-id addressing, MOVE with Overwrite, and
// the status codes OpenCloud returns. It is test support only.
package mock

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
)

// Item is one in-memory resource.
type Item struct {
	Content []byte
	IsDir   bool
	// ID is the durable resource id; it survives moves within the space.
	ID string
	// ETag changes whenever the content changes.
	ETag string
}

// Space is one in-memory OpenCloud space. The zero value is ready for use.
type Space struct {
	mu    sync.Mutex
	items map[string]*Item // path (e.g. "/Inbox/a.pdf") -> item
}

const (
	// StorageID and SpaceID form the composite prefix used in ids.
	StorageID = "storage-users-1"
	SpaceID   = "storage-users-1$family-space"
)

// New returns an empty Space served by a new httptest.Server.
func New() (*Space, *httptest.Server) {
	s := &Space{items: map[string]*Item{}}
	// Root always exists.
	s.items["/"] = &Item{IsDir: true, ID: SpaceID}
	ts := httptest.NewServer(http.HandlerFunc(s.handle))
	return s, ts
}

// PutFile stores content at the path, assigning a fresh resource id, and
// returns the item.
func (s *Space) PutFile(remotePath string, content []byte) *Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(remotePath, content)
}

func (s *Space) putLocked(remotePath string, content []byte) *Item {
	it := s.items[remotePath]
	if it == nil {
		it = &Item{ID: StorageID + "$family-space!" + newUUID()}
		s.items[remotePath] = it
	}
	it.Content = content
	it.ETag = `"` + newUUID() + `"`
	return it
}

// Mkdir creates a directory.
func (s *Space) Mkdir(remotePath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items[remotePath] == nil {
		s.items[remotePath] = &Item{IsDir: true, ID: StorageID + "$family-space!" + newUUID()}
	}
}

// Get returns the item at the path (by path) — test-facing lookup.
func (s *Space) Get(remotePath string) (*Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[remotePath]
	return it, ok
}

// ByID resolves an item's current path by its durable id — the rename-proof
// lookup retrieval depends on.
func (s *Space) ByID(id string) (string, *Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, it := range s.items {
		if it.ID == id {
			return p, it, true
		}
	}
	return "", nil, false
}

// handle routes one WebDAV request.
func (s *Space) handle(w http.ResponseWriter, r *http.Request) {
	// Basic auth, mirroring OpenCloud's app-token mechanism.
	username, token, ok := r.BasicAuth()
	if !ok || username != "doko-user" || token != "doko-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if !strings.HasPrefix(r.URL.Path, "/dav/spaces/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/dav/spaces/")
	ref, relPath := splitRef(rest)

	switch r.Method {
	case "PROPFIND":
		s.propfind(w, r, ref, relPath)
	case http.MethodGet:
		s.get(w, r, ref, relPath)
	case http.MethodPut:
		s.put(w, r, ref, relPath)
	case "MKCOL":
		s.mkcol(w, ref, relPath)
	case "MOVE":
		s.move(w, r, ref, relPath)
	case http.MethodDelete:
		s.delete(w, ref, relPath)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

// splitRef splits "<ref>[/path]" into the ref and path. A ref containing
// "!" is a full resource id and must carry no path.
func splitRef(rest string) (string, string) {
	if i := strings.Index(rest, "/"); i >= 0 {
		return rest[:i], rest[i:]
	}
	return rest, ""
}

// resolve finds the item addressed by (ref, relPath): by id when ref
// contains "!", otherwise by path.
func (s *Space) resolve(ref, relPath string) (string, *Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.Contains(ref, "!") {
		for p, it := range s.items {
			if it.ID == ref {
				return p, it, true
			}
		}
		return "", nil, false
	}
	p := relPath
	if p == "" {
		p = "/"
	}
	it, ok := s.items[p]
	return p, it, ok
}

func (s *Space) propfind(w http.ResponseWriter, r *http.Request, ref, relPath string) {
	p, it, ok := s.resolve(ref, relPath)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	depth := r.Header.Get("Depth")

	var responses []string
	responses = append(responses, propfindResponse(p, it))
	if depth == "1" && it.IsDir {
		for _, child := range s.childrenLocked(p) {
			responses = append(responses, propfindResponse(child.path, child.item))
		}
	}

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusMultiStatus)
	fmt.Fprintf(w, `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">%s</d:multistatus>`,
		strings.Join(responses, ""))
}

// childEntry is one directory child: its path and item.
type childEntry struct {
	path string
	item *Item
}

// childrenLocked lists the direct children of dir in sorted order (name),
// mirroring the deterministic listing a real server returns.
func (s *Space) childrenLocked(dir string) []childEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := dir
	if prefix == "/" {
		prefix = ""
	}
	paths := make([]string, 0)
	for p := range s.items {
		if p == dir || p == "/" {
			continue
		}
		if !strings.HasPrefix(p, prefix+"/") {
			continue
		}
		rest := strings.TrimPrefix(p, prefix+"/")
		if strings.Contains(rest, "/") {
			continue // not a direct child
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]childEntry, 0, len(paths))
	for _, p := range paths {
		out = append(out, childEntry{path: p, item: s.items[p]})
	}
	return out
}

// propfindResponse renders one multistatus <d:response>.
func propfindResponse(p string, it *Item) string {
	href := "/dav/spaces/" + SpaceID + p
	okProps := []string{
		"<d:resourcetype>" + func() string {
			if it.IsDir {
				return "<d:collection/>"
			}
			return ""
		}() + "</d:resourcetype>",
		fmt.Sprintf("<d:getetag>%s</d:getetag>", it.ETag),
		"<oc:id>" + it.ID + "</oc:id>",
		"<oc:fileid>" + it.ID + "</oc:fileid>",
	}
	notFoundProps := []string{}
	if it.IsDir {
		notFoundProps = append(notFoundProps, "<d:getcontentlength/>")
	} else {
		okProps = append(okProps, fmt.Sprintf("<d:getcontentlength>%d</d:getcontentlength>", len(it.Content)))
	}
	name := path.Base(strings.TrimSuffix(p, "/"))
	okProps = append(okProps, "<oc:name>"+xmlEscape(name)+"</oc:name>")

	out := "<d:response><d:href>" + href + "</d:href>" +
		"<d:propstat><d:prop>" + strings.Join(okProps, "") + "</d:prop>" +
		"<d:status>HTTP/1.1 200 OK</d:status></d:propstat>"
	if len(notFoundProps) > 0 {
		out += "<d:propstat><d:prop>" + strings.Join(notFoundProps, "") + "</d:prop>" +
			"<d:status>HTTP/1.1 404 Not Found</d:status></d:propstat>"
	}
	return out + "</d:response>"
}

func xmlEscape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (s *Space) get(w http.ResponseWriter, r *http.Request, ref, relPath string) {
	_, it, ok := s.resolve(ref, relPath)
	if !ok || it.IsDir {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(it.Content)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(it.Content)
}

func (s *Space) put(w http.ResponseWriter, r *http.Request, ref, relPath string) {
	if strings.Contains(ref, "!") {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	existed := s.items[relPath] != nil
	s.putLocked(relPath, body)
	if existed {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

func (s *Space) mkcol(w http.ResponseWriter, ref, relPath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items[relPath] != nil {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.items[relPath] = &Item{IsDir: true, ID: StorageID + "$family-space!" + newUUID()}
	w.WriteHeader(http.StatusCreated)
}

func (s *Space) move(w http.ResponseWriter, r *http.Request, ref, relPath string) {
	dest := r.Header.Get("Destination")
	overwrite := r.Header.Get("Overwrite") != "F"

	srcPath, it, ok := s.resolve(ref, relPath)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	destPath, err := destPathFromURL(dest)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items[destPath] != nil && !overwrite {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	delete(s.items, srcPath)
	s.items[destPath] = it
	w.WriteHeader(http.StatusCreated)
}

func (s *Space) delete(w http.ResponseWriter, ref, relPath string) {
	p, _, ok := s.resolve(ref, relPath)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, p)
	w.WriteHeader(http.StatusNoContent)
}

// destPathFromURL extracts the path after /dav/spaces/{space} from an
// absolute Destination URL.
func destPathFromURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(u.Path, "/dav/spaces/") {
		return "", fmt.Errorf("destination outside the spaces tree")
	}
	rest := strings.TrimPrefix(u.Path, "/dav/spaces/")
	_, p := splitRef(rest)
	if p == "" {
		p = "/"
	}
	return p, nil
}

// newUUID returns a random UUID-shaped string.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b[:])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

// Paths returns all item paths sorted (test introspection).
func (s *Space) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.items))
	for p := range s.items {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
