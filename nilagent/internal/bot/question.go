package bot

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// maxFile is the largest file read, maxMessage the longest message.
const (
	maxFile    = 1 << 20
	maxMessage = 4000
)

// What the model is asked when the person sent no words of their own.
const (
	forwardTask = "The user forwarded the quoted message without a question. Say briefly what it is and, if it makes a claim, what to watch out for."
	replyTask   = "The user called you on the quoted message without a question. Do the obvious thing: check a claim, summarise a link or a long text, answer a question."
)

var errNotText = errors.New("bot: not a text file")

// request is one thing to answer.
type request struct {
	// text is what the person themself wrote.
	text string
	// document is the file sent with it, fetched when its turn comes.
	document *tg.FileRef
	// quoted is text of others that came with it: a forwarded or replied-to
	// message. overheard is what was said in the group before the call.
	quoted    string
	overheard []string
	// own is set when text is the person's own words, which alone may be
	// learned from.
	own bool
	// media is a file sent or replied to, voice the id of one to write down.
	media *media
	voice string
	// replyToMe is a reply to one of the agent's messages. standing are the
	// requests in force, direction what a fired one asks of this answer.
	replyToMe bool
	// replyMsg is the message of the agent's replied to, forwarded a quoted
	// text that came from elsewhere.
	replyMsg  int64
	forwarded bool
	// fresh skips memory and bank, edit is the message the answer goes into.
	fresh bool
	edit  int64
	// shared is set for a question whose answer may be everybody's.
	shared *sharedAsk
	// about is whose message of another this one replies to.
	about     int64
	standing  requests.Set
	direction string
	// known is set when the memory already knows what kind of message this is,
	// tool and args are how a remembered live question is answered.
	known bool
	// fires is a message a standing request answers by itself.
	fires      bool
	tool, args string
}

// replied notes whose message r answers.
func (b *Bot) replied(r request, m *tg.Message) request {
	to := m.ReplyToMessage
	switch {
	case to == nil || to.From == nil:
	case to.From.ID == b.identity().ID:
		r.replyToMe, r.replyMsg = true, to.MessageID
	default:
		r.about = to.From.ID
	}
	return r
}

// question takes a message that is not a command.
func (b *Bot) question(base, ctx context.Context, v visit, m *tg.Message, text string) error {
	// The answer is a reply to the question, in a private chat too.
	v.reply = m.MessageID
	if tooLong(text) {
		return b.line(ctx, v, v.words.T("message.long"))
	}
	r := b.replied(b.compose(v, m, text), m)
	// A service's words that the bot passed on never enter a run, so that they
	// are not read, shared or learned.
	if r.replyToMe && b.managed.wasSaid(v.chat, r.replyMsg) {
		r.quoted = ""
	}
	if done, err := b.byCode(base, ctx, v, r); done || err != nil {
		return err
	}
	if done, err := b.sticker(base, ctx, v, m, r); done || err != nil {
		return err
	}
	if done, err := b.attached(base, ctx, v, m, &r); done || err != nil {
		return err
	}
	if r.own && r.document == nil && profile.AsksWhatIsKnown(r.text) {
		return b.whatIsKnown(ctx, v)
	}
	return b.dispatch(base, ctx, v, m, r)
}

// byCode is what a message asks that code does by itself: stop, where an answer
// is from or that it is wrong, and a wish for later.
func (b *Bot) byCode(base, ctx context.Context, v visit, r request) (bool, error) {
	if !r.own {
		return false, nil
	}
	words := calls.Without(r.text, namesIn(v))
	if stopAsked(words) && b.lanes.running(v.talk()) {
		b.lanes.stop(v.talk())
		return true, b.line(ctx, v, v.words.T("run.halted"))
	}
	if done, err := b.aboutAnswer(base, ctx, v, r, words); done || err != nil {
		return done, err
	}
	return b.wished(ctx, v, r)
}

// dispatch answers what has words or a readable file, and says why not otherwise.
func (b *Bot) dispatch(base, ctx context.Context, v visit, m *tg.Message, r request) error {
	switch {
	case r.document != nil:
		if refusal := refuseFile(v, r.document); refusal != "" {
			return b.line(ctx, v, v.words.T(refusal))
		}
		if r.text == "" {
			r.text = v.words.T("files.question")
		}
		return b.submit(base, ctx, v, r)
	case otherMedia(m) && r.quoted == "" || r.text == "" && v.private:
		return b.line(ctx, v, v.words.T("media.unsupported"))
	case r.text == "":
		if done, err := b.calledOnly(base, ctx, v, m); done || err != nil {
			return err
		}
		return b.line(ctx, v, v.words.T("group.called"))
	}
	return b.submit(base, ctx, v, r)
}

func (b *Bot) canHear(ctx context.Context, v visit) bool {
	return v.set.Features.Transcribe && b.c.Providers != nil && b.c.Providers.Has(ctx, providers.Transcribe)
}

// linkable takes a message with a file that is not text to read: with words the
// model is asked, without them a button offers its link.
func (b *Bot) linkable(base, ctx context.Context, v visit, m *tg.Message, r *request) (bool, error) {
	if !b.rights(v).link {
		return false, nil
	}
	if r.media = mediaOf(m); r.media == nil {
		r.media = mediaOf(m.ReplyToMessage)
	}
	if r.media == nil || r.document != nil && refuseFile(v, r.document) == "" {
		return false, nil
	}
	r.document = nil
	if r.text == "" {
		b.ask(ctx, v, []tools.Action{{Kind: "upload", Text: r.media.name}}, r.media)
		return true, nil
	}
	return true, b.submit(base, ctx, v, *r)
}

// attached takes a voice message, and a file that a link can be made of.
func (b *Bot) attached(base, ctx context.Context, v visit, m *tg.Message, r *request) (bool, error) {
	if m.Voice != nil && v.private && m.ForwardOrigin == nil && b.canHear(ctx, v) && m.Voice.FileSize <= maxVoice {
		r.voice = m.Voice.FileID
		return true, b.submit(base, ctx, v, *r)
	}
	return b.linkable(base, ctx, v, m, r)
}

// compose separates the person's own words from what others wrote.
func (b *Bot) compose(v visit, m *tg.Message, text string) request {
	r := request{text: text, document: m.Document, forwarded: m.ForwardOrigin != nil}
	task := replyTask
	if m.ForwardOrigin != nil {
		r.quoted, r.text, task = text, "", forwardTask
	}
	bare := r.text == "" || v.group != nil && calls.Only(r.text, names(v.set, v.group.Settings))
	if reply := m.ReplyToMessage; reply != nil {
		if words := messageText(reply); words != "" {
			r.quoted = strings.TrimSpace(r.quoted + "\n" + clipRunes(words, maxMessage))
		}
	}
	r.own = !bare && r.text != "" && m.ForwardOrigin == nil
	if bare && r.document == nil {
		r.text = ""
		if r.quoted != "" {
			r.text = task
		}
	}
	if v.group != nil && v.group.Settings.Context {
		r.overheard = b.overheard.recent(v.chat, b.c.Now())
	}
	return r
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func otherMedia(m *tg.Message) bool {
	return len(m.Photo) > 0 || m.Video != nil || m.Voice != nil || m.Audio != nil || m.VideoNote != nil || m.Sticker != nil
}

// refuseFile is the message key of why a file is not read, "" when it is.
func refuseFile(v visit, f *tg.FileRef) string {
	switch ext := strings.ToLower(path.Ext(f.FileName)); {
	case !v.set.Features.Files:
		return "files.off"
	case !slices.Contains([]string{".txt", ".csv", ".tsv", ".md", ".markdown", ".json", ".log"}, ext):
		return "files.type"
	case f.FileSize > maxFile:
		return "files.big"
	}
	return ""
}

// file is the run's file: the one sent with it, or the talk's last.
func (b *Bot) file(ctx context.Context, talk store.Talk, r request) (*tools.File, error) {
	if r.document == nil {
		return b.memo.get(talk, b.c.Now()).file, nil
	}
	raw, err := b.c.TG.DownloadFile(ctx, r.document.FileID, maxFile)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return nil, errNotText
	}
	f := &tools.File{Name: r.document.FileName, Text: strings.TrimPrefix(string(raw), "\ufeff")}
	b.memo.change(talk, b.c.Now(), func(k *kept) { k.file = f })
	return f, nil
}

func fileError(err error) string {
	switch {
	case errors.Is(err, tg.ErrFileTooLarge):
		return "files.big"
	case errors.Is(err, errNotText):
		return "files.type"
	}
	return "files.failed"
}
