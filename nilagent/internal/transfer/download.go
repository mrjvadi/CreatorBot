// Package transfer moves files: it downloads an address through the web guard
// into a bounded temporary folder, and keeps the public links of the CDN.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// Timeout is the longest a download takes.
const Timeout = 30 * time.Minute

var (
	// ErrTooLarge is a file over the caller's limit.
	ErrTooLarge = errors.New("transfer: file is too large")
	// ErrLogin is an address that needs an account or a payment.
	ErrLogin = errors.New("transfer: the address needs a login")
	// ErrPage is a web page where a file was expected.
	ErrPage = errors.New("transfer: that is a web page, not a file")
	// ErrSpace is too little room on the server.
	ErrSpace = errors.New("transfer: not enough free space")
	// ErrFailed is any other failure. It carries no address.
	ErrFailed = errors.New("transfer: the download did not work")
)

// Downloader reads files through the web guard. It sends no cookie and no
// credential.
type Downloader struct {
	client *http.Client
	dir    string
	// MinFree is the free space the disk keeps, MaxTemp what the folder holds.
	MinFree, MaxTemp int64
	// free asks the disk; tests replace it.
	free func(dir string) (int64, error)
}

// NewDownloader empties dir and downloads into it.
func NewDownloader(g *netguard.Guard, dir string) (*Downloader, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("transfer: temporary folder: %w", err)
	}
	old, _ := filepath.Glob(filepath.Join(dir, "nil-*"))
	for _, f := range old {
		_ = os.Remove(f)
	}
	return &Downloader{client: g.Client(Timeout), dir: dir, MinFree: 5 << 30, MaxTemp: 2 << 30, free: freeBytes}, nil
}

func freeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * st.Bsize, nil //nolint:gosec // a disk's block count fits
}

// File is a downloaded or received file in the temporary folder.
type File struct {
	Path string
	Name string
	Size int64
	// Type is judged from the content.
	Type string
	Host string
}

// Remove deletes it.
func (f File) Remove() {
	if f.Path != "" {
		_ = os.Remove(f.Path)
	}
}

// room refuses when the disk or the folder cannot take size more bytes.
func (d *Downloader) room(size int64) error {
	var held int64
	list, _ := filepath.Glob(filepath.Join(d.dir, "nil-*"))
	for _, f := range list {
		if st, err := os.Stat(f); err == nil {
			held += st.Size()
		}
	}
	free, err := d.free(d.dir)
	if err != nil || free-size < d.MinFree || held+size > d.MaxTemp {
		return ErrSpace
	}
	return nil
}

func (d *Downloader) request(ctx context.Context, method string, u *url.URL, from int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, ErrFailed
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; NilAgent/1.0)")
	if from > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
	}
	res, err := d.client.Do(req)
	if err != nil {
		if errors.Is(err, netguard.ErrForbidden) {
			return nil, netguard.ErrForbidden
		}
		return nil, ErrFailed
	}
	return res, nil
}

func refusal(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusProxyAuthRequired:
		return ErrLogin
	}
	return ErrFailed
}

// Fetch downloads raw, at most max bytes. told, when given, hears how much has
// arrived of how much (0 when the size is not known). A broken transfer is
// resumed once.
func (d *Downloader) Fetch(ctx context.Context, raw string, max int64, told func(got, size int64)) (File, error) {
	u, err := url.Parse(raw)
	if err != nil || netguard.CheckURL(u) != nil {
		return File{}, netguard.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	res, err := d.open(ctx, u, max)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = res.Body.Close() }()
	out, err := os.CreateTemp(d.dir, "nil-*")
	if err != nil {
		return File{}, ErrSpace
	}
	f := File{Path: out.Name(), Name: nameOf(res), Host: res.Request.URL.Hostname()}
	w := &meter{w: out, max: max, size: res.ContentLength, told: told}
	err = d.copy(ctx, w, res, res.Request.URL)
	if cerr := out.Close(); err == nil && cerr != nil {
		err = ErrSpace
	}
	if err == nil {
		f.Size = w.got
		f.Type, err = sniff(f.Path)
	}
	if err == nil && f.Type == "text/html; charset=utf-8" {
		err = ErrPage
	}
	if err != nil {
		f.Remove()
		return File{}, err
	}
	return f, nil
}

// open asks for the file and refuses, before reading it, what will not be kept.
func (d *Downloader) open(ctx context.Context, u *url.URL, max int64) (*http.Response, error) {
	// A HEAD says early that it is too large; many servers do not answer it, so
	// its failure says nothing.
	if head, err := d.request(ctx, http.MethodHead, u, 0); err == nil {
		_ = head.Body.Close()
		if head.StatusCode == http.StatusOK && head.ContentLength > max {
			return nil, ErrTooLarge
		}
	}
	res, err := d.request(ctx, http.MethodGet, u, 0)
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode != http.StatusOK:
		err = refusal(res.StatusCode)
	case res.ContentLength > max:
		err = ErrTooLarge
	default:
		err = d.room(res.ContentLength)
	}
	if err != nil {
		_ = res.Body.Close()
		return nil, err
	}
	return res, nil
}

// copy writes the body, and when it breaks asks once for the rest.
func (d *Downloader) copy(ctx context.Context, w *meter, res *http.Response, u *url.URL) error {
	_, err := io.Copy(w, res.Body)
	complete := func() bool { return err == nil && (w.size <= 0 || w.got >= w.size) }
	if complete() || errors.Is(err, ErrTooLarge) || ctx.Err() != nil {
		return w.verdict(ctx, err, complete())
	}
	rest, rerr := d.request(ctx, http.MethodGet, u, w.got)
	if rerr != nil {
		return rerr
	}
	defer func() { _ = rest.Body.Close() }()
	want := "bytes " + strconv.FormatInt(w.got, 10) + "-"
	if rest.StatusCode != http.StatusPartialContent || !strings.HasPrefix(rest.Header.Get("Content-Range"), want) {
		return ErrFailed
	}
	_, err = io.Copy(w, rest.Body)
	return w.verdict(ctx, err, complete())
}

type meter struct {
	w         io.Writer
	got, size int64
	max       int64
	told      func(got, size int64)
}

func (m *meter) Write(p []byte) (int, error) {
	if m.got+int64(len(p)) > m.max {
		return 0, ErrTooLarge
	}
	n, err := m.w.Write(p)
	m.got += int64(n)
	if m.told != nil {
		m.told(m.got, max(m.size, 0))
	}
	return n, err
}

func (m *meter) verdict(ctx context.Context, err error, complete bool) error {
	switch {
	case errors.Is(err, ErrTooLarge):
		return ErrTooLarge
	case ctx.Err() != nil:
		return ctx.Err()
	case !complete:
		return ErrFailed
	}
	return nil
}

// Temp keeps content that did not come from the web, such as a file sent to the
// bot, as a File of the folder.
func (d *Downloader) Temp(name string, write func(io.Writer) error) (File, error) {
	if err := d.room(0); err != nil {
		return File{}, err
	}
	out, err := os.CreateTemp(d.dir, "nil-*")
	if err != nil {
		return File{}, ErrSpace
	}
	f := File{Path: out.Name(), Name: CleanName(name)}
	err = write(out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	var st os.FileInfo
	if err == nil {
		st, err = os.Stat(f.Path)
	}
	if err == nil {
		f.Size = st.Size()
		f.Type, err = sniff(f.Path)
	}
	if err != nil {
		f.Remove()
		return File{}, err
	}
	return f, nil
}
