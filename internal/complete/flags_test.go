package complete

import (
	"os"
	"path/filepath"
	"testing"
)

// The scanner reads text, so its two shapes and the one thing it must not mistake for a flag are worth a
// test of their own: a completion that offered a version string as a flag would be a suggestion the
// binary rejects, and the binaries lean on this to keep their tables honest.
func TestDeclaredFlagsReadsTheTwoShapes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body := `package main

func run() {
	flags := flag.NewFlagSet("x", flag.ContinueOnError)
	_ = flags.String("config", "", "path")
	_ = flags.Bool("json", false, "print as JSON")
	_ = flags.Int("uses", 1, "how many")
	_ = flags.Duration("gap", 0, "wait")
	_ = flags.Float64("ratio", 0, "share")
	flags.Var(verboseFlag{}, "verbose", "log every step")
	fmt.Fprintln(stdout, version.String("termit-uv"))
}
`
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("%v", err)
		}
	}
	write("main.go", body)
	// A test file is not a command: its helpers must not become flags.
	write("main_test.go", `package main

func helper() { flags := flag.NewFlagSet("t", 0); _ = flags.Bool("test-only", false, "") }
`)

	got, err := DeclaredFlags(dir)
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"config", "json", "uses", "gap", "ratio", "verbose"} {
		if !got[want] {
			t.Errorf("-%s was not found in the source", want)
		}
	}
	if got["test-only"] {
		t.Error("a test file's flag was read as a command's")
	}
	if got["termit-uv"] {
		t.Error("a version string was read as a flag")
	}
	if _, err := DeclaredFlags(filepath.Join(dir, "absent")); err == nil {
		t.Error("a missing directory returned no error")
	}
}
