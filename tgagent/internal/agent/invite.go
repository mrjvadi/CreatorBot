package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/policy"
)

// This file is the daemon's tag-group joining, NOT a tool: nothing here is in
// the registry, so no MCP client, CLI or service caller can reach it. It
// bypasses write_allow on purpose: joining a tag's group is the owner's
// explicit panel configuration. The daemon audits every use with the operator
// who configured it.

// InviteRPC is what joining needs beyond RPC. *tg.Client satisfies it; an
// agent whose RPC does not simply cannot join groups.
type InviteRPC interface {
	MessagesExportChatInvite(ctx context.Context, request *tg.MessagesExportChatInviteRequest) (tg.ExportedChatInviteClass, error)
	MessagesEditExportedChatInvite(ctx context.Context, request *tg.MessagesEditExportedChatInviteRequest) (tg.MessagesExportedChatInviteClass, error)
	ChannelsGetParticipant(ctx context.Context, request *tg.ChannelsGetParticipantRequest) (*tg.ChannelsChannelParticipant, error)
}

var _ InviteRPC = (*tg.Client)(nil)

// InviteError is a join failure with a stable reason (tgagentv1.JoinReason*).
// Its text is the reason and nothing else: no link, no Telegram text.
type InviteError struct {
	Reason string
	// Permanent failures will not get better by trying again.
	Permanent bool
	// Wait is set for a FLOOD_WAIT.
	Wait time.Duration
}

func (e *InviteError) Error() string { return e.Reason }

func perm(reason string) *InviteError { return &InviteError{Reason: reason, Permanent: true} }
func soft(reason string) *InviteError { return &InviteError{Reason: reason} }

// TagInvite is a temporary invite link. The link exists only inside this value
// and is never formatted: every printing verb yields "[invite]".
type TagInvite struct {
	peer  Peer
	link  string
	Title string // the chat's title, learned from Telegram
}

func (TagInvite) String() string             { return "[invite]" }
func (TagInvite) GoString() string           { return "[invite]" }
func (TagInvite) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte("[invite]")) }

func (i *TagInvite) hash() string {
	l := strings.TrimSpace(i.link)
	if k := strings.LastIndex(l, "/"); k >= 0 {
		l = l[k+1:]
	}
	return strings.TrimPrefix(l, "+")
}

func (a *Agent) inviteRPC() (InviteRPC, bool) {
	r, ok := a.cfg.RPC.(InviteRPC)
	return r, ok
}

// inviteErr maps a Telegram error to an InviteError. Telegram's text is never
// kept: only the error type decides the reason.
func inviteErr(err error, fallback string) *InviteError {
	var ie *InviteError
	if errors.As(err, &ie) {
		return ie
	}
	if d, ok := tgerr.AsFloodWait(err); ok {
		return &InviteError{Reason: tgagentv1.JoinReasonFloodWait, Wait: d}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return soft(fallback)
	}
	if rpc, ok := tgerr.As(err); ok {
		switch rpc.Type {
		case "USER_ALREADY_PARTICIPANT":
			return nil
		case "INVITE_HASH_EXPIRED", "INVITE_HASH_INVALID", "INVITE_HASH_EMPTY":
			return soft(tgagentv1.JoinReasonInviteExpired)
		case "USER_BANNED_IN_CHANNEL", "USER_KICKED":
			return perm(tgagentv1.JoinReasonBanned)
		case "CHANNELS_TOO_MUCH":
			return perm(tgagentv1.JoinReasonTooManyChats)
		case "USERS_TOO_MUCH":
			return perm(tgagentv1.JoinReasonGroupFull)
		case "INVITE_REQUEST_SENT":
			return perm(tgagentv1.JoinReasonApprovalRequired)
		case "CHAT_ADMIN_REQUIRED", "CHAT_ADMIN_INVITE_REQUIRED":
			return perm(tgagentv1.JoinReasonInviterNoInvite)
		case "CHANNEL_INVALID", "CHANNEL_PRIVATE", "PEER_ID_INVALID", "CHAT_ID_INVALID":
			return perm(tgagentv1.JoinReasonChatNotFound)
		}
	}
	return soft(fallback)
}

// CreateTagInvite makes a one-use, short-lived invite link to chatID with this
// (the inviter's) account, after checking that the account really is admin of
// the chat with the right to invite. Nothing is created if it is not.
func (a *Agent) CreateTagInvite(ctx context.Context, chatID int64, ttl time.Duration) (*TagInvite, *InviteError) {
	rpc, ok := a.inviteRPC()
	if !ok {
		return nil, perm(tgagentv1.JoinReasonInternal)
	}
	p, err := a.R.byID(ctx, chatID)
	if err != nil || (p.Kind != policy.KindChannel && p.Kind != policy.KindChat) {
		if err != nil && isCtx(err) {
			return nil, soft(tgagentv1.JoinReasonInviterUnreachable)
		}
		return nil, perm(tgagentv1.JoinReasonChatNotFound)
	}
	if ie := a.checkInviterRights(ctx, rpc, p); ie != nil {
		return nil, ie
	}
	if ttl <= 0 || ttl > time.Hour {
		ttl = 10 * time.Minute
	}
	res, err := rpc.MessagesExportChatInvite(ctx, &tg.MessagesExportChatInviteRequest{
		Peer: p.Input, ExpireDate: int(time.Now().Add(ttl).Unix()), UsageLimit: 1, RequestNeeded: false})
	if err != nil {
		ie := inviteErr(err, tgagentv1.JoinReasonInviteFailed)
		if ie == nil || ie.Reason == tgagentv1.JoinReasonInviteExpired {
			ie = soft(tgagentv1.JoinReasonInviteFailed)
		}
		return nil, ie
	}
	exp, ok := res.(*tg.ChatInviteExported)
	if !ok || exp.Link == "" {
		return nil, soft(tgagentv1.JoinReasonInviteFailed)
	}
	return &TagInvite{peer: p, link: exp.Link, Title: p.Title}, nil
}

func isCtx(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// checkInviterRights: creator, or admin with invite_users.
func (a *Agent) checkInviterRights(ctx context.Context, rpc InviteRPC, p Peer) *InviteError {
	if p.Kind == policy.KindChannel {
		res, err := rpc.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: p.Channel, Participant: &tg.InputPeerSelf{}})
		if err != nil {
			if rp, ok := tgerr.As(err); ok && (rp.Type == "USER_NOT_PARTICIPANT" || rp.Type == "CHAT_ADMIN_REQUIRED") {
				return perm(tgagentv1.JoinReasonInviterNotAdmin)
			}
			return inviteErr(err, tgagentv1.JoinReasonInviterUnreachable)
		}
		switch v := res.Participant.(type) {
		case *tg.ChannelParticipantCreator:
			return nil
		case *tg.ChannelParticipantAdmin:
			if v.AdminRights.InviteUsers {
				return nil
			}
			return perm(tgagentv1.JoinReasonInviterNoInvite)
		}
		return perm(tgagentv1.JoinReasonInviterNotAdmin)
	}
	full, err := a.cfg.RPC.MessagesGetFullChat(ctx, p.rawID)
	if err != nil {
		return inviteErr(err, tgagentv1.JoinReasonInviterUnreachable)
	}
	cf, ok := full.FullChat.(*tg.ChatFull)
	if !ok {
		return perm(tgagentv1.JoinReasonInviterNotAdmin)
	}
	parts, ok := cf.Participants.(*tg.ChatParticipants)
	if !ok {
		return perm(tgagentv1.JoinReasonInviterNotAdmin)
	}
	for _, pt := range parts.Participants {
		switch v := pt.(type) {
		case *tg.ChatParticipantCreator:
			if v.UserID == a.cfg.Self.ID {
				return nil
			}
		case *tg.ChatParticipantAdmin:
			if v.UserID == a.cfg.Self.ID {
				return nil
			}
		}
	}
	return perm(tgagentv1.JoinReasonInviterNotAdmin)
}

// JoinViaTagInvite joins THIS account to the chat behind inv. Already being a
// member is success (nil).
func (a *Agent) JoinViaTagInvite(ctx context.Context, inv *TagInvite) *InviteError {
	h := inv.hash()
	if h == "" {
		return soft(tgagentv1.JoinReasonInviteFailed)
	}
	res, err := a.cfg.RPC.MessagesImportChatInvite(ctx, h)
	if err != nil {
		return inviteErr(err, tgagentv1.JoinReasonJoinFailed)
	}
	if _, web := res.(*tg.MessagesChatInviteJoinResultWebView); web {
		return perm(tgagentv1.JoinReasonApprovalRequired)
	}
	return nil
}

// RevokeTagInvite revokes the link (one retry). Failure is reported but the
// link is one-use and expires on its own.
func (a *Agent) RevokeTagInvite(ctx context.Context, inv *TagInvite) error {
	rpc, ok := a.inviteRPC()
	if !ok || inv == nil {
		return errors.New("no invite to revoke")
	}
	var last error
	for i := 0; i < 2; i++ {
		_, last = rpc.MessagesEditExportedChatInvite(ctx, &tg.MessagesEditExportedChatInviteRequest{
			Revoked: true, Peer: inv.peer.Input, Link: inv.link})
		if last == nil {
			return nil
		}
		if _, flood := tgerr.AsFloodWait(last); flood || isCtx(last) {
			break
		}
	}
	// Never wrap last: gotd errors can carry the request.
	return errors.New("revoke failed")
}
