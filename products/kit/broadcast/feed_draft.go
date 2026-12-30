package broadcast

import (
	"context"
	"strings"
	"time"
)

// DraftOptions is what an admin changes on a draft from the preview. A nil
// field is left as it is; an empty title and link remove the button.
type DraftOptions struct {
	Pin                    *bool
	AutoDeleteAfter        *time.Duration
	ButtonTitle, ButtonURL *string
	// Kind switches a draft between KindCopy and KindForward.
	Kind *string
}

func (o DraftOptions) apply(p *Post) {
	if o.Pin != nil {
		p.Pin = *o.Pin
	}
	if o.AutoDeleteAfter != nil {
		p.AutoDeleteAfter = *o.AutoDeleteAfter
	}
	if o.ButtonTitle != nil {
		p.ButtonTitle = strings.TrimSpace(*o.ButtonTitle)
	}
	if o.ButtonURL != nil {
		p.ButtonURL = strings.TrimSpace(*o.ButtonURL)
	}
}

// UpdateBroadcastDraft changes a draft that has not been confirmed. NotFound
// when it is not one any more; the rules of a new post apply.
func (f *Feed) UpdateBroadcastDraft(ctx context.Context, id int64, o DraftOptions) (Post, error) {
	cur, err := f.Broadcast(ctx, id)
	if err != nil {
		return Post{}, err
	}
	if !cur.Draft() {
		return Post{}, f.fail("update broadcast draft", f.c.NotFound)
	}
	if o.Kind != nil {
		if (*o.Kind != KindCopy && *o.Kind != KindForward) || !cur.copied() {
			return Post{}, f.invalid("only a copy and a forward can switch")
		}
		cur.Kind = *o.Kind
	}
	o.apply(&cur)
	if why := cur.optionRefusal(); why != "" {
		return Post{}, f.invalid(why)
	}
	out, err := scanPost(f.c.DB.QueryRow(ctx, `
		update `+f.t+` set kind = $2, pin = $3, auto_delete_after_s = $4, button_title = $5, button_url = $6
		 where id = $1 and status in ('awaiting', 'ready') and paused_at is null
		returning `+f.columns,
		id, cur.Kind, cur.Pin, int(cur.AutoDeleteAfter/time.Second), cur.ButtonTitle, cur.ButtonURL))
	if err != nil {
		return Post{}, f.fail("update broadcast draft", err)
	}
	return out, nil
}

// AttachBroadcastSource gives the admin's newest waiting draft the message
// they just sent and makes it ready. preview is a short text for lists.
// NotFound means no draft is waiting (or it timed out): the caller then treats
// the message as an ordinary one.
func (f *Feed) AttachBroadcastSource(ctx context.Context, admin, chatID, messageID int64, preview string) (Post, error) {
	// a long preview keeps its first 100 characters: the limit is in bytes,
	// the cut is in runes, and a few emoji are long but not many
	if r := []rune(preview); len(preview) > 200 && len(r) > 100 {
		preview = string(r[:100])
	}
	p, err := scanPost(f.c.DB.QueryRow(ctx, `
		update `+f.t+` set src_chat_id = $2, src_message_id = $3, text = $4, status = 'ready'
		 where id = (select id from `+f.t+`
		              where created_by = $1 and status = 'awaiting' and kind in ('copy', 'forward')
		                and created_at > now() - $5 * interval '1 second'
		              order by id desc limit 1)
		returning `+f.columns, admin, chatID, messageID, preview, int(DraftTTL/time.Second)))
	if err != nil {
		return Post{}, f.fail("attach broadcast source", err)
	}
	return p, nil
}

// ConfirmBroadcast moves a ready draft to the queue. NotFound when it is not
// ready: already sent, cancelled, or never got its message.
func (f *Feed) ConfirmBroadcast(ctx context.Context, id int64) (Post, error) {
	p, err := scanPost(f.c.DB.QueryRow(ctx, `update `+f.t+` set status = 'queued'
		where id = $1 and status = 'ready' and paused_at is null returning `+f.columns, id))
	if err != nil {
		return Post{}, f.fail("confirm broadcast", err)
	}
	f.c.Audit(ctx, "broadcast.confirm", id, "")
	return p, nil
}

// CancelDrafts cancels the admin's drafts and returns how many there were.
func (f *Feed) CancelDrafts(ctx context.Context, admin int64) (int, error) {
	tag, err := f.c.DB.Exec(ctx, `update `+f.t+` set status = 'cancelled', finished_at = now()
		where created_by = $1 and status in ('awaiting', 'ready') and paused_at is null`, admin)
	if err != nil {
		return 0, f.fail("cancel drafts", err)
	}
	return int(tag.RowsAffected()), nil
}

// SetBroadcastNotify remembers the Telegram message that shows live progress.
func (f *Feed) SetBroadcastNotify(ctx context.Context, id, chatID, messageID int64) error {
	_, err := f.c.DB.Exec(ctx, `update `+f.t+` set notify_chat = $2, notify_message = $3 where id = $1`, id, chatID, messageID)
	return f.c.Wrap("set broadcast notify", err)
}
