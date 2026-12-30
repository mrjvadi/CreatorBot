package bot

import (
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
	"github.com/mrjvadi/nilagent/internal/transfer"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// move is one file to bring or to link; media is set for a file that was sent
// to the bot.
type move struct {
	tools.Job
	media *media
}

type sentBefore struct {
	at           time.Time
	kind, fileID string
	size         int64
	link         store.File
}

// reuse remembers what an address gave, for a day.
type reuse struct {
	mu sync.Mutex
	m  map[string]sentBefore
}

func (r *reuse) get(key string, now time.Time) (sentBefore, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.m[key]
	return s, ok && now.Sub(s.at) < reuseFor
}

func (r *reuse) put(key string, s sentBefore) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil || len(r.m) >= 500 {
		r.m = map[string]sentBefore{}
	}
	r.m[key] = s
}

// startJobs queues the files of one message: one job at a time for a person.
func (b *Bot) startJobs(ctx context.Context, v visit, list []move) {
	if len(list) == 0 {
		return
	}
	// The job outlives the answer that asked for it; closing the bot ends it.
	if !b.moving.add(context.WithoutCancel(ctx), store.Talk{User: v.user.ID}, func(ctx context.Context) { b.moveAll(ctx, v, list) }) {
		b.tell(ctx, v.chat, v.words.T("run.busy"))
	}
}

// status is the one progress line of a job.
type status struct {
	b    *Bot
	v    visit
	msg  int64
	last time.Time
	text string
}

func (s *status) show(ctx context.Context, text string) {
	if text == s.text {
		return
	}
	s.text = text
	kb := botkit.NewKb().Row(botkit.Btn(s.v.words.T("button.stop"), "jstop"))
	keys := s.b.keys(ctx, s.v, "stop", kb)
	if s.msg == 0 {
		m, err := s.b.send(ctx, s.v.chat, escape(text), keys)
		if err == nil {
			s.msg = m.MessageID
		}
		return
	}
	if err := s.b.c.TG.EditMessageText(ctx, s.v.chat, s.msg, escape(text), keys); err != nil {
		s.b.c.Log.Debug("job status", "err", err)
	}
}

// told shows how far a download is, at most every few seconds.
func (s *status) told(ctx context.Context, head string) func(got, size int64) {
	return func(got, size int64) {
		if size <= 0 || time.Since(s.last) < 3*time.Second {
			return
		}
		s.last = time.Now()
		s.show(ctx, head+" "+strconv.FormatInt(got*100/size, 10)+"%")
	}
}

func (b *Bot) moveAll(ctx context.Context, v visit, list []move) {
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	s := &status{b: b, v: v}
	for i, m := range list {
		if ctx.Err() != nil {
			break
		}
		head := v.words.T("file.getting")
		if len(list) > 1 {
			head = v.words.T("file.getting_n", lang.V{"n": i + 1, "of": len(list)})
		}
		s.show(ctx, head)
		if err := b.moveOne(ctx, v, m, s.told(ctx, head)); err != nil && ctx.Err() == nil {
			b.c.Log.Info("file job", "kind", m.Kind, "err", err)
			b.tell(after, v.chat, v.words.T(moveError(err), lang.V{"mb": b.rights(v).maxMB}))
		}
	}
	if s.msg != 0 {
		if err := b.c.TG.DeleteMessage(after, v.chat, s.msg); err != nil {
			b.c.Log.Debug("job status", "err", err)
		}
	}
	if errors.Is(context.Cause(ctx), errStopped) {
		b.tell(after, v.chat, v.words.T("run.stopped"))
	}
}

var (
	errNotAllowed = errors.New("bot: not allowed to move files")
	errDayLimit   = errors.New("bot: no more files today")
	errUnsafe     = errors.New("bot: this kind of file gets no public link")
	errIncoming   = errors.New("bot: too large to receive")
)

func moveError(err error) string {
	for _, c := range []struct {
		is  error
		key string
	}{
		{errNotAllowed, "file.not_allowed"}, {errDayLimit, "file.limit"}, {errUnsafe, "file.unsafe"},
		{errIncoming, "file.big_in"}, {tg.ErrFileTooLarge, "file.big_in"}, {transfer.ErrTooLarge, "file.too_big"},
		{transfer.ErrLogin, "file.login"}, {transfer.ErrPage, "file.page"}, {transfer.ErrSpace, "file.space"},
		{netguard.ErrForbidden, "file.forbidden"},
	} {
		if errors.Is(err, c.is) {
			return c.key
		}
	}
	return "file.failed"
}

func (b *Bot) moveOne(ctx context.Context, v visit, m move, told func(got, size int64)) error {
	r := b.rights(v)
	if m.Kind == "fetch" && !r.fetch || m.Kind != "fetch" && !r.link {
		return errNotAllowed
	}
	ok, err := b.c.Store.SpendDownload(ctx, v.user.ID, b.today(), r.daily)
	if err != nil {
		return err
	}
	if !ok {
		return errDayLimit
	}
	switch m.Kind {
	case "upload":
		return b.upload(ctx, v, r, m.media)
	case "link":
		return b.linkAddress(ctx, v, r, m.URL, told)
	}
	return b.fetch(ctx, v, r, m, told)
}

// fetch brings an address into the chat; what Telegram cannot carry becomes a
// link.
func (b *Bot) fetch(ctx context.Context, v visit, r rights, m move, told func(got, size int64)) error {
	key := m.As + " " + m.URL
	if old, ok := b.reused.get(key, b.c.Now()); ok && old.fileID != "" && old.size <= r.largest() {
		_, err := b.c.TG.SendFileOpts(ctx, v.chat, old.kind, old.fileID, "", tg.SendOpts{})
		return err
	}
	f, err := b.c.Files.Fetch(ctx, m.URL, r.largest(), told)
	if err != nil {
		return err
	}
	defer f.Remove()
	if f.Size > telegramMax {
		b.tell(ctx, v.chat, v.words.T("file.as_link"))
		return b.makeLink(ctx, v, r, f)
	}
	kind := kindOf(m.As, f)
	sent, err := b.sendFile(ctx, v.chat, kind, f)
	// Telegram refuses some pictures and videos it would take as files.
	if badRequest(err) && kind != "document" {
		kind = "document"
		sent, err = b.sendFile(ctx, v.chat, kind, f)
	}
	if err != nil {
		return err
	}
	if _, ref, ok := tg.Extract(&sent); ok {
		b.reused.put(key, sentBefore{at: b.c.Now(), kind: kind, fileID: ref.FileID, size: f.Size})
	}
	return nil
}

func (b *Bot) sendFile(ctx context.Context, chat int64, kind string, f transfer.File) (tg.Message, error) {
	in, err := openFile(f.Path)
	if err != nil {
		return tg.Message{}, err
	}
	defer func() { _ = in.Close() }()
	return b.c.TG.SendUpload(ctx, chat, tg.Upload{Kind: kind, Name: f.Name, Content: io.LimitReader(in, telegramMax)})
}

func (b *Bot) linkAddress(ctx context.Context, v visit, r rights, address string, told func(got, size int64)) error {
	key := strconv.FormatInt(v.user.ID, 10) + " link " + address
	if old, ok := b.reused.get(key, b.c.Now()); ok {
		if f, err := b.c.Store.FileOf(ctx, v.user.ID, old.link.ID); err == nil {
			return b.answerLink(ctx, v, f, false)
		}
	}
	f, err := b.c.Files.Fetch(ctx, address, int64(r.maxMB)<<20, told)
	if err != nil {
		return err
	}
	defer f.Remove()
	row, err := b.addLink(ctx, v, r, f)
	if err != nil {
		return err
	}
	b.reused.put(key, sentBefore{at: b.c.Now(), link: row})
	return b.answerLink(ctx, v, row, true)
}

// upload links a file the person sent to the bot.
func (b *Bot) upload(ctx context.Context, v visit, r rights, m *media) error {
	if m == nil {
		return transfer.ErrFailed
	}
	if m.size > min(telegramIn, int64(r.maxMB)<<20) {
		return errIncoming
	}
	raw, err := b.c.TG.DownloadFile(ctx, m.id, min(telegramIn, int64(r.maxMB)<<20))
	if err != nil {
		return err
	}
	f, err := b.c.Files.Temp(m.name, func(w io.Writer) error { _, err := w.Write(raw); return err })
	if err != nil {
		return err
	}
	defer f.Remove()
	return b.makeLink(ctx, v, r, f)
}

// addLink puts a file under a public link; only the owner may publish what
// could run in a browser or on a computer.
func (b *Bot) addLink(ctx context.Context, v visit, r rights, f transfer.File) (store.File, error) {
	if !v.admin && !transfer.Public(f) {
		return store.File{}, errUnsafe
	}
	return b.c.Links.Add(ctx, v.user.ID, f, r.days)
}

func (b *Bot) makeLink(ctx context.Context, v visit, r rights, f transfer.File) error {
	row, err := b.addLink(ctx, v, r, f)
	if err != nil {
		return err
	}
	return b.answerLink(ctx, v, row, true)
}

// answerLink tells the link, and at the first one that anyone holding it can
// open it.
func (b *Bot) answerLink(ctx context.Context, v visit, f store.File, made bool) error {
	text := escape(v.words.T("file.link", lang.V{"name": f.Name})) + "\n" + escape(f.URL)
	if !f.Expires.IsZero() {
		text += "\n" + escape(v.words.T("file.until", lang.V{"date": v.words.Date(f.Expires.In(b.c.Zone))}))
	}
	if made {
		if list, err := b.c.Links.List(ctx, v.user.ID); err == nil && len(list) == 1 {
			text += "\n\n" + escape(v.words.T("file.public"))
		}
	}
	_, err := b.send(ctx, v.chat, text, nil)
	return err
}
