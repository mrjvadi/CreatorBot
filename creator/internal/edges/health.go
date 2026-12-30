package edges

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// SeenCertificate records what edged last said of the certificates. It is kept
// in memory only: edged says it again with its next report.
func (s *Service) SeenCertificate(c creatorv1.EdgeCertificate) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	s.cert = c
}

// seenInboxes records what edges count of the payment calls they keep. Like the
// certificate it lives in memory: an edge says it again with every report, and
// one that says nothing keeps its last word.
func (s *Service) seenInboxes(list []Status) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	if s.inboxes == nil {
		s.inboxes = map[string]creatorv1.EdgeInbox{}
	}
	for _, st := range list {
		if st.Inbox != nil {
			s.inboxes[st.ID] = *st.Inbox
		}
	}
}

func (s *Service) inbox(id string) *creatorv1.EdgeInbox {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	if v, ok := s.inboxes[id]; ok {
		return &v
	}
	return nil
}

func (s *Service) certificate() creatorv1.EdgeCertificate {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	return s.cert
}

// Health is what the monitor alerts on.
func (s *Service) Health(ctx context.Context) (creatorv1.EdgeHealth, error) {
	out := creatorv1.EdgeHealth{Edges: []creatorv1.EdgeHealthItem{}, Records: []creatorv1.DNSRecord{}}
	if err := s.Load(ctx); err != nil {
		return out, err
	}
	set, _ := s.current()
	now := s.cfg.Now()
	list, err := s.store.Edges(ctx, now)
	if err != nil {
		return out, err
	}
	for _, e := range list {
		out.Edges = append(out.Edges, creatorv1.EdgeHealthItem{ID: e.ID, Name: e.Name, Address: e.Address,
			State: state(e, now), LastSeen: e.LastSeen, KeyChanged: e.KeyChanged, Inbox: s.inbox(e.ID)})
	}
	out.MainKeyChanged = set.MainKeyChanged
	if set.DomainsOn && set.BaseDomain != "" && len(list) > 0 {
		for _, r := range s.records(ctx, set.BaseDomain, list, now) {
			if r.State != "ok" {
				out.Records = append(out.Records, r)
			}
		}
	}
	if len(list) > 0 {
		out.Certificate = s.certificate()
	}
	// With the switch off no bot's requests go through an edge.
	if set.RequestsOutOn {
		if out.NoExit, err = s.store.WithoutExit(ctx, now.Add(-silentAfter)); err != nil {
			return out, err
		}
	}
	return out, nil
}
