package agent

import (
	"testing"

	"github.com/shogun-kub/termit/internal/proto"
	"github.com/shogun-kub/termit/internal/uv/state"
)

// A limited node's client set: at the full cap only the server's probe, at the mesh cap the owner's
// own devices beside it, because the mesh's share is what ran out, not the owner's.
func TestLimitedDesired(t *testing.T) {
	t.Parallel()
	answer := proto.SyncResponse{}
	answer.Self.ProbeUUID = "probe-uuid"
	local := []state.LocalUser{{ID: "device-uuid", Label: "phone"}}
	applier := Applier{SelfUUID: "self-uuid", SelfEmail: "owner"}

	applier.Limited, applier.Scope = true, "full"
	got := applier.desired(answer, local)
	if len(got) != 1 || got["probe-uuid"] != probeEmail {
		t.Fatalf("the full cap serves %v, want the probe alone", got)
	}

	applier.Scope = "mesh"
	got = applier.desired(answer, local)
	want := map[string]string{
		"probe-uuid":  probeEmail,
		"self-uuid":   "owner",
		"device-uuid": localEmail(local[0]),
	}
	if len(got) != len(want) {
		t.Fatalf("the mesh cap serves %v, want %v", got, want)
	}
	for id, email := range want {
		if got[id] != email {
			t.Errorf("client %s = %q, want %q", id, got[id], email)
		}
	}

	// No limit: the whole set, probe and local users included.
	applier.Limited = false
	if got := applier.desired(answer, local); len(got) != 3 {
		t.Fatalf("an unlimited node serves %v, want the probe, the owner and the device", got)
	}
}
