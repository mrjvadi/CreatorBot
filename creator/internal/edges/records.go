package edges

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// The DNS records that must exist, beside what the world sees now.

type dnsCache struct {
	mu   sync.Mutex
	key  string
	at   time.Time
	list []creatorv1.DNSRecord
}

func (c *dnsCache) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key = ""
}

// wanted is one name and the addresses that must be behind it.
type wanted struct {
	name, lookup string
	addrs        []string
}

// inRotation are the addresses DNS should hand out: joined edges that take
// subscriptions and are neither paused nor draining. A silent edge is left
// out, so the record that still has it shows as wrong; when every one is
// silent the fault is more likely here, and none is left out.
func inRotation(list []Edge, now time.Time) []string {
	var all, answering []string
	for _, e := range list {
		if e.Joined.IsZero() || e.Paused || e.Draining || !e.SubIn {
			continue
		}
		all = append(all, e.Address)
		if state(e, now) != creatorv1.EdgeNotAnswering {
			answering = append(answering, e.Address)
		}
	}
	if len(answering) == 0 {
		return all
	}
	return answering
}

func random() string {
	var b [5]byte
	_, _ = rand.Read(b[:])
	return "check-" + hex.EncodeToString(b[:])
}

func (s *Service) records(ctx context.Context, base string, list []Edge, now time.Time) []creatorv1.DNSRecord {
	pool := inRotation(list, now)
	names := []wanted{
		{name: "*." + base, lookup: random() + "." + base, addrs: pool},
		{name: "edge." + base, lookup: "edge." + base, addrs: pool},
	}
	for _, e := range list {
		if !e.Joined.IsZero() {
			names = append(names, wanted{name: e.ID + "." + base, lookup: e.ID + "." + base, addrs: []string{e.Address}})
		}
	}
	key := base
	for _, n := range names {
		key += "|" + n.name + "=" + strings.Join(n.addrs, ",")
	}
	s.dns.mu.Lock()
	defer s.dns.mu.Unlock()
	if s.dns.key == key && now.Sub(s.dns.at) < recordsCachedOn {
		return s.dns.list
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	seen := make([][]string, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seen[i] = s.lookup(ctx, n.lookup)
		}()
	}
	wg.Wait()
	out := []creatorv1.DNSRecord{}
	for i, n := range names {
		for _, kind := range []string{"A", "AAAA"} {
			want, got := family(n.addrs, kind), family(seen[i], kind)
			if kind == "AAAA" && len(want) == 0 && len(got) == 0 {
				continue
			}
			out = append(out, creatorv1.DNSRecord{Name: n.name, Type: kind, Want: want, Seen: got, State: recordState(want, got, seen[i] != nil)})
		}
	}
	s.dns.key, s.dns.at, s.dns.list = key, now, out
	return out
}

// lookup is what the first reachable resolver answers; nil when none does, an
// empty list when the name has no address.
func (s *Service) lookup(ctx context.Context, name string) []string {
	for _, r := range s.cfg.Resolvers {
		if addrs, err := r.LookupAddrs(ctx, name); err == nil {
			return append([]string{}, addrs...)
		}
	}
	return nil
}

func family(addrs []string, kind string) []string {
	out := []string{}
	for _, a := range addrs {
		ip, err := netip.ParseAddr(a)
		if err == nil && ip.Unmap().Is4() == (kind == "A") {
			out = append(out, ip.Unmap().String())
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func recordState(want, got []string, asked bool) string {
	if !asked {
		return "unknown"
	}
	for _, g := range got {
		if !slices.Contains(want, g) {
			return "wrong"
		}
	}
	if len(got) < len(want) {
		return "missing"
	}
	return "ok"
}
