package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// uploadTimeout bounds sending the largest file to the CDN.
const uploadTimeout = 15 * time.Minute

// CDN stores files under public links.
type CDN struct {
	hub            *Client
	upload, public string
	http           *http.Client
}

// NewCDN returns nil unless the hub, the upload address and the public address
// of the links are all configured.
func NewCDN(hub *Client, upload, public string) *CDN {
	if hub == nil || upload == "" || public == "" {
		return nil
	}
	return &CDN{hub: hub, upload: strings.TrimRight(upload, "/"), public: strings.TrimRight(public, "/"),
		http: &http.Client{Timeout: uploadTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Upload streams a file to the CDN and returns its id and public link.
func (c *CDN) Upload(ctx context.Context, name string, content io.Reader) (id, link string, err error) {
	pr, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	go func() {
		part, err := form.CreateFormFile("file", name)
		if err == nil {
			_, err = io.Copy(part, content)
		}
		if err == nil {
			err = form.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	defer func() { _ = pr.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.upload+"/upload", pr)
	if err != nil {
		return "", "", ErrDown
	}
	req.Header.Set("X-API-Key", c.hub.key)
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", ErrDown
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body) != nil || body.ID == "" {
		return "", "", ErrDown
	}
	return body.ID, c.public + "/f/" + url.PathEscape(body.ID) + "/" + url.PathEscape(body.Filename), nil
}

// Delete removes a file; one that is gone already is not an error.
func (c *CDN) Delete(ctx context.Context, id string) error {
	var out map[string]any
	err := c.hub.get(ctx, "/v1/cdn/delete", url.Values{"id": {id}}, &out)
	if errors.Is(err, ErrMissing) {
		return nil
	}
	return err
}
