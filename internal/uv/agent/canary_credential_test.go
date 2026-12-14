package agent

import (
	"context"
	"testing"

	"github.com/shogun-kub/termit/internal/proto"
)

// fakeCanary records which credential the check would dial with.
type fakeCanary struct {
	uuid  string
	calls int
}

func (f *fakeCanary) Check(context.Context) error { f.calls++; return nil }

func (f *fakeCanary) WithUUID(uuid string) CanaryCheck {
	swapped := *f
	swapped.uuid = uuid
	return &swapped
}

// At the full cap the owner's own credential is not in the client set, so the check has to dial with the
// probe; anything else fails on a correct configuration and rolls the limit back.
func TestTheCanaryUsesTheCredentialTheLimitKeeps(t *testing.T) {
	t.Parallel()
	answer := proto.SyncResponse{}
	answer.Self.ProbeUUID = "probe-uuid"
	owner := &fakeCanary{uuid: "self-uuid"}
	applier := Applier{Canary: owner}

	if got := applier.canaryFor(answer); got != CanaryCheck(owner) {
		t.Fatalf("an unlimited node checks with %v, want the owner's canary", got)
	}

	applier.Limited, applier.Scope = true, "mesh"
	if got := applier.canaryFor(answer); got != CanaryCheck(owner) {
		t.Fatalf("the mesh cap keeps the owner, so the check dials with %v", got)
	}

	applier.Scope = "full"
	swapped, ok := applier.canaryFor(answer).(*fakeCanary)
	if !ok || swapped.uuid != "probe-uuid" {
		t.Fatalf("the full cap checks with %+v, want the probe", swapped)
	}
	if owner.uuid != "self-uuid" {
		t.Fatal("the applier's own canary was mutated")
	}
}
