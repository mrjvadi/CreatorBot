package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/micro"
)

type Service struct {
	Description string   `json:"description,omitempty"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Instances   int      `json:"instances"`
	Endpoints   []string `json:"endpoints"`
}

// Discover collects metadata from baseProg micro services over the dedicated bus.
func Discover(ctx context.Context, conn *nats.Conn) ([]Service, error) {
	if !conn.IsConnected() {
		return nil, nats.ErrDisconnected
	}
	ctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	inbox := conn.NewInbox()
	sub, err := conn.SubscribeSync(inbox)
	if err != nil {
		return nil, err
	}
	defer sub.Unsubscribe()
	subject, err := micro.ControlSubject(micro.InfoVerb, "", "")
	if err != nil {
		return nil, err
	}
	if err := conn.PublishRequest(subject, inbox, nil); err != nil {
		return nil, err
	}
	return collect(ctx, sub.NextMsgWithContext)
}

func collect(ctx context.Context, next func(context.Context) (*nats.Msg, error)) ([]Service, error) {
	type key struct{ name, version string }
	groups := make(map[key]*Service)
	seen := make(map[[3]string]bool)
	for received := 0; received < 512; received++ {
		msg, err := next(ctx)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrNoResponders) {
			break
		}
		if err != nil {
			return nil, err
		}
		var info micro.Info
		if len(msg.Data) > 65536 || json.Unmarshal(msg.Data, &info) != nil ||
			info.Type != micro.InfoResponseType || info.Metadata["platform"] != "baseProg" ||
			info.Name == "" || info.ID == "" || info.Version == "" {
			continue
		}
		instance := [3]string{info.Name, info.Version, info.ID}
		if seen[instance] {
			continue
		}
		seen[instance] = true
		k := key{info.Name, info.Version}
		group := groups[k]
		if group == nil {
			group = &Service{Name: info.Name, Version: info.Version, Endpoints: []string{}}
			groups[k] = group
		}
		if description := strings.TrimSpace(info.Description); description != "" &&
			(group.Description == "" || description < group.Description) {
			group.Description = description
		}
		group.Instances++
		for _, ep := range info.Endpoints {
			parts := strings.Split(ep.Subject, ".")
			if len(parts) == 4 && parts[0] == "svc" && parts[2] == info.Name && !slices.Contains(group.Endpoints, ep.Subject) {
				group.Endpoints = append(group.Endpoints, ep.Subject)
			}
		}
	}
	out := make([]Service, 0, len(groups))
	for _, group := range groups {
		slices.Sort(group.Endpoints)
		out = append(out, *group)
	}
	slices.SortFunc(out, func(a, b Service) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Version, b.Version)
	})
	return out, nil
}
