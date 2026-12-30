package api

import (
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// InstanceHealthForTest exposes the view's health word to the external test
// package, so the SQL filter can be compared against it.
func (a *API) InstanceHealthForTest(o store.Owned) string { return a.instanceView(o).Health }

// InstanceViewForTest exposes the instance view to the external test package.
func (a *API) InstanceViewForTest(o store.Owned) creatorv1.Instance { return a.instanceView(o) }
