package install

import (
	"strings"
	"testing"
)

// TestHysteriaAssetURLs pins the release path and per-architecture asset names. Hysteria tags carry the
// "app/" prefix, so archiveSource appends only "/v<version>"; a wrong base or a renamed asset must fail
// here before an installer reaches a 404.
func TestHysteriaAssetURLs(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"amd64": "https://github.com/apernet/hysteria/releases/download/app/v2.14.1/hysteria-linux-amd64",
		"arm64": "https://github.com/apernet/hysteria/releases/download/app/v2.14.1/hysteria-linux-arm64",
	}
	for arch, expected := range want {
		pin, err := hysteriaPin(arch)
		if err != nil {
			t.Fatalf("hysteriaPin(%s): %v", arch, err)
		}
		if len(pin.SHA256) != 64 {
			t.Errorf("hysteriaPin(%s) digest = %q, want 64 hex characters", arch, pin.SHA256)
		}
		got, remote, err := archiveSource(hysteriaReleaseBase, hysteriaVersion, pin.Name)
		if err != nil {
			t.Fatalf("archiveSource(%s): %v", arch, err)
		}
		if !remote || !strings.HasPrefix(got, "https://") {
			t.Errorf("archiveSource(%s) = %q, remote %v; want a remote URL", arch, got, remote)
		}
		if got != expected {
			t.Errorf("archiveSource(%s) = %q, want %q", arch, got, expected)
		}
	}
}
