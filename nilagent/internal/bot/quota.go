package bot

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/prices"
)

// quietFor is how long a chat that was told there is no capacity is not told
// again.
const quietFor = 10 * time.Minute

type quiet struct {
	mu   sync.Mutex
	told map[int64]time.Time
}

// tell reports whether the chat is to be told now.
func (q *quiet) tell(chat int64, now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if at, ok := q.told[chat]; ok && now.Sub(at) < quietFor {
		return false
	}
	if q.told == nil || len(q.told) >= 5000 {
		q.told = map[int64]time.Time{}
	}
	q.told[chat] = now
	return true
}

func (q *quiet) forget(chat int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.told, chat)
}

func (q *quiet) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.told = nil
}

// spent reports a failure that is a reached limit.
func spent(err error) bool {
	var model *llm.Error
	return errors.As(err, &model) && model.Class == "busy"
}

func (b *Bot) down() bool { return b.c.Quota != nil && b.c.Quota.Down() }

// outOfCapacity answers without the model what can be, and otherwise says once
// that there is no capacity, with the button to ask again. msg is the message
// of the answer that was being made, 0 when there is none.
func (b *Bot) outOfCapacity(ctx context.Context, v visit, r request, msg int64) {
	if res, ok := b.withoutModel(ctx, v, r); ok {
		b.deliver(ctx, v, msg, res)
		if err := b.record(ctx, v, r, res.Text, "offline"); err != nil {
			b.c.Log.Warn("run not recorded", "err", err)
		}
		return
	}
	if b.quiet.tell(v.chat, b.c.Now()) {
		b.offerRetry(ctx, v, r, msg, "run.quota")
		return
	}
	b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.failed = &r })
	if msg != 0 {
		b.remove(ctx, v.chat, msg)
	}
}

// withoutModel is what code can answer alone: a sum, a price. What the bank
// holds was looked up before.
func (b *Bot) withoutModel(ctx context.Context, v visit, r request) (agent.Result, bool) {
	if res, ok := b.sum(v, r); ok {
		return res, true
	}
	if name, _ := priceAsk(v, r); name == "" {
		return agent.Result{}, false
	}
	code := askedLang(v, r.text)
	return b.priceAnswer(ctx, b.c.Words.Printer(code), code, prices.Asked(r.text))
}

// QuotaOpened tells the owner, once an outage, that the limit is reached.
func (b *Bot) QuotaOpened(since time.Time) {
	words := b.c.Words.Printer("fa")
	text := words.T("quota.owner", lang.V{"time": since.In(b.c.Zone).Format("15:04")})
	b.side.wg.Add(1)
	go func() {
		defer b.side.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), quickTimeout)
		defer cancel()
		for _, id := range b.c.Admins {
			b.tell(ctx, id, text)
		}
	}()
}
