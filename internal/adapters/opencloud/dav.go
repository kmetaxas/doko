package opencloud

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// davURL builds the URL for a space-relative WebDAV path. ref is either a
// space id ("storage$space") for path addressing, or a full resource id
// ("storage$space!opaque") for identity-based addressing; relPath must be
// empty for full resource ids.
func (c *Client) davURL(ref, relPath string) (*url.URL, error) {
	if ref == "" {
		return nil, errors.New("opencloud: empty space reference")
	}
	if relPath != "" && strings.Contains(ref, "!") {
		return nil, errors.New("opencloud: resource id cannot carry a path")
	}
	p := ""
	if relPath != "" {
		p = relPath
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		p = path.Clean(p)
		if p == "." {
			p = ""
		}
		if p == "/.." || strings.HasPrefix(p, "/../") {
			return nil, fmt.Errorf("opencloud: path %q escapes the space", relPath)
		}
	}

	u := *c.base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/dav/spaces/" + ref + p
	return &u, nil
}

// StatResult is the metadata of one remote resource.
type StatResult struct {
	// Href is the response href, kept for parent/child distinction.
	Href string
	// FileID is the composite resource id (storage$space!opaque). It is the
	// durable, rename-surviving identity Doko persists.
	FileID string
	// ETag is the observed change token.
	ETag string
	// Size is the byte size for files.
	Size int64
	// ModTime is the last-modified time.
	ModTime time.Time
	// IsDir reports a collection.
	IsDir bool
	// Name is the resource's own name.
	Name string
}

// propfindBody is the PROPFIND request body asking for the properties Doko
// uses: identity (oc:id), change token, size, and time.
const propfindBody = `<?xml version="1.0" encoding="utf-8"?>` +
	`<d:propfind xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">` +
	`<d:prop>` +
	`<d:resourcetype/><d:getetag/><d:getcontentlength/><d:getlastmodified/>` +
	`<d:displayname/><oc:id/><oc:fileid/><oc:name/>` +
	`</d:prop>` +
	`</d:propfind>`

// multistatus mirrors the WebDAV 207 response envelope.
type multistatus struct {
	Responses []davResponse `xml:"response"`
}

// davResponse is one resource's result in a multistatus body.
type davResponse struct {
	Href     string        `xml:"href"`
	Propstat []davPropstat `xml:"propstat"`
}

// davPropstat is one property-with-status group.
type davPropstat struct {
	Status string   `xml:"status"`
	Prop   davProps `xml:"prop"`
}

// davProps carries the individual property values. Namespace prefixes are
// irrelevant for matching: the local names are unambiguous here.
//
// resourcetype is decoded through a nested struct because encoding/xml's
// "a>b" leaf paths never match empty elements, and <d:collection/> is
// always empty; the nested slice records the element's presence instead.
type davProps struct {
	Resourcetype struct {
		Collection []struct{} `xml:"collection"`
	} `xml:"resourcetype"`
	ETag        string `xml:"getetag"`
	ContentLen  string `xml:"getcontentlength"`
	LastMod     string `xml:"getlastmodified"`
	DisplayName string `xml:"displayname"`
	ID          string `xml:"id"`
	FileID      string `xml:"fileid"`
	Name        string `xml:"name"`
}

// Stat returns the metadata of one resource, addressed by space and path.
func (c *Client) Stat(ctx context.Context, spaceID, remotePath string) (StatResult, error) {
	results, err := c.propfind(ctx, spaceID, remotePath, "0")
	if err != nil {
		return StatResult{}, err
	}
	if len(results) != 1 {
		return StatResult{}, fmt.Errorf("%w: propfind returned %d results for %q",
			ErrUnavailable, len(results), remotePath)
	}
	return results[0], nil
}

// StatByRef returns the metadata of one resource, addressed by its durable
// resource id. This is the retrieval path that survives renames and moves
// within the space.
func (c *Client) StatByRef(ctx context.Context, fileID string) (StatResult, error) {
	results, err := c.propfind(ctx, fileID, "", "0")
	if err != nil {
		return StatResult{}, err
	}
	if len(results) != 1 {
		return StatResult{}, fmt.Errorf("%w: propfind by ref returned %d results",
			ErrUnavailable, len(results))
	}
	return results[0], nil
}

// List returns the immediate children of a remote directory (Depth 1),
// excluding the directory itself.
func (c *Client) List(ctx context.Context, spaceID, remotePath string) ([]StatResult, error) {
	u, err := c.davURL(spaceID, remotePath)
	if err != nil {
		return nil, err
	}
	results, err := c.propfindURL(ctx, u, "1")
	if err != nil {
		return nil, err
	}

	// The requested directory itself is one of the results; the server
	// stats it first (verified in the 9.3.0 spaces handler). Filter by
	// comparing hrefs to be safe rather than relying on ordering.
	selfPath := strings.TrimSuffix(u.EscapedPath(), "/") + "/"
	children := make([]StatResult, 0, len(results))
	for _, r := range results {
		href := strings.TrimSuffix(r.Href, "/")
		if href+"/" == selfPath || href == strings.TrimSuffix(u.EscapedPath(), "/") {
			continue
		}
		children = append(children, r)
	}
	return children, nil
}

// propfind issues a PROPFIND and normalizes the multistatus: only 200-OK
// properties are read, and non-207 overall statuses become typed errors.
func (c *Client) propfind(ctx context.Context, ref, relPath, depth string) ([]StatResult, error) {
	u, err := c.davURL(ref, relPath)
	if err != nil {
		return nil, err
	}
	return c.propfindURL(ctx, u, depth)
}

func (c *Client) propfindURL(ctx context.Context, u *url.URL, depth string) ([]StatResult, error) {
	// PROPFIND is a WebDAV method without a net/http constant.
	resp, err := c.do(ctx, "PROPFIND", u, []byte(propfindBody), "application/xml",
		map[string]string{"Depth": depth})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMultiStatus {
		return nil, httpStatusError(resp)
	}

	var ms multistatus
	dec := xml.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	if err := dec.Decode(&ms); err != nil {
		return nil, fmt.Errorf("%w: malformed multistatus response", ErrUnavailable)
	}

	out := make([]StatResult, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		var stat *StatResult
		for _, ps := range r.Propstat {
			if !statusOK(ps.Status) {
				continue
			}
			stat = mergeProps(stat, ps.Prop)
		}
		if stat == nil {
			continue
		}
		stat.Href = r.Href
		if stat.Name == "" {
			stat.Name = path.Base(strings.TrimSuffix(r.Href, "/"))
		}
		out = append(out, *stat)
	}
	return out, nil
}

// Get downloads a resource into w. The resource is addressed either by
// space id and path, or by a full resource id with an empty path. The
// writer receives at most the configured byte limit; exceeding it aborts
// with ErrTooLarge.
func (c *Client) Get(ctx context.Context, ref, relPath string, w io.Writer) error {
	u, err := c.davURL(ref, relPath)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodGet, u, nil, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return httpStatusError(resp)
	}

	var src io.Reader = resp.Body
	if c.maxBytes > 0 {
		src = io.LimitReader(resp.Body, c.maxBytes+1)
	}
	n, err := io.Copy(w, src)
	if err != nil {
		return err
	}
	if c.maxBytes > 0 && n > c.maxBytes {
		return ErrTooLarge
	}
	return nil
}

// Put uploads bytes to a space-relative path, overwriting any previous
// content there. Only staging locations (whose names are
// operation-determined) may be PUT to; final publication goes through Move.
func (c *Client) Put(ctx context.Context, spaceID, remotePath string, size int64, r io.Reader) error {
	u, err := c.davURL(spaceID, remotePath)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/pdf")

	switch c.auth.Type {
	case AuthAppToken:
		req.SetBasicAuth(c.auth.Username, c.auth.Token)
	case AuthClientCredentials:
		token, err := c.accessToken(ctx)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return sanitizeURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return httpStatusError(resp)
	}
	return nil
}

// Mkcol creates a directory. Existing directories are success (idempotent).
func (c *Client) Mkcol(ctx context.Context, spaceID, remotePath string) error {
	u, err := c.davURL(spaceID, remotePath)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, "MKCOL", u, nil, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent, http.StatusMethodNotAllowed:
		// 405 is MKCOL on an existing collection: success.
		return nil
	default:
		return httpStatusError(resp)
	}
}

// Move moves a resource (by path or by resource id) to a destination within
// the same space. With overwrite=false an existing destination is a
// ErrPreconditionFailed (412), never an overwrite. Cross-space moves are
// rejected by the server (502); Doko never attempts them.
func (c *Client) Move(ctx context.Context, srcRef, destSpaceID, destPath string, overwrite bool) error {
	srcURL, err := c.davURL(srcRef, "")
	if err != nil {
		return err
	}
	destURL, err := c.davURL(destSpaceID, destPath)
	if err != nil {
		return err
	}

	oh := "T"
	if !overwrite {
		oh = "F"
	}
	resp, err := c.do(ctx, "MOVE", srcURL, nil, "", map[string]string{
		"Destination": destURL.String(),
		"Overwrite":   oh,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return httpStatusError(resp)
	}
}

// Delete removes a resource by path or id. Used only by explicitly
// configured delete-completion sources.
func (c *Client) Delete(ctx context.Context, ref, relPath string) error {
	u, err := c.davURL(ref, relPath)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodDelete, u, nil, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return fmt.Errorf("%w", ErrNotFound)
	default:
		return httpStatusError(resp)
	}
}

// statusOK reports whether a propstat status line is 200.
func statusOK(status string) bool {
	return strings.Contains(status, " 200 ")
}

// mergeProps folds one 200-OK property group into a stat. oc:id and
// oc:fileid carry the same composite value; either is accepted.
func mergeProps(stat *StatResult, p davProps) *StatResult {
	if stat == nil {
		stat = &StatResult{}
	}
	if len(p.Resourcetype.Collection) > 0 {
		stat.IsDir = true
	}
	if p.ETag != "" && stat.ETag == "" {
		stat.ETag = p.ETag
	}
	if p.FileID != "" {
		stat.FileID = p.FileID
	}
	if p.ID != "" && stat.FileID == "" {
		stat.FileID = p.ID
	}
	if p.ContentLen != "" {
		var size int64
		if _, err := fmt.Sscanf(p.ContentLen, "%d", &size); err == nil {
			stat.Size = size
		}
	}
	if p.LastMod != "" {
		if t, err := http.ParseTime(p.LastMod); err == nil {
			stat.ModTime = t
		}
	}
	if p.Name != "" {
		stat.Name = p.Name
	} else if p.DisplayName != "" && stat.Name == "" {
		stat.Name = p.DisplayName
	}
	return stat
}
