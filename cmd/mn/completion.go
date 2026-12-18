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
uninstall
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

// mnFlagWords is the flags each command path takes, as shell words. It is kept by hand because every
// command declares its flags inside its own flag set; TestTheCompletedFlagsExist holds it to those
// declarations by reading this package's source and the hardening package both binaries share, so a
// name here that no command declares fails the suite. `--help` is not listed: the script adds it.
var mnFlagWords = map[string]string{
	"admin rotate":      "--config --socket --token --token-file --token-out",
	"backup":            "--config --out",
	"bans block":        "--config",
	"bans list":         "--config --json",
	"bans offenders":    "--config --json",
	"bans unban":        "--config",
	"bans unblock":      "--config",
	"check now":         "--all --config --socket --token --token-file",
	"epoch rotate":      "--config --socket --token --token-file",
	"firewall confirm":  "--config",
	"firewall off":      "--config --dry-run",
	"firewall on":       "--config --default-deny --dry-run --ssh-from",
	"firewall refresh":  "--config --dry-run --url",
	"firewall restore":  "--config --dry-run",
	"firewall rollback": "--config",
	"firewall status":   "--config --json",
	"guard run":         "--config --once",
	"guard status":      "--config --json",
	"home adopt":        "--config --from --socket --token --token-file --uv",
	"home handoff":      "--config --force --socket --token --token-file --to --uv",
	"init": "--acme-ca --acme-skip-tls-verify --admin --admin-token-out --api-prefix --config --data-dir" +
		" --decoy-template --domain --email --fragment --happ-fragment --invite-uses --listen --locale --mode" +
		" --no-fragmentation --record-fragment",
	"invite create": "--config --expires-hours --note --socket --token --token-file --uses",
	"invite list":   "--config --socket --token --token-file",
	"invite policy": "--config --force --mode --socket --token --token-file",
	"invite revoke": "--config --socket --token --token-file",
	"menu":          "--config --socket --token --token-file",
	"policy set":    "--config --socket --token --token-file",
	"policy show":   "--config --socket --token --token-file",
	"restore":       "--config --data-dir --force --from --master-key",
	"serve":         "--config --http",
	"status":        "--config --socket --token --token-file",
	"sub rotate":    "--config --domain --socket --token --token-file",
	"uninstall":     "--config --dry-run --purge",
	"update":        "--apply --check --config --release-base",
	"uv agentkey":   "--config --socket --token --token-file",
	"uv approve":    "--config --socket --token --token-file",
	"uv block":      "--config --reason --socket --token --token-file",
	"uv check now":  "--config --socket --token --token-file",
	"uv forget":     "--config --force --socket --token --token-file",
	"uv list":       "--config --socket --token --token-file",
	"uv reject":     "--config --socket --token --token-file",
	"uv reissue":    "--config --socket --token --token-file",
	"uv rm":         "--config --reason --socket --token --token-file",
	"uv show":       "--config --socket --token --token-file",
	"uv unblock":    "--config --reason --socket --token --token-file",
}

// completionScript is what both shells are rendered from.
func completionScript() complete.Script {
	return complete.Script{
		Bin:   "termit-mn",
		Tree:  mnCommands,
		Flags: mnFlagWords,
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
