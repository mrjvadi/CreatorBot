package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

type edgeConsole struct {
	*accessConsole
	removed []creatorv1.EdgeRemoveRequest
}

func (e *edgeConsole) AdminEdges(context.Context) (creatorv1.EdgeFleet, error) {
	return creatorv1.EdgeFleet{}, nil
}
func (e *edgeConsole) AdminEdgeAdd(_ context.Context, r creatorv1.EdgeAddRequest) (creatorv1.EdgeServer, error) {
	return creatorv1.EdgeServer{ID: "e1", Name: r.Name}, nil
}
func (e *edgeConsole) AdminEdgeJoin(context.Context, creatorv1.EdgeJoinRequest) (creatorv1.EdgeServer, error) {
	return creatorv1.EdgeServer{}, nil
}
func (e *edgeConsole) AdminEdgeUpdate(context.Context, creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error) {
	return creatorv1.EdgeServer{}, nil
}
func (e *edgeConsole) AdminEdgeRemove(_ context.Context, r creatorv1.EdgeRemoveRequest) (creatorv1.EdgeServer, error) {
	e.removed = append(e.removed, r)
	if !r.Confirm {
		err := errorsv1.New(errorsv1.CodeFailedPrecondition, "drain it first")
		err.Details = map[string]string{"reason": creatorv1.ReasonEdgeNotDrained}
		return creatorv1.EdgeServer{}, err
	}
	return creatorv1.EdgeServer{ID: r.ID}, nil
}
func (e *edgeConsole) AdminEdgeSettings(context.Context, creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error) {
	return creatorv1.EdgeSettings{}, nil
}

func TestEdgeServersAreSeenWithServersAndChangedByOwners(t *testing.T) {
	r, access := accessHub(t)
	c := &edgeConsole{accessConsole: access}
	r.h.cfg.Console = c
	access.perms["user:555"] = []string{creatorv1.PermServers}

	code, body := do(r, testStaff, http.MethodGet, "/api/admin/edges")
	if code != http.StatusOK || strings.Contains(body, "null") {
		t.Fatalf("list: %d %s", code, body)
	}
	if rec := post(r, testStaff, "/api/admin/edges/e1/remove", `{"confirm":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("staff removed an edge: %d", rec.Code)
	}
	if len(c.removed) != 0 {
		t.Fatal("reached creator")
	}
	// The path names the edge, not the body; the refusal keeps its reason.
	rec := post(r, testOwner, "/api/admin/edges/e2/remove", `{"id":"e9"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), creatorv1.ReasonEdgeNotDrained) || c.removed[0].ID != "e2" {
		t.Fatalf("%d %s %+v", rec.Code, rec.Body, c.removed)
	}
	if rec := post(r, testOwner, "/api/admin/edges", `{"name":"de-1","address":"203.0.113.7"}`); rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	last := access.log[len(access.log)-1]
	if !strings.Contains(string(last.After), "203.0.113.7") {
		t.Fatalf("audit: %s", last.After)
	}
}
