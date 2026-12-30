package baseprog

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/micro"
)

func TestDiscoverGroupsReplicasAndFiltersForeignServices(t *testing.T) {
	info := func(id, platform, endpoint, description string) *nats.Msg {
		data, err := json.Marshal(micro.Info{
			ServiceIdentity: micro.ServiceIdentity{Name: "new-service", Version: "1.0.0", ID: id, Metadata: map[string]string{"platform": platform}},
			Type:            micro.InfoResponseType, Description: description, Endpoints: []micro.EndpointInfo{{Subject: endpoint}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return &nats.Msg{Data: data}
	}
	messages := []*nats.Msg{
		info("a", "baseProg", "svc.v1.new-service.status", ""),
		info("a", "baseProg", "svc.v1.new-service.status", ""),
		info("b", "baseProg", "svc.v1.new-service.latest", " Service documentation "),
		info("foreign", "other", "svc.v1.new-service.remove", "Foreign service"),
	}
	rows, err := collect(context.Background(), func(context.Context) (*nats.Msg, error) {
		if len(messages) == 0 {
			return nil, context.DeadlineExceeded
		}
		msg := messages[0]
		messages = messages[1:]
		return msg, nil
	})
	if err != nil || len(rows) != 1 || rows[0].Instances != 2 || len(rows[0].Endpoints) != 2 || rows[0].Description != "Service documentation" {
		t.Fatalf("unexpected catalog: %+v, %v", rows, err)
	}
}
