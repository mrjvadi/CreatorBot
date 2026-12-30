// Package browser drives the headless Chromium that reads pages needing
// JavaScript and takes screenshots. The browser's container has no route out:
// it is started with the agent's forward proxy, so the guard holds there too.
package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/mrjvadi/nilagent/internal/webpage"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

const (
	// Timeout is the longest one task may hold the browser.
	Timeout = 30 * time.Second
	width   = 1280
	height  = 900
	settle  = 800 * time.Millisecond
	maxText = 60_000
)

var (
	// ErrDisabled is no browser configured.
	ErrDisabled = errors.New("browser: not configured")
	// ErrFailed is a task the browser could not do. It carries no page text.
	ErrFailed = errors.New("browser: the page could not be opened")
)

// Browser runs one task at a time, each in a fresh browser context.
type Browser struct {
	url  string
	slot chan struct{}
}

// New uses the DevTools endpoint at url; "" leaves the browser off.
func New(url string) *Browser {
	return &Browser{url: url, slot: make(chan struct{}, 1)}
}

// Render runs url's page and returns its visible words.
func (b *Browser) Render(ctx context.Context, url string) (webpage.Page, error) {
	var p webpage.Page
	err := b.visit(ctx, url,
		chromedp.Location(&p.URL), chromedp.Title(&p.Title),
		chromedp.Evaluate(fmt.Sprintf("document.body ? document.body.innerText.slice(0, %d) : ''", maxText), &p.Text))
	p.Text = strings.TrimSpace(p.Text)
	return p, err
}

// Screenshot renders url and returns a JPEG of what fits the window.
func (b *Browser) Screenshot(ctx context.Context, url string) ([]byte, error) {
	var shot []byte
	err := b.visit(ctx, url, chromedp.ActionFunc(func(ctx context.Context) error {
		var err error
		shot, err = page.CaptureScreenshot().WithFormat(page.CaptureScreenshotFormatJpeg).WithQuality(80).Do(ctx)
		return err
	}))
	return shot, err
}

// Ping opens a blank page.
func (b *Browser) Ping(ctx context.Context) error { return b.run(ctx) }

func (b *Browser) visit(ctx context.Context, raw string, then ...chromedp.Action) error {
	u, err := url.Parse(raw)
	if err != nil || netguard.CheckURL(u) != nil {
		return netguard.ErrForbidden
	}
	actions := append([]chromedp.Action{chromedp.EmulateViewport(width, height), chromedp.Navigate(u.String()), chromedp.Sleep(settle)}, then...)
	return b.run(ctx, actions...)
}

// run does the actions in a new browser context with downloads denied, and
// throws the context away.
func (b *Browser) run(ctx context.Context, actions ...chromedp.Action) error {
	if b.url == "" {
		return ErrDisabled
	}
	select {
	case b.slot <- struct{}{}:
		defer func() { <-b.slot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	alloc, cancelAlloc := chromedp.NewRemoteAllocator(ctx, b.url)
	defer cancelAlloc()
	root, cancelRoot := chromedp.NewContext(alloc)
	defer cancelRoot()
	if err := chromedp.Run(root); err != nil {
		return fail(ctx, err)
	}
	tabID, err := openTab(root)
	if err != nil {
		return fail(ctx, err)
	}
	tab, cancelTab := chromedp.NewContext(root, chromedp.WithTargetID(tabID))
	defer cancelTab()
	if err := chromedp.Run(tab, actions...); err != nil {
		return fail(ctx, err)
	}
	return nil
}

// openTab makes a browser context of its own for one task, with downloads
// denied, and a tab in it. The context dies when the connection closes. The tab
// gets a new window because full Chromium refuses it otherwise.
func openTab(root context.Context) (target.ID, error) {
	on := cdp.WithExecutor(root, chromedp.FromContext(root).Browser)
	own, err := target.CreateBrowserContext().WithDisposeOnDetach(true).Do(on)
	if err != nil {
		return "", err
	}
	err = cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorDeny).WithBrowserContextID(own).Do(on)
	if err != nil {
		return "", err
	}
	return target.CreateTarget("about:blank").WithBrowserContextID(own).WithNewWindow(true).Do(on)
}

// fail keeps the reason's class and drops the address in it.
func fail(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, code, found := strings.Cut(err.Error(), "net::"); found {
		return fmt.Errorf("%w (net::%s)", ErrFailed, code)
	}
	return ErrFailed
}
