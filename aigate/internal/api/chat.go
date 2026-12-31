package api

import (
	"context"
	"encoding/json"

	"github.com/nats-io/nats.go"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/aigate/internal/chat"
)

// chat answers one chat request and then records whether the answer left.
func (s *Server) chat(conn *natsx.Conn, m *nats.Msg) {
	// The raw subscription still verifies the signed identity envelope:
	// unsigned, forged, replayed or mis-claimed chats never run
	// (LAW-SECCLOSE-01/02).
	vctx, body, verr := conn.VerifyDelivery(context.Background(), m.Subject, m.Data)
	if verr != nil {
		s.send(conn, m, errorsv1.Fail[aiv1.ChatReply](errorsv1.New(errorsv1.CodeUnauthenticated, "unauthenticated")))
		return
	}
	ctx, cancel := context.WithTimeout(vctx, aiv1.ChatTimeout)
	defer cancel()
	defer func() {
		// The panic value could carry request text, so it is not logged.
		if r := recover(); r != nil {
			s.Log.Error("chat handler panic")
		}
	}()
	d, err := s.admitChat(ctx, body)
	switch {
	case err != nil:
		s.send(conn, m, errorsv1.Fail[aiv1.ChatReply](s.fail(err)))
	case d.Expired():
		s.settle(ctx, d, false)
		s.send(conn, m, errorsv1.Fail[aiv1.ChatReply](errorsv1.New(errorsv1.CodeDeadlineExceeded, "too late")))
	default:
		s.settle(ctx, d, s.send(conn, m, errorsv1.Ok(d.Reply)))
	}
}

func (s *Server) admitChat(ctx context.Context, body []byte) (*chat.Delivery, error) {
	if len(body) > aiv1.MaxRequestBytes {
		return nil, errorsv1.New(errorsv1.CodeInvalidArgument, aiv1.ReasonTooLarge).WithReason(aiv1.ReasonTooLarge)
	}
	req, err := natsx.Decode[aiv1.ChatRequest](body)
	if err != nil {
		return nil, errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")
	}
	if err := req.Validate(); err != nil {
		return nil, errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())
	}
	return s.Chat.Chat(ctx, req)
}

// send reports whether the reply reached the bus.
func (s *Server) send(conn *natsx.Conn, m *nats.Msg, payload any) bool {
	if m.Reply == "" {
		return false
	}
	data, err := json.Marshal(payload)
	if err == nil {
		data, err = conn.SignDelivery(m.Subject+"#reply", data)
	}
	if err == nil {
		err = m.Respond(data)
	}
	if err == nil {
		err = conn.Raw().FlushTimeout(flushTimeout)
	}
	if err != nil {
		s.Log.Error("reply not sent", "err", err)
		return false
	}
	return true
}

func (s *Server) settle(ctx context.Context, d *chat.Delivery, sent bool) {
	if err := d.Done(ctx, sent); err != nil {
		// Left pending: the sweeper books it as lost and charges nothing.
		s.Log.Error("record chat outcome", "err", err)
	}
}
