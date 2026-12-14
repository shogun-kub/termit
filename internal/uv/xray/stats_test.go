package xray_test

import (
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/uv/xray"
)

// Per-user counters are off unless a node asked for them: the document stays byte-identical for
// every node without a traffic budget, which is what keeps the golden tests and the daily reconcile
// honest.
func TestUserStatsAreOptIn(t *testing.T) {
	t.Parallel()
	spec := xray.DefaultSpec()
	spec.Path = "/p/"
	spec.Clients = []xray.Client{{ID: "8f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5", Email: "owner"}}

	plain, err := xray.Generate(spec)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if strings.Contains(string(plain), `"stats"`) || strings.Contains(string(plain), `"policy"`) {
		t.Fatalf("a node without a budget carries counters:\n%s", plain)
	}

	spec.UserStats = true
	body, err := xray.Generate(spec)
	if err != nil {
		t.Fatalf("Generate with stats: %v", err)
	}
	for _, want := range []string{`"stats": {}`, `"statsUserUplink": true`, `"statsUserDownlink": true`,
		`"StatsService"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the document does not carry %s:\n%s", want, body)
		}
	}
	if strings.Contains(string(plain), `"StatsService"`) {
		t.Fatal("a node without a budget exposes the stats service")
	}
}
