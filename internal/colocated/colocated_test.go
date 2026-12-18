package colocated_test

import (
	"testing"

	"github.com/shogun-kub/termit/internal/colocated"
	"github.com/shogun-kub/termit/internal/decoy"
)

func TestOtherDecoyTemplatePicksTheOtherArchetype(t *testing.T) {
	t.Parallel()
	if got := colocated.OtherDecoyTemplate(decoy.TemplatePortal); got != decoy.TemplateProduct {
		t.Errorf("other than portal = %q, want product", got)
	}
	if got := colocated.OtherDecoyTemplate(decoy.TemplateProduct); got != decoy.TemplatePortal {
		t.Errorf("other than product = %q, want portal", got)
	}
	if got := colocated.OtherDecoyTemplate("unknown"); got == "unknown" || !decoy.KnownTemplate(got) {
		t.Errorf("other than unknown = %q, want a known template", got)
	}
}

func TestInstalled(t *testing.T) {
	t.Parallel()
	if colocated.Installed("/does/not/exist") {
		t.Error("a missing path is reported installed")
	}
}
