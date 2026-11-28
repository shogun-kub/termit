package main

import (
	"slices"
	"strings"
	"testing"
)

// A tree that misses a command is a completion that silently does not offer it, and a tree that invents
// one offers a word the binary rejects. The help text is the list both are held to.
func TestTheCompletionTreeMatchesTheCommandsTheHelpLists(t *testing.T) {
	t.Parallel()
	app, _, _ := newTestApp(t)
	var usage strings.Builder
	app.usage(&usage)

	got := uvCommands.Commands()
	want := documentedCommands(t, usage.String())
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
			app, stdout, stderr := newTestApp(t)
			if code := app.run([]string{"completion", shell}); code != exitOK {
				t.Fatalf("exit = %d, want %d; stderr: %s", code, exitOK, stderr.String())
			}
			script := stdout.String()
			if !strings.Contains(script, "termit-uv") || !strings.Contains(script, `"device") echo "list add remove"`) {
				t.Errorf("the %s script does not name the binary and its subcommands:\n%s", shell, script)
			}
		})
	}
}

func TestCompletionNeedsAShellItKnows(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"completion"}, {"completion", "fish"}} {
		app, _, stderr := newTestApp(t)
		if code := app.run(args); code != exitUsage {
			t.Errorf("%q: exit = %d, want %d", args, code, exitUsage)
		}
		if stderr.Len() == 0 {
			t.Errorf("%q said nothing about what it wanted", args)
		}
	}
}
