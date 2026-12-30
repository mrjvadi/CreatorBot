package paymsg

import (
	"strconv"
	"sync"
	"time"
)

// Proof sent outside the payment step. The step is forgotten after some
// minutes, but money already sent must reach the admins, so the product asks
// «is this the receipt of payment #… ?» and passes nothing on without a yes.
const (
	// ProofWindow is how old a payment may be and still be asked about.
	ProofWindow = 30 * 24 * time.Hour
	// ProofTTL is how long a question waits for its answer.
	ProofTTL = 10 * time.Minute
)

// Proof is what was sent and the payment it is asked about, held until the
// payer answers. A newer question replaces it.
type Proof struct {
	PaymentID, MessageID         int64
	FileID, UniqueID, Kind, Hash string
	Album                        string // media group id, if any
}

// Arg names the question in a button's callback data: "<payment>:<message>".
func (p Proof) Arg() string {
	return strconv.FormatInt(p.PaymentID, 10) + ":" + strconv.FormatInt(p.MessageID, 10)
}

// Answers reports whether a press carrying arg answers this question, not an
// older one.
func (p Proof) Answers(arg string) bool { return p.PaymentID != 0 && arg == p.Arg() }

// Map is the proof as strings, for a product's pending state.
func (p Proof) Map() map[string]string {
	return map[string]string{"pay": strconv.FormatInt(p.PaymentID, 10), "msg": strconv.FormatInt(p.MessageID, 10),
		"file": p.FileID, "unique": p.UniqueID, "kind": p.Kind, "hash": p.Hash, "group": p.Album}
}

// ProofFrom reads Map back.
func ProofFrom(m map[string]string) Proof {
	pay, _ := strconv.ParseInt(m["pay"], 10, 64)
	msg, _ := strconv.ParseInt(m["msg"], 10, 64)
	return Proof{PaymentID: pay, MessageID: msg, FileID: m["file"], UniqueID: m["unique"], Kind: m["kind"],
		Hash: m["hash"], Album: m["group"]}
}

// Albums remembers which albums already had their one question or their one
// receipt: Telegram delivers an album as separate messages. The zero value is
// ready; it is kept in memory, the messages of an album arrive together.
type Albums struct {
	mu   sync.Mutex
	seen map[albumKey]time.Time
}

type albumKey struct {
	user  int64
	album string
}

const maxAlbums = 10_000

// Taken reports whether this album of user was already handled. A message that
// is not part of an album never was.
func (a *Albums) Taken(user int64, album string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	at, ok := a.seen[albumKey{user, album}]
	return ok && album != "" && time.Since(at) < ProofTTL
}

// Take marks the album as handled.
func (a *Albums) Take(user int64, album string) {
	if album == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen == nil || len(a.seen) >= maxAlbums {
		a.seen = map[albumKey]time.Time{}
	}
	a.seen[albumKey{user, album}] = time.Now()
}
