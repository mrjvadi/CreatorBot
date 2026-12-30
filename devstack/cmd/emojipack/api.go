package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// api is the few Bot API methods the upload needs (multipart, which tg.Client
// does not do). No error of it carries the URL, which holds the token.
type api struct {
	base, token string
	http        *http.Client
}

func newAPI(base, token string) *api {
	if base == "" {
		base = tg.DefaultBase
	}
	return &api{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: 2 * time.Minute}}
}

// call posts fields and attached files (attach name to path).
func (a *api) call(ctx context.Context, method string, fields, files map[string]string, out any) error {
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return err
		}
	}
	for name, path := range files {
		if err := attach(w, name, path); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/bot"+a.token+"/"+method, body)
	if err != nil {
		return fmt.Errorf("%s: cannot build the request", method)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: network error", method) // err holds the URL
	}
	defer func() { _ = resp.Body.Close() }()
	var r struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return fmt.Errorf("%s: unreadable answer (HTTP %d)", method, resp.StatusCode)
	}
	if !r.OK {
		return &tg.APIError{Method: method, Code: r.Code, Description: strings.ReplaceAll(r.Description, a.token, "<token>")}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

func attach(w *multipart.Writer, name, path string) error {
	f, err := os.Open(path) // #nosec G304 -- a file found in --dir
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	part, err := w.CreateFormFile(name, filepath.Base(path))
	if err != nil {
		return err
	}
	_, err = io.Copy(part, f)
	return err
}

// noSet is Telegram's answer for a set that does not exist.
func noSet(err error) bool {
	var e *tg.APIError
	return errors.As(err, &e) && e.Code == http.StatusBadRequest && strings.Contains(e.Description, "STICKERSET_INVALID")
}
