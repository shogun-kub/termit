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

// uvFlagWords is the flags each command path takes, as shell words. It is kept by hand because every
// command declares its flags inside its own flag set; TestTheCompletedFlagsExist holds it to those
// declarations by reading this package's source, so a name here that no command declares fails the
// suite. `--help` is not listed: every command that parses flags accepts it, and the script adds it.
var uvFlagWords = map[string]string{
	"agent":             "--config --once --verbose",
	"agentkey":          "--config --install --verbose",
	"bans block":        "--config",
	"bans list":         "--config --json",
	"bans offenders":    "--config --json",
	"bans unban":        "--config",
	"bans unblock":      "--config",
	"device add":        "--config --label --uuid",
	"device list":       "--config",
	"device remove":     "--config",
	"doctor":            "--config --json --verbose",
	"enroll":            "--config --force --invite --mn --no-sync",
	"firewall confirm":  "--config",
	"firewall off":      "--config --dry-run",
	"firewall on":       "--config --default-deny --dry-run --ssh-from",
	"firewall refresh":  "--config --dry-run --url",
	"firewall restore":  "--config --dry-run",
	"firewall rollback": "--config",
	"firewall status":   "--config --json",
	"guard run":         "--config --once",
	"guard status":      "--config --json",
	"init": "--acme-ca --acme-skip-tls-verify --agent-key-file --config --decoy-template --domain --dry-run" +
		" --email --happ-fragment --harden --hysteria --locale --mn --no-hysteria --no-profile-ws --no-warp" +
		" --only --profile-ws --relocate --skip --warp --warp-family --warp-selected --warp-transport" +
		" --xray-download-base --xray-version",
	"menu":        "--config",
	"migrate":     "--config --domain --no-sync --relocate --verbose",
	"net":         "--json --seconds --verbose",
	"options":     "--config --quiet --rotate --verbose",
	"renew-cert":  "--config --force",
	"renew-site":  "--config --dry-run --seed --template --verbose",
	"status":      "--config --json --verbose",
	"sync":        "--check --config --dry-run",
	"unblock":     "--config --domain --no-sync --verbose --vless-url",
	"uninstall":   "--config --dry-run --purge --verbose",
	"upgrade":     "--check --config --release-base --to --verbose",
	"uri":         "--config --label",
	"warp":        "--config --json --verbose",
	"warp mode":   "--config --selected --verbose",
	"warp rotate": "--config --verbose",
	"warp-relay":  "--listen --upstream --verbose",
	"wizard":      "--config --fresh --verbose",
}

// completionScript is what both shells are rendered from.
func completionScript() complete.Script {
	return complete.Script{
		Bin:   "termit-uv",
		Tree:  uvCommands,
		Flags: uvFlagWords,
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
