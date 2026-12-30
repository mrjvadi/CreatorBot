// Package api puts the service on NATS.
package api

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/aigate/internal/chat"
)

// Admin is the operator's part of the store.
type Admin interface {
	Settings(ctx context.Context) (aiv1.Settings, error)
	SaveSettings(ctx context.Context, v aiv1.Settings, newRate bool, actor string, now time.Time) error
	Models(ctx context.Context) ([]aiv1.Model, error)
	SaveModel(ctx context.Context, m aiv1.Model, actor string) error
	Customers(ctx context.Context, since time.Time, limit int) ([]aiv1.CustomerUsage, error)
	Lost(ctx context.Context, since time.Time) (int64, int64, error)
	Mismatches(ctx context.Context) (int64, error)
}

// concurrentChats bounds the upstream calls in flight in one process.
const concurrentChats = 64

// Server answers every subject of the contract.
type Server struct {
	Chat  *chat.Service
	Admin Admin
	// Knows reports whether an upstream is configured.
	Knows func(string) bool
	Now   func() time.Time
	Log   *slog.Logger

	slots chan struct{}
	wg    sync.WaitGroup
	chats *nats.Subscription
}

// Register serves every subject in the aigate queue group.
func (s *Server) Register(conn *natsx.Conn) error {
	for subj, h := range s.handlers() {
		if err := conn.QueueRespond(subj, aiv1.SubjQueue, h); err != nil {
			return err
		}
	}
	// A chat takes longer than a natsx handler may, and must know whether its
	// reply left before anything is charged.
	s.slots = make(chan struct{}, concurrentChats)
	sub, err := conn.Raw().QueueSubscribe(aiv1.SubjChat, aiv1.SubjQueue, func(m *nats.Msg) {
		s.slots <- struct{}{}
		s.wg.Add(1)
		go func() {
			defer func() { <-s.slots; s.wg.Done() }()
			s.chat(conn.Raw(), m)
		}()
	})
	if err != nil {
		return fmt.Errorf("api: subscribe %s: %w", aiv1.SubjChat, err)
	}
	s.chats = sub
	return conn.Raw().Flush()
}

// Stop takes no more chats and waits for those in flight.
func (s *Server) Stop() {
	if s.chats != nil {
		if err := s.chats.Drain(); err != nil {
			s.Log.Error("drain chats", "err", err)
		}
		for s.chats.IsValid() {
			<-time.After(10 * time.Millisecond)
		}
	}
	s.wg.Wait()
}
