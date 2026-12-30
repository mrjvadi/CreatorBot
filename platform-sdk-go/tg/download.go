package tg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrFileTooLarge reports a file past the caller's limit.
var ErrFileTooLarge = errors.New("tg: file is larger than the limit")

// DownloadFile fetches a file Telegram holds for this bot (getFile, then the
// file endpoint) and returns at most max bytes; a longer file is
// ErrFileTooLarge, never a silent truncation. Errors never contain the URL,
// which holds the token.
func (c *Client) DownloadFile(ctx context.Context, fileID string, max int64) ([]byte, error) {
	var f struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, err
	}
	if f.FilePath == "" {
		return nil, fmt.Errorf("tg: getFile: no file path")
	}
	if f.FileSize > max {
		return nil, ErrFileTooLarge
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/file/bot"+c.secret()+"/"+f.FilePath, nil)
	if err != nil {
		return nil, fmt.Errorf("tg: download: build request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tg: download: %w", classify(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tg: download: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("tg: download: %w", classify(err))
	}
	if int64(len(b)) > max {
		return nil, ErrFileTooLarge
	}
	return b, nil
}
