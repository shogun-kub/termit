// Command termit-mn is the Termit management server and admin CLI.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/shogun-kub/termit/internal/termui"
	"github.com/shogun-kub/termit/internal/version"
)

// Exit codes, shared with termit-uv so a script can treat both binaries the same.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// flagExit maps a flag parse failure to an exit code. Asking for help is a successful request, not a
// usage error, so `--help` exits 0 the way it does in termit-uv.
func flagExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return exitUsage
}

func run(args []string, stdout, stderr *os.File) int {
	// On a terminal the bare binary is the menu; anywhere else it stays the usage text, so a script
	// that runs `mn` by mistake gets exit 2 and a short page, not a prompt waiting for input.
	if len(args) == 0 && termui.Interactive(os.Stdin, os.Stdout) {
		return runMenu(stdout, stderr, os.Stdin, termui.PlainColour(stdout), nil)
	}
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}

	switch args[0] {
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "invite":
		return runInvite(args[1:], stdout, stderr)
	case "policy":
		return runPolicy(args[1:], stdout, stderr)
	case "uv":
		return runUV(args[1:], stdout, stderr)
	case "sub":
		return runSub(args[1:], stdout, stderr)
	case "home":
		return runHome(args[1:], stdout, stderr)
	case "epoch":
		return runEpoch(args[1:], stdout, stderr)
	case "backup":
		return runBackup(args[1:], stdout, stderr)
	case "restore":
		return runRestore(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, version.String("termit-mn"))
		return exitOK
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	case "check":
		return runServerCheck(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	case "firewall":
		return runFirewall(args[1:], stdout, stderr)
	case "bans":
		return runBans(args[1:], stdout, stderr)
	case "guard":
		return runGuard(args[1:], stdout, stderr)
	case "admin":
		return runAdmin(args[1:], stdout, stderr)
	case "completion":
		return runCompletion(args[1:], stdout, stderr)
	case "update":
		return runUpdate(args[1:], stdout, stderr)
	case "uninstall":
		return runUninstall(args[1:], stdout, stderr)
	case "menu":
		// Flags after `menu` are the admin credential and the socket every admin action needs; they are
		// parsed there and handed to each command the menu runs.
		return runMenu(stdout, stderr, os.Stdin, termui.PlainColour(stdout), args[1:])
	default:
		fmt.Fprintf(stderr, "termit-mn: unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUsage
	}
}

// usage prints the command list. It takes a writer rather than a file so a test can read the list and
// hold the menu to it: every command here is either a menu entry or explained where it is not.
func usage(w io.Writer) {
	fmt.Fprint(w, `termit-mn — Termit management server and admin CLI

Usage:
  termit-mn <command> [flags]

Server:
  init         create config, database, master key and the first invite
  serve        run the HTTP API, subscription endpoint and scheduler
  backup       write a consistent snapshot
  restore      restore from a snapshot
  uninstall    remove the server's units and nginx vhost; --purge also removes config, database, certificates and user

Admin:
  invite       create and revoke invite codes, and the enrollment rule they meet
  uv           list, show, approve, reject, block, unblock, remove, reissue and forget nodes
  check        run health checks now (one node, or the whole mesh with --all)
  policy       read and change scheduler thresholds
  admin        rotate the admin token (the credential every admin command uses)
  completion   write a bash or zsh completion script
  update       replace the binary with the newest release; --check reports, --apply installs and restarts
  sub          rotate the subscription token of one node
  home         hand a node over to another server, or adopt a gone server's nodes
  epoch        re-key every pair credential in the mesh (the one rotation there is)
  status       show server, nodes and the check schedule

Hardening:
  firewall     the host table: status, on, off, confirm, rollback, refresh
  bans         what the guard banned, and the operator's own block list
  guard        the ban engine: status, or run the loop the unit runs


  version      print build and protocol version
  menu         the interactive menu (what the bare command does on a terminal); admin flags
               given here reach every command it runs, e.g. --token-file <path>
  help         show this help

Admin commands talk to the running server over a unix socket; they never open the
database directly.
`)
}
