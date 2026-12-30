package natsroles_test

import (
	"strings"
	"testing"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
)

func TestOnlyThePanelPublishesTheArchiveAdminSubjectsAndOnlyMediaarchiveHearsThem(t *testing.T) {
	admin := map[string]bool{}
	for _, s := range archivev1.AdminSubjects() {
		admin[s] = true
	}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if admin[s] && r.Name != "panel" && !r.DevOnly {
				t.Errorf("%s may publish the archive admin subject %q", r.Name, s)
			}
		}
		for _, e := range r.Subscribe {
			if s := strings.Fields(e)[0]; admin[s] && r.Name != "mediaarchive" {
				t.Errorf("%s may subscribe to the archive admin subject %q", r.Name, s)
			}
		}
	}
	p := subjectsOf(byName(t, "panel"))
	for s := range admin {
		if !p[s] {
			t.Errorf("panel cannot publish %q", s)
		}
	}
}

func TestOnlyTheProductAsksTheCatalogAndItIsAnsweredInAQueue(t *testing.T) {
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if s == archivev1.SubjCatalog && r.Name != "product" && !r.DevOnly {
				t.Errorf("%s may ask the archive catalog", r.Name)
			}
		}
	}
	m := byName(t, "mediaarchive")
	got := map[string]bool{}
	for _, e := range m.Subscribe {
		f := strings.Fields(e)
		if strings.HasPrefix(f[0], "_INBOX.") {
			continue
		}
		if len(f) != 2 || f[1] != archivev1.SubjQueue {
			t.Errorf("%q is not queue-qualified", e)
		}
		got[f[0]] = true
	}
	for _, s := range archivev1.AllSubjects() {
		if !got[s] {
			t.Errorf("mediaarchive does not answer %s", s)
		}
	}
}

func TestMediaarchiveActsThroughTgagentAndHoldsNothingElse(t *testing.T) {
	m := byName(t, "mediaarchive")
	sameSet(t, "mediaarchive", subjectsOf(m), tgagentv1.SubjCall)
	if !m.AllowResponses || m.InboxPrefix != "_INBOX.mediaarchive" {
		t.Errorf("mediaarchive must answer and read its own inbox: %+v", m)
	}
}
