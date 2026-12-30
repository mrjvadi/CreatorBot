package observe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

const (
	usersWait  = time.Second // for one instance's health reply
	usersAtOne = 8           // instances asked at once
)

// countUsers fills in the user count of every running instance that tells one.
func (o *Observer) countUsers(ctx context.Context, containers []monitorv1.Container) {
	if o.users == nil {
		return
	}
	var wg sync.WaitGroup
	slot := make(chan struct{}, usersAtOne)
	for i := range containers {
		c := &containers[i]
		if c.Kind != monitorv1.KindInstance || c.State != "running" {
			continue
		}
		wg.Add(1)
		slot <- struct{}{}
		go func() {
			defer func() { <-slot; wg.Done() }()
			c.Users = o.users(ctx, c.Name)
		}()
	}
	wg.Wait()
}

// HealthUsers reads "users" from a product's health reply on the internal
// network. url gives a container's health address.
func HealthUsers(client *http.Client, url func(name string) string) func(context.Context, string) *int {
	return func(ctx context.Context, name string) *int {
		ctx, cancel := context.WithTimeout(ctx, usersWait)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url(name), nil)
		if err != nil {
			return nil
		}
		res, err := client.Do(req)
		if err != nil {
			return nil
		}
		defer res.Body.Close()
		var reply struct {
			Users *int `json:"users"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&reply); err != nil {
			return nil
		}
		if reply.Users != nil && *reply.Users < 0 {
			return nil
		}
		return reply.Users
	}
}

// ProductHealthURL is where an instance's container answers a health probe.
func ProductHealthURL(name string) string { return "http://" + name + ":8080" + productv1.HealthPath }
