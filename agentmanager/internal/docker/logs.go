package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// maxLogLine bounds one log line; the rest of a longer one is discarded.
const maxLogLine = 32 << 10

// Logs gives fn each line a container wrote after since, oldest first, until
// fn returns false or the log ends. Containers made without a TTY are
// assumed, which every container of the platform is: the stream then carries
// stdout and stderr in frames of an 8-byte header and one line.
func (c *Client) Logs(ctx context.Context, id string, since time.Time, fn func(at time.Time, line []byte) bool) error {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}}
	if !since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()))
	}
	resp, err := c.do(ctx, c.timeout, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("docker: logs %s: %w", id, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return fmt.Errorf("docker: logs %s: %w", id, runtime.ErrNotFound)
	default:
		return statusError("logs "+strconv.Quote(id), resp)
	}
	return readFrames(resp.Body, fn)
}

func readFrames(r io.Reader, fn func(time.Time, []byte) bool) error {
	var header [8]byte
	buf := make([]byte, maxLogLine)
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("docker: logs: %w", err)
		}
		size := int64(binary.BigEndian.Uint32(header[4:]))
		n := min(size, maxLogLine)
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			return fmt.Errorf("docker: logs: %w", err)
		}
		if _, err := io.CopyN(io.Discard, r, size-n); err != nil {
			return fmt.Errorf("docker: logs: %w", err)
		}
		stamp, text, ok := strings.Cut(strings.TrimRight(string(buf[:n]), "\r\n"), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || !ok {
			continue // a partial frame without its stamp
		}
		if !fn(at, []byte(text)) {
			return nil
		}
	}
}
