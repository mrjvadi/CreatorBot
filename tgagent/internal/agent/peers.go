package agent

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/gotd/td/tg"

	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// Peer is a resolved conversation partner.
type Peer struct {
	Kind     string `json:"kind"` // user, bot, chat, channel, saved
	ID       int64  `json:"id"`   // Bot-API style: channels -100<id>, chats -<id>
	Username string `json:"username,omitempty"`
	Title    string `json:"title,omitempty"`
	IsSelf   bool   `json:"is_self,omitempty"`

	Input   tg.InputPeerClass `json:"-"`
	Channel *tg.InputChannel  `json:"-"`
	rawID   int64
}

// Target converts to the policy view.
func (p Peer) Target() policy.Target {
	return policy.Target{Kind: p.Kind, ID: p.ID, Username: p.Username}
}

// Label is what the audit log records: ids and usernames only.
func (p Peer) Label() string {
	if p.Username != "" {
		return fmt.Sprintf("%d @%s", p.ID, p.Username)
	}
	return strconv.FormatInt(p.ID, 10)
}

type peerKey struct {
	kind byte // 'u' user, 'c' chat, 'h' channel
	id   int64
}

// Resolver turns user supplied references into Peers and caches access hashes
// learned from every response.
type Resolver struct {
	rpc    RPC
	selfID int64

	mu       sync.Mutex
	users    map[int64]*tg.User
	chats    map[int64]*tg.Chat
	channels map[int64]*tg.Channel
	byName   map[string]Peer
	scanned  bool
}

// NewResolver builds an empty resolver for the account selfID.
func NewResolver(rpc RPC, selfID int64) *Resolver {
	return &Resolver{rpc: rpc, selfID: selfID,
		users: map[int64]*tg.User{}, chats: map[int64]*tg.Chat{},
		channels: map[int64]*tg.Channel{}, byName: map[string]Peer{}}
}

// Observe stores the entities of any response.
func (r *Resolver) Observe(users []tg.UserClass, chats []tg.ChatClass) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, uc := range users {
		if u, ok := uc.(*tg.User); ok {
			if old := r.users[u.ID]; old != nil && u.Min && !old.Min {
				continue
			}
			r.users[u.ID] = u
		}
	}
	for _, cc := range chats {
		switch c := cc.(type) {
		case *tg.Chat:
			r.chats[c.ID] = c
		case *tg.Channel:
			if old := r.channels[c.ID]; old != nil && c.Min && !old.Min {
				continue
			}
			r.channels[c.ID] = c
		}
	}
}

func (r *Resolver) userPeer(u *tg.User) Peer {
	p := Peer{Kind: policy.KindUser, ID: u.ID, rawID: u.ID, Username: u.Username,
		Title: strings.TrimSpace(u.FirstName + " " + u.LastName)}
	if u.Bot {
		p.Kind = policy.KindBot
	}
	if u.ID == r.selfID {
		p.Kind, p.IsSelf = policy.KindSaved, true
		p.Input = &tg.InputPeerSelf{}
		return p
	}
	p.Input = &tg.InputPeerUser{UserID: u.ID, AccessHash: u.AccessHash}
	return p
}

func chatPeer(c *tg.Chat) Peer {
	return Peer{Kind: policy.KindChat, ID: -c.ID, rawID: c.ID, Title: c.Title,
		Input: &tg.InputPeerChat{ChatID: c.ID}}
}

func channelPeer(c *tg.Channel) Peer {
	return Peer{Kind: policy.KindChannel, ID: -1000000000000 - c.ID, rawID: c.ID, Username: c.Username, Title: c.Title,
		Input:   &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash},
		Channel: &tg.InputChannel{ChannelID: c.ID, AccessHash: c.AccessHash}}
}

// FromPeerClass looks a tg.PeerClass up in the cache.
func (r *Resolver) FromPeerClass(pc tg.PeerClass) (Peer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch v := pc.(type) {
	case *tg.PeerUser:
		if u := r.users[v.UserID]; u != nil {
			return r.userPeer(u), true
		}
		if v.UserID == r.selfID {
			return Peer{Kind: policy.KindSaved, ID: r.selfID, rawID: r.selfID, IsSelf: true, Input: &tg.InputPeerSelf{}}, true
		}
	case *tg.PeerChat:
		if c := r.chats[v.ChatID]; c != nil {
			return chatPeer(c), true
		}
	case *tg.PeerChannel:
		if c := r.channels[v.ChannelID]; c != nil {
			return channelPeer(c), true
		}
	}
	return Peer{}, false
}

var usernameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)

// ParsedRef is the syntactic form of a peer reference.
type ParsedRef struct {
	Self     bool
	Username string
	ID       int64 // Bot-API style id, 0 if none
	Invite   string
	MsgID    int // from t.me/user/123 links
}

// ParseRef parses @username, numeric id, t.me links and "me". It never does
// network calls and rejects phone numbers.
func ParseRef(ref string) (ParsedRef, error) {
	s := strings.TrimSpace(ref)
	if s == "" {
		return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "peer is empty")
	}
	switch strings.ToLower(s) {
	case "me", "self", "saved", "saved_messages":
		return ParsedRef{Self: true}, nil
	}
	if strings.HasPrefix(s, "tg://") {
		u, err := url.Parse(s)
		if err != nil {
			return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "unparseable tg:// link")
		}
		if d := u.Query().Get("domain"); d != "" {
			s = d
		} else if inv := u.Query().Get("invite"); inv != "" {
			return ParsedRef{Invite: inv}, nil
		}
	}
	rest := s
	for _, pre := range []string{"https://", "http://"} {
		rest = strings.TrimPrefix(rest, pre)
	}
	rest = strings.TrimPrefix(rest, "www.")
	lowRest := strings.ToLower(rest)
	if strings.HasPrefix(lowRest, "t.me/") || strings.HasPrefix(lowRest, "telegram.me/") || strings.HasPrefix(lowRest, "telegram.dog/") {
		trimmed := rest[strings.Index(rest, "/")+1:]
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		parts := strings.Split(strings.Trim(trimmed, "/"), "/")
		switch {
		case parts[0] == "":
			return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "t.me link has no peer")
		case strings.HasPrefix(parts[0], "+"):
			return ParsedRef{Invite: strings.TrimPrefix(parts[0], "+")}, nil
		case parts[0] == "joinchat" && len(parts) > 1:
			return ParsedRef{Invite: parts[1]}, nil
		case parts[0] == "c" && len(parts) > 1:
			cid, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil || cid <= 0 {
				return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "bad t.me/c link")
			}
			pr := ParsedRef{ID: -1000000000000 - cid}
			if len(parts) > 2 {
				pr.MsgID, _ = strconv.Atoi(parts[len(parts)-1])
			}
			return pr, nil
		default:
			if !usernameRE.MatchString(parts[0]) {
				return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "bad username in t.me link")
			}
			pr := ParsedRef{Username: parts[0]}
			if len(parts) > 1 {
				pr.MsgID, _ = strconv.Atoi(parts[1])
			}
			return pr, nil
		}
	}
	if strings.HasPrefix(s, "+") {
		return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "phone numbers are not supported; use @username, a numeric id or a t.me link")
	}
	if id, err := strconv.ParseInt(s, 10, 64); err == nil {
		if id == 0 {
			return ParsedRef{}, toolerr.New(toolerr.InvalidInput, "peer id 0 is not valid")
		}
		return ParsedRef{ID: id}, nil
	}
	name := strings.TrimPrefix(s, "@")
	if usernameRE.MatchString(name) {
		return ParsedRef{Username: name}, nil
	}
	return ParsedRef{}, toolerr.New(toolerr.InvalidInput,
		"peer must be @username, numeric id, a t.me link or \"me\" (phone numbers are not supported)")
}

// Resolve turns a reference into a Peer, using the network when needed.
func (r *Resolver) Resolve(ctx context.Context, ref string) (Peer, error) {
	pr, err := ParseRef(ref)
	if err != nil {
		return Peer{}, err
	}
	switch {
	case pr.Self:
		return Peer{Kind: policy.KindSaved, ID: r.selfID, rawID: r.selfID, IsSelf: true, Input: &tg.InputPeerSelf{}}, nil
	case pr.Invite != "":
		return Peer{}, toolerr.New(toolerr.InvalidInput, "an invite link is not a peer; use the join tool")
	case pr.Username != "":
		return r.byUsername(ctx, pr.Username)
	default:
		return r.byID(ctx, pr.ID)
	}
}

func (r *Resolver) byUsername(ctx context.Context, name string) (Peer, error) {
	key := strings.ToLower(name)
	r.mu.Lock()
	if p, ok := r.byName[key]; ok {
		r.mu.Unlock()
		return p, nil
	}
	r.mu.Unlock()
	res, err := r.rpc.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: name})
	if err != nil {
		return Peer{}, mapRPCError(err, "username")
	}
	r.Observe(res.Users, res.Chats)
	p, ok := r.FromPeerClass(res.Peer)
	if !ok {
		return Peer{}, toolerr.New(toolerr.NotFound, "username resolved but peer data was missing")
	}
	r.mu.Lock()
	r.byName[key] = p
	r.mu.Unlock()
	return p, nil
}

func (r *Resolver) lookupID(id int64) (Peer, bool) {
	switch {
	case id == r.selfID:
		return Peer{Kind: policy.KindSaved, ID: id, rawID: id, IsSelf: true, Input: &tg.InputPeerSelf{}}, true
	case id <= -1000000000000:
		return r.FromPeerClass(&tg.PeerChannel{ChannelID: -1000000000000 - id})
	case id < 0:
		return r.FromPeerClass(&tg.PeerChat{ChatID: -id})
	default:
		return r.FromPeerClass(&tg.PeerUser{UserID: id})
	}
}

func (r *Resolver) byID(ctx context.Context, id int64) (Peer, error) {
	if p, ok := r.lookupID(id); ok {
		return p, nil
	}
	// Access hashes are only known for peers seen before: scan the dialogs once.
	if err := r.scanDialogs(ctx); err != nil {
		return Peer{}, err
	}
	if p, ok := r.lookupID(id); ok {
		return p, nil
	}
	return Peer{}, toolerr.New(toolerr.NotFound,
		"peer id %d is not known to this account (not in the first dialogs); use @username or a t.me link instead", id)
}

func (r *Resolver) scanDialogs(ctx context.Context) error {
	r.mu.Lock()
	if r.scanned {
		r.mu.Unlock()
		return nil
	}
	r.scanned = true
	r.mu.Unlock()
	req := &tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: 100}
	for page := 0; page < 5; page++ {
		res, err := r.rpc.MessagesGetDialogs(ctx, req)
		if err != nil {
			return mapRPCError(err, "dialogs")
		}
		mod, ok := res.AsModified()
		if !ok {
			return nil
		}
		r.Observe(mod.GetUsers(), mod.GetChats())
		msgs := mod.GetMessages()
		dialogs := mod.GetDialogs()
		if _, isSlice := res.(*tg.MessagesDialogsSlice); !isSlice || len(dialogs) < 100 || len(msgs) == 0 {
			return nil
		}
		last := msgs[len(msgs)-1]
		var lastID, lastDate int
		if m, ok := last.(*tg.Message); ok {
			lastID, lastDate = m.ID, m.Date
		} else {
			return nil
		}
		req.OffsetID, req.OffsetDate = lastID, lastDate
		if d, ok := dialogs[len(dialogs)-1].(*tg.Dialog); ok {
			if p, ok := r.FromPeerClass(d.Peer); ok {
				req.OffsetPeer = p.Input
			}
		}
	}
	return nil
}

// chatNoForwards reports the protected-content flag of the chat or channel a
// message lives in, as far as the cache knows it.
func (r *Resolver) chatNoForwards(pc tg.PeerClass) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch v := pc.(type) {
	case *tg.PeerChannel:
		c := r.channels[v.ChannelID]
		return c != nil && c.Noforwards
	case *tg.PeerChat:
		c := r.chats[v.ChatID]
		return c != nil && c.Noforwards
	}
	return false
}
