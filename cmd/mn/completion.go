package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/shogun-kub/termit/internal/complete"
)

// mnCommands is the tree `termit-mn completion` writes its scripts from: one command per line,
// subcommands after a colon, in the order the usage text lists them.
const mnCommands = complete.Tree(`init
serve
backup
restore
invite: create list revoke policy
uv: list show approve reject reissue agentkey block unblock rm forget check
uv check: now
check: now
policy: show set
admin: rotate
completion
update
sub: rotate
home: handoff adopt
epoch: rotate
status
firewall: status on off confirm rollback refresh restore
bans: list offenders block unban unblock
guard: status run
version
menu
help
`)

// completionScript is what both shells are rendered from. Only the flags every command takes are here:
// `--token-file` and `--socket` belong to the admin commands, and completing a flag the command in front of
// you rejects is worse than completing none.
func completionScript() complete.Script {
	return complete.Script{
		Bin:    "termit-mn",
		Tree:   mnCommands,
		Common: []string{"--config", "--help"},
	}
}

// runCompletion prints a completion script. It writes nothing and opens no socket: the tree is a
// constant and the script is shell text.
func runCompletion(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("termit-mn completion", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, `Usage: termit-mn completion bash|zsh

Writes a shell completion script: the commands, their subcommands, and the flags every command takes.
Source it in your shell's start-up file, or drop it where that shell looks for completions.
`)
	}
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn completion: one shell is required, bash or zsh")
		return exitUsage
	}
	script := completionScript()
	switch flags.Arg(0) {
	case "bash":
		fmt.Fprint(stdout, script.Bash())
	case "zsh":
		fmt.Fprint(stdout, script.Zsh())
	default:
		fmt.Fprintf(stderr, "termit-mn completion: unknown shell %q; bash and zsh are the two\n", flags.Arg(0))
		return exitUsage
	}
	return exitOK
}
