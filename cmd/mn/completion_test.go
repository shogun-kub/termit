package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/complete"
)

// A tree that misses a command is a completion that silently does not offer it, and a tree that invents
// one offers a word the binary rejects. The help text is the list both are held to.
func TestTheCompletionTreeMatchesTheCommandsTheHelpLists(t *testing.T) {
	t.Parallel()
	var printed strings.Builder
	usage(&printed)

	got := mnCommands.Commands()
	want := documentedMnCommands(t, printed.String())
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the completion tree lists %q, the help lists %q", got, want)
	}
}

func TestCompletionWritesAScriptForBothShells(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			stdout, stderr := &strings.Builder{}, &strings.Builder{}
			if code := runCompletion([]string{shell}, stdout, stderr); code != exitOK {
				t.Fatalf("exit = %d, want %d; stderr: %s", code, exitOK, stderr.String())
			}
			script := stdout.String()
			if !strings.Contains(script, "termit-mn") || !strings.Contains(script, `"uv") echo "list show`) {
				t.Errorf("the %s script does not name the binary and its subcommands:\n%s", shell, script)
			}
		})
	}
}

func TestCompletionNeedsAShellItKnows(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{}, {"fish"}} {
		stdout, stderr := &strings.Builder{}, &strings.Builder{}
		if code := runCompletion(args, stdout, stderr); code != exitUsage {
			t.Errorf("%q: exit = %d, want %d", args, code, exitUsage)
		}
		if stderr.Len() == 0 {
			t.Errorf("%q said nothing about what it wanted", args)
		}
	}
}

// The flag table is hand-kept, so it is held to the declarations in the source: a name it offers that no
// command declares is a suggestion the binary rejects, and a declared flag it never offers is a gap
// nobody notices. Short flags are exempt — one letter is not worth completing.
func TestTheCompletedFlagsExist(t *testing.T) {
	t.Parallel()
	declared, err := complete.DeclaredFlags(".", "../../internal/hardencmd")
	if err != nil {
		t.Fatalf("%v", err)
	}
	offered := map[string]bool{}
	for path, words := range mnFlagWords {
		for _, word := range strings.Fields(words) {
			name := strings.TrimPrefix(word, "--")
			offered[name] = true
			if !declared[name] {
				t.Errorf("%q offers %q, which no command declares", path, word)
			}
		}
	}
	for name := range declared {
		if len(name) > 1 && !offered[name] {
			t.Errorf("-%s is declared and no command completes it", name)
		}
	}
}
