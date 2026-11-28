package main

import (
	"fmt"

	"github.com/shogun-kub/termit/internal/complete"
)

// uvCommands is the tree `termit-uv completion` writes its scripts from: one command per line,
// subcommands after a colon, in the order the usage text lists them.
const uvCommands = complete.Tree(`init
doctor
net
status
device: list add remove
renew-cert
uri
options
wizard
renew-site
enroll
sync
agent
unblock
upgrade
migrate
agentkey
completion
warp: status mode rotate
warp-relay
firewall: status on off confirm rollback refresh restore
bans: list offenders block unban unblock
guard: status run
uninstall
version
menu
help
`)

// completionScript is what both shells are rendered from. Only the flags every command takes are here:
// `--verbose` is on most of them, and completing a flag the command in front of you rejects is worse than
// completing none.
func completionScript() complete.Script {
	return complete.Script{
		Bin:    "termit-uv",
		Tree:   uvCommands,
		Common: []string{"--config", "--help"},
	}
}

// runCompletion prints a completion script. It writes nothing to the node: the tree is a constant and
// the script is shell text, so this is safe to run anywhere, as any user.
func (a *application) runCompletion(args []string) int {
	flags := a.newFlagSet("completion", `Writes a shell completion script for this binary: the commands and subcommands, and the
flags every command takes. Source it in your shell's start-up file, or drop it where that shell looks for
completions.
  termit-uv completion bash
  termit-uv completion zsh`)
	if err := flags.Parse(args); err != nil {
		return a.flagError(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(a.stderr, "termit-uv completion: one shell is required, bash or zsh")
		return exitUsage
	}
	script := completionScript()
	switch flags.Arg(0) {
	case "bash":
		fmt.Fprint(a.stdout, script.Bash())
	case "zsh":
		fmt.Fprint(a.stdout, script.Zsh())
	default:
		fmt.Fprintf(a.stderr, "termit-uv completion: unknown shell %q; bash and zsh are the two\n", flags.Arg(0))
		return exitUsage
	}
	return exitOK
}
