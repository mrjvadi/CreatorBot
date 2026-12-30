package servicev1

import "testing"

func TestIdentityValidate(t *testing.T) {
	ok := Identity{Name: "wallet", Version: "1.0.0", Instance: "wallet-7c9f"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid identity rejected: %v", err)
	}

	bad := map[string]Identity{
		"no name":     {Version: "1", Instance: "a"},
		"no instance": {Name: "wallet", Version: "1"},
		"uppercase":   {Name: "Wallet", Version: "1", Instance: "a"},
		"underscore":  {Name: "wallet_core", Version: "1", Instance: "a"},
		"dot":         {Name: "wallet.core", Version: "1", Instance: "a"},
		"space":       {Name: "wallet core", Version: "1", Instance: "a"},
	}
	for name, id := range bad {
		if err := id.Validate(); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestDeriveStatus(t *testing.T) {
	cases := []struct {
		name string
		deps map[string]DependencyHealth
		want Status
	}{
		{"no dependencies", nil, StatusOK},
		{
			"all healthy",
			map[string]DependencyHealth{
				"postgres": {Status: StatusOK, Critical: true},
				"nats":     {Status: StatusOK, Critical: true},
			},
			StatusOK,
		},
		{
			"non-critical impaired",
			map[string]DependencyHealth{
				"postgres": {Status: StatusOK, Critical: true},
				"cdn":      {Status: StatusDown},
			},
			StatusDegraded,
		},
		{
			"critical down wins over non-critical",
			map[string]DependencyHealth{
				"postgres": {Status: StatusDown, Critical: true},
				"cdn":      {Status: StatusDegraded},
			},
			StatusDown,
		},
		{
			"critical degraded is still down",
			map[string]DependencyHealth{
				"postgres": {Status: StatusDegraded, Critical: true},
			},
			StatusDown,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Derive(c.deps); got != c.want {
				t.Fatalf("Derive = %q, want %q", got, c.want)
			}
		})
	}
}

func TestHealthSubject(t *testing.T) {
	if got, want := HealthSubject("wallet"), "svc.v1.wallet.health"; got != want {
		t.Fatalf("HealthSubject = %q, want %q", got, want)
	}
}
