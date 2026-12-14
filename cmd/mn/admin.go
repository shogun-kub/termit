package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/shogun-kub/termit/internal/mn/admin"
	"github.com/shogun-kub/termit/internal/mn/config"
)

// adminTokenEnv lets an operator avoid putting the token in a shell history; adminTokenFileEnv names a
// file to read it from, which is what a timer or a cron job needs.
const (
	adminTokenEnv     = "TERMIT_MN_ADMIN_TOKEN"
	adminTokenFileEnv = "TERMIT_MN_ADMIN_TOKEN_FILE"
)

// adminClient builds a client from the flags and the configuration. The token never has a default: an
// empty one produces a clear refusal from the server rather than an unauthenticated call.
func adminClient(configPath, socket, token, tokenFile string) (admin.Client, error) {
	resolved, err := resolveAdminToken(token, tokenFile)
	if err != nil {
		return admin.Client{}, err
	}
	if socket == "" {
		cfg, err := config.Load(configPath)
		if err != nil {
			return admin.Client{}, err
		}
		socket = cfg.AdminSocket
	}
	return admin.Client{Network: "unix", Address: socket, Token: resolved}, nil
}

// resolveAdminToken finds the credential. An explicit flag wins over the environment, and a token wins
// over the file that holds it: the thing the operator typed is what they meant, so an exported variable
// left over in a shell cannot quietly override a flag that named a different credential.
func resolveAdminToken(token, tokenFile string) (string, error) {
	value, _, err := resolveAdminTokenSource(token, tokenFile)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", fmt.Errorf("an admin token is required: pass --token, pass --token-file, set %s, or set %s",
			adminTokenEnv, adminTokenFileEnv)
	}
	return value, nil
}

// resolveAdminTokenSource is resolveAdminToken plus where the credential came from, for a caller that
// has to tell the operator what it is running on. An empty source with no error means nothing is
// configured — the menu says that as a warning, while a command has to refuse.
func resolveAdminTokenSource(token, tokenFile string) (string, string, error) {
	if token != "" && tokenFile != "" {
		return "", "", fmt.Errorf("pass --token or --token-file, not both")
	}
	if token != "" {
		return token, "--token", nil
	}
	if tokenFile != "" {
		value, err := readTokenFile(tokenFile)
		if err != nil {
			return "", "", err
		}
		return value, "--token-file " + tokenFile, nil
	}
	if value := os.Getenv(adminTokenEnv); value != "" {
		return value, adminTokenEnv, nil
	}
	if path := os.Getenv(adminTokenFileEnv); path != "" {
		value, err := readTokenFile(path)
		if err != nil {
			return "", "", err
		}
		return value, adminTokenFileEnv + "=" + path, nil
	}
	return "", "", nil
}

// runInvite dispatches `termit-mn invite …`.
func runInvite(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "termit-mn invite: one of create, list, revoke, policy is required")
		return exitUsage
	}
	switch args[0] {
	case "create":
		return runInviteCreate(args[1:], stdout, stderr)
	case "list":
		return runInviteList(args[1:], stdout, stderr)
	case "revoke":
		return runInviteRevoke(args[1:], stdout, stderr)
	case "policy":
		return runInvitePolicy(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "termit-mn invite: unknown subcommand %q\n", args[0])
		return exitUsage
	}
}

func inviteFlags(name string, stderr io.Writer) (*flag.FlagSet, *string, *string, *string, *string) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to config.yaml")
	socket := flags.String("socket", "", "admin socket path (default: from the configuration)")
	token := flags.String("token", "", "admin token (default: "+adminTokenEnv+" or "+adminTokenFileEnv+")")
	tokenFile := flags.String("token-file", "",
		"file holding the admin token; used when neither --token nor the environment supplies one")
	return flags, configPath, socket, token, tokenFile
}

func runInviteCreate(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := inviteFlags("invite create", stderr)
	uses := flags.Int("uses", 1, "how many nodes this code may register")
	note := flags.String("note", "", "why this code exists")
	expires := flags.Int("expires-hours", 0, "hours until the code expires; 0 means never")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}

	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn invite create: %v\n", err)
		return exitFailure
	}
	var result struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = client.Call(callCtx, "invite.create", map[string]any{
		"uses": *uses, "note": *note, "expires_hours": *expires,
	}, &result)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn invite create: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "invite: %s\n", result.ID)
	fmt.Fprintf(stdout, "code:   %s\n", result.Code)
	fmt.Fprintf(stdout, "uses:   %d\n", *uses)
	if *expires > 0 {
		fmt.Fprintf(stdout, "expires: %s\n", time.Now().Add(time.Duration(*expires)*time.Hour).UTC().Format(time.RFC3339))
	}
	if cfg, err := config.Load(*configPath); err == nil && cfg.Domain != "" {
		fmt.Fprint(stdout, inviteBlock(cfg.Domain, cfg.APIPrefix, result.Code, *note))
	}
	fmt.Fprintln(stdout, "the code is shown once: it is stored only as a digest")
	return exitOK
}

// inviteBlock is what the operator sends to the other person: one command with the server's URL and its
// prefix already filled in. Assembling that line by hand out of three commands was the first-day papercut
// of the whole mesh.
func inviteBlock(domain, prefix, code, note string) string {
	var b strings.Builder
	b.WriteString("\nsend this to them (the wizard asks for their own domain; these are the other two answers):\n\n")
	b.WriteString("  sh uv.sh --wizard\n")
	fmt.Fprintf(&b, "  server: https://%s%s\n", domain, prefix)
	fmt.Fprintf(&b, "  invite: %s\n", code)
	if note != "" {
		fmt.Fprintf(&b, "\nfor: %s\n", note)
	}
	return b.String()
}

func runInviteList(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := inviteFlags("invite list", stderr)
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn invite list: %v\n", err)
		return exitFailure
	}
	var invites []admin.InviteView
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "invite.list", nil, &invites); err != nil {
		fmt.Fprintf(stderr, "termit-mn invite list: %v\n", err)
		return exitFailure
	}
	if len(invites) == 0 {
		fmt.Fprintln(stdout, "no invites")
		return exitOK
	}
	out := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(out, "ID\tCREATED\tUSES\tEXPIRES\tSTATE\tNOTE")
	for _, invite := range invites {
		expires := "never"
		if invite.ExpiresAt != nil {
			expires = invite.ExpiresAt.UTC().Format("2006-01-02")
		}
		state := "usable"
		switch {
		case invite.Revoked:
			state = "revoked"
		case !invite.Usable:
			state = "spent"
		}
		fmt.Fprintf(out, "%s\t%s\t%d/%d\t%s\t%s\t%s\n", invite.ID,
			invite.CreatedAt.UTC().Format("2006-01-02"), invite.UsedCount, invite.MaxUses, expires, state, invite.Note)
	}
	_ = out.Flush()
	return exitOK
}

func runInviteRevoke(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := inviteFlags("invite revoke", stderr)
	if err := flags.Parse(flagsFirst(args, map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn invite revoke: one invite id is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn invite revoke: %v\n", err)
		return exitFailure
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "invite.revoke", map[string]string{"id": flags.Arg(0)}, nil); err != nil {
		fmt.Fprintf(stderr, "termit-mn invite revoke: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "invite %s revoked\n", flags.Arg(0))
	return exitOK
}

// runUVReissue hands a node a new agent key, for an owner who lost the old one.
func runUVReissue(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv reissue", stderr)
	if err := flags.Parse(flagsFirst(args, map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn uv reissue: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv reissue: %v\n", err)
		return exitFailure
	}
	var result struct {
		ID       string `json:"id"`
		AgentKey string `json:"agent_key"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "uv.reissue", map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv reissue: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "node:      %s\n", result.ID)
	fmt.Fprintf(stdout, "agent key: %s\n", result.AgentKey)
	fmt.Fprintln(stdout, "the key is shown once; the previous one stopped working")
	return exitOK
}

// runUVState is the operator override for one node: block it, let it back in, or remove it. Each one
// goes through the same state table the automatic checks use.
func runUVState(verb string, args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv "+verb, stderr)
	reason := flags.String("reason", "", "why, recorded with the state change")
	if err := flags.Parse(flagsFirst(args, map[string]bool{"reason": true})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "termit-mn uv %s: one node id or domain is required\n", verb)
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv %s: %v\n", verb, err)
		return exitFailure
	}
	var result struct {
		Node struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"node"`
		Changed bool `json:"changed"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args2 := map[string]string{"id": flags.Arg(0)}
	if *reason != "" {
		args2["reason"] = *reason
	}
	if err := client.Call(callCtx, "uv."+verb, args2, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv %s: %v\n", verb, err)
		return exitFailure
	}
	if !result.Changed {
		fmt.Fprintf(stdout, "node %s is already %s; nothing changed\n", result.Node.ID, result.Node.State)
		return exitOK
	}
	fmt.Fprintf(stdout, "node %s is now %s\n", result.Node.ID, result.Node.State)
	return exitOK
}

// probeDetail says what the last probe actually did: which leg answered and how fast, or which failure
// class it stopped on. A bare "failed" leaves the operator guessing between a DNS problem and a dead
// worker.
func probeDetail(ok bool, class, kind string, latencyMS int) string {
	parts := make([]string, 0, 3)
	if ok {
		parts = append(parts, "ok")
	} else {
		detail := "failed"
		if class != "" {
			detail += " (" + class + ")"
		}
		parts = append(parts, detail)
	}
	if kind != "" {
		parts = append(parts, kind)
	}
	if latencyMS > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", latencyMS))
	}
	return strings.Join(parts, ", ")
}

// runUVForget erases a removed node, which is what frees its domain for a new enrollment. With --force it
// drops this server's copy of a node another server homes, which is the repair for a domain held twice.
func runUVForget(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv forget", stderr)
	force := flags.Bool("force", false, "drop this server's copy of a node another server homes")
	if err := flags.Parse(flagsFirst(args, map[string]bool{"-force": true, "--force": true})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn uv forget: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv forget: %v\n", err)
		return exitFailure
	}
	var result struct {
		ID     string `json:"id"`
		Domain string `json:"domain"`
		Home   string `json:"home"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	callArgs := map[string]any{"id": flags.Arg(0)}
	if *force {
		callArgs["force"] = true
	}
	if err := client.Call(callCtx, "uv.forget", callArgs, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv forget: %v\n", err)
		return exitFailure
	}
	if result.Home != "" {
		fmt.Fprintf(stdout, "dropped this server's copy of %s (%s); %s homes it\n",
			result.ID, result.Domain, result.Home)
		return exitOK
	}
	fmt.Fprintf(stdout, "forgot %s (%s); the domain can be enrolled again\n", result.ID, result.Domain)
	return exitOK
}

// runUVAgentKey prints a node's current key: for an owner who lost it, without breaking the node.
func runUVAgentKey(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv agentkey", stderr)
	if err := flags.Parse(flagsFirst(args, map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn uv agentkey: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv agentkey: %v\n", err)
		return exitFailure
	}
	var result struct {
		ID       string `json:"id"`
		AgentKey string `json:"agent_key"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "uv.agentkey", map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv agentkey: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "node:      %s\n", result.ID)
	fmt.Fprintf(stdout, "agent key: %s\n", result.AgentKey)
	return exitOK
}

// runSub dispatches `termit-mn sub …`.
func runSub(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "rotate" {
		fmt.Fprintln(stderr, "termit-mn sub: the only subcommand in this build is rotate")
		return exitUsage
	}
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn sub rotate", stderr)
	domain := flags.String("domain", "", "the server's public name, for the URL")
	if err := flags.Parse(flagsFirst(args[1:], map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn sub rotate: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn sub rotate: %v\n", err)
		return exitFailure
	}
	var result struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "sub.rotate", map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn sub rotate: %v\n", err)
		return exitFailure
	}
	host := *domain
	if host == "" {
		if cfg, err := config.Load(*configPath); err == nil {
			host = cfg.Domain
		}
	}
	fmt.Fprintf(stdout, "node:         %s\n", result.ID)
	fmt.Fprintf(stdout, "subscription: https://%s/sub/%s\n", host, result.Token)
	fmt.Fprintf(stdout, "sing-box:     https://%s/sub/%s/json\n", host, result.Token)
	fmt.Fprintln(stdout, "the token is shown once: the server keeps only its digest")
	return exitOK
}

// runUV dispatches `termit-mn uv …`.
func runUV(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "termit-mn uv: one of list, show, approve, reject, reissue, agentkey, block, unblock, rm, forget is required")
		return exitUsage
	}
	switch args[0] {
	case "list":
		return runUVList(args[1:], stdout, stderr)
	case "show":
		return runUVShow(args[1:], stdout, stderr)
	case "approve", "reject":
		return runUVDecide(args[0], args[1:], stdout, stderr)
	case "reissue":
		return runUVReissue(args[1:], stdout, stderr)
	case "agentkey":
		return runUVAgentKey(args[1:], stdout, stderr)
	case "block", "unblock", "rm":
		return runUVState(args[0], args[1:], stdout, stderr)
	case "forget":
		return runUVForget(args[1:], stdout, stderr)
	case "check":
		return runCheck(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "termit-mn uv: unknown subcommand %q\n", args[0])
		return exitUsage
	}
}

func uvFlags(name string, stderr io.Writer) (*flag.FlagSet, *string, *string, *string, *string) {
	return inviteFlags(name, stderr)
}

func runUVList(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv list", stderr)
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv list: %v\n", err)
		return exitFailure
	}
	var nodes []admin.NodeView
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "uv.list", nil, &nodes); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv list: %v\n", err)
		return exitFailure
	}
	if len(nodes) == 0 {
		fmt.Fprintln(stdout, "no nodes")
		return exitOK
	}
	out := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(out, "ID\tDOMAIN\tSTATE\tCREATED\tLAST SEEN\tAGENT")
	for _, node := range nodes {
		lastSeen := "never"
		if node.LastSeenAt != nil {
			lastSeen = node.LastSeenAt.UTC().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\n", node.ID, node.Domain, node.State,
			node.CreatedAt.UTC().Format("2006-01-02"), lastSeen, node.AgentVersion)
	}
	_ = out.Flush()
	return exitOK
}

func runUVShow(args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv show", stderr)
	if err := flags.Parse(flagsFirst(args, map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn uv show: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv show: %v\n", err)
		return exitFailure
	}
	var result struct {
		Node   admin.NodeView `json:"node"`
		Events []struct {
			At        time.Time `json:"at"`
			FromState string    `json:"from_state"`
			ToState   string    `json:"to_state"`
			Reason    string    `json:"reason"`
			Actor     string    `json:"actor"`
		} `json:"events"`
		Check *struct {
			At         time.Time `json:"at"`
			OK         bool      `json:"ok"`
			ErrorClass string    `json:"error_class"`
		} `json:"check"`
		SelfCheck *struct {
			At         time.Time `json:"at"`
			OK         bool      `json:"ok"`
			ErrorClass string    `json:"error_class"`
		} `json:"self_check"`
		Checks []struct {
			At         time.Time `json:"at"`
			Kind       string    `json:"kind"`
			OK         bool      `json:"ok"`
			LatencyMS  int       `json:"latency_ms"`
			ErrorClass string    `json:"error_class"`
		} `json:"checks"`
		Transports      []string `json:"transports"`
		ProbedTransport string   `json:"probed_transport"`
		ProbedVantage   string   `json:"probed_vantage"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Call(callCtx, "uv.show", map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv show: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "id:      %s\n", result.Node.ID)
	fmt.Fprintf(stdout, "domain:  %s\n", result.Node.Domain)
	fmt.Fprintf(stdout, "state:   %s\n", result.Node.State)
	if result.Node.StateReason != "" {
		fmt.Fprintf(stdout, "reason:  %s\n", result.Node.StateReason)
	}
	fmt.Fprintf(stdout, "created: %s\n", result.Node.CreatedAt.UTC().Format(time.RFC3339))
	if result.Node.ApprovedAt != nil {
		fmt.Fprintf(stdout, "approved: %s\n", result.Node.ApprovedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(stdout, "ip:      %s\n", result.Node.LastRequestIP)
	fmt.Fprintf(stdout, "agent:   %s\n", result.Node.AgentVersion)
	if result.Node.Traffic != nil && result.Node.Traffic.Cap > 0 {
		fmt.Fprintf(stdout, "traffic: %s\n", trafficLine(*result.Node.Traffic))
	}
	fmt.Fprintf(stdout, "epoch:   %d\n", result.Node.CredentialEpoch)
	if result.Node.HomeMN != "" {
		// A replica answers with this row but does not own it: which server does, and how many handoffs or
		// adoptions got it there, is the first thing to check when a node behaves like somebody else's.
		fmt.Fprintf(stdout, "home:    %s (term %d)\n", result.Node.HomeMN, result.Node.HomeTerm)
	}
	fmt.Fprintf(stdout, "failed cycles: %d\n", result.Node.FailedCycles)
	if line := egressLine(result.Node); line != "" {
		fmt.Fprintf(stdout, "egress:  %s\n", line)
	}
	if len(result.Transports) > 1 {
		parts := make([]string, 0, len(result.Transports))
		for _, kind := range result.Transports {
			if kind == result.ProbedTransport {
				parts = append(parts, kind+" (probed)")
				continue
			}
			parts = append(parts, kind+" (not probed)")
		}
		fmt.Fprintf(stdout, "transports: %s\n", strings.Join(parts, ", "))
	}
	if result.Check != nil {
		state := "failed (" + result.Check.ErrorClass + ")"
		if result.Check.OK {
			state = "ok"
		}
		if result.ProbedVantage != "" {
			// The verdict came from another network: worth saying, because this server could not reach
			// the node and an operator reading "ok" would otherwise assume it did.
			state += " via " + result.ProbedVantage
		}
		fmt.Fprintf(stdout, "last probe: %s %s\n", result.Check.At.UTC().Format(time.RFC3339), state)
	}
	if result.SelfCheck != nil {
		state := "failed (" + result.SelfCheck.ErrorClass + ")"
		if result.SelfCheck.OK {
			state = "ok"
		}
		fmt.Fprintf(stdout, "last self-check: %s %s\n", result.SelfCheck.At.UTC().Format(time.RFC3339), state)
	}
	if len(result.Checks) > 0 {
		last := result.Checks[0]
		for _, check := range result.Checks[1:] {
			if check.At.After(last.At) {
				last = check
			}
		}
		fmt.Fprintf(stdout, "probe detail: %s %s\n", last.At.UTC().Format(time.RFC3339),
			probeDetail(last.OK, last.ErrorClass, last.Kind, last.LatencyMS))
	}
	if result.Node.NextCheckAt != nil {
		fmt.Fprintf(stdout, "next check:   %s (in %s)\n", result.Node.NextCheckAt.UTC().Format(time.RFC3339),
			time.Until(*result.Node.NextCheckAt).Round(time.Minute))
	}
	if result.Node.HasSubToken {
		fmt.Fprintln(stdout, "subscription: a token is set; `termit-mn sub rotate <node>` issues a new link "+
			"(the server keeps only its digest)")
	}
	if len(result.Events) > 0 {
		fmt.Fprintln(stdout, "events:")
		for _, event := range result.Events {
			fmt.Fprintf(stdout, "  %s  %s -> %s  %s (%s)\n", event.At.UTC().Format("2006-01-02 15:04"),
				event.FromState, event.ToState, event.Reason, event.Actor)
		}
	}
	if len(result.Checks) > 0 {
		// Both kinds in one series: a probe that fails while the node's own self-check passes is a
		// path problem, and the two rows next to each other are what says so.
		fmt.Fprintln(stdout, "checks (newest first):")
		for _, check := range result.Checks {
			verdict := "ok"
			if !check.OK {
				verdict = "failed"
				if check.ErrorClass != "" {
					verdict += " (" + check.ErrorClass + ")"
				}
			}
			latency := ""
			if check.LatencyMS > 0 {
				latency = fmt.Sprintf("  %dms", check.LatencyMS)
			}
			fmt.Fprintf(stdout, "  %s  %-5s  %s%s\n",
				check.At.UTC().Format("2006-01-02 15:04"), check.Kind, verdict, latency)
		}
	}
	return exitOK
}

func runUVDecide(decision string, args []string, stdout, stderr io.Writer) int {
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv "+decision, stderr)
	if err := flags.Parse(flagsFirst(args, map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "termit-mn uv %s: one node id or domain is required\n", decision)
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv %s: %v\n", decision, err)
		return exitFailure
	}
	var result struct {
		Changed bool `json:"changed"`
		Node    struct {
			ID     string `json:"id"`
			Domain string `json:"domain"`
			State  string `json:"state"`
		} `json:"node"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	op := "uv." + decision
	if err := client.Call(callCtx, op, map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv %s: %v\n", decision, err)
		return exitFailure
	}
	if !result.Changed {
		fmt.Fprintf(stdout, "%s is already %s\n", result.Node.Domain, result.Node.State)
		return exitOK
	}
	fmt.Fprintf(stdout, "%s: %s -> %s\n", result.Node.Domain, decision, result.Node.State)
	return exitOK
}

// runCheck is `termit-mn uv check now <node>`: one cycle, synchronously, with the scheduler's own error text.
func runCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "now" {
		fmt.Fprintln(stderr, "termit-mn uv check: the only subcommand in this build is now")
		return exitUsage
	}
	flags, configPath, socket, token, tokenFile := uvFlags("termit-mn uv check now", stderr)
	if err := flags.Parse(flagsFirst(args[1:], map[string]bool{})); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "termit-mn uv check now: one node id or domain is required")
		return exitUsage
	}
	client, err := adminClient(*configPath, *socket, *token, *tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "termit-mn uv check now: %v\n", err)
		return exitFailure
	}
	var result struct {
		Node     map[string]any `json:"node"`
		Event    string         `json:"event"`
		State    string         `json:"state"`
		Changed  bool           `json:"changed"`
		Reason   string         `json:"reason"`
		Attempts int            `json:"attempts"`
		Class    string         `json:"class"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := client.Call(callCtx, "check.now", map[string]string{"id": flags.Arg(0)}, &result); err != nil {
		fmt.Fprintf(stderr, "termit-mn uv check now: %v\n", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "event:    %s\n", result.Event)
	fmt.Fprintf(stdout, "attempts: %d\n", result.Attempts)
	fmt.Fprintf(stdout, "class:    %s\n", result.Class)
	fmt.Fprintf(stdout, "state:    %s (changed: %v)\n", result.State, result.Changed)
	fmt.Fprintf(stdout, "reason:   %s\n", result.Reason)
	return exitOK
}

// trafficLine is the node's own budget as it last reported it: what is spent, what the cap is, and
// whether it is out of rotation until the period turns over.
func trafficLine(t admin.TrafficView) string {
	line := fmt.Sprintf("%s of %s used", humanBytes(int64(t.Used)), humanBytes(int64(t.Cap)))
	if t.MeshCap > 0 && t.MeshCap != t.Cap {
		line += fmt.Sprintf(", mesh %s of %s", humanBytes(int64(t.MeshUsed)), humanBytes(int64(t.MeshCap)))
	}
	if t.Limited {
		line += " — limited"
		if t.Scope != "" {
			line += " (" + t.Scope + ")"
		}
		if t.PeriodEnd != nil {
			line += ", back " + t.PeriodEnd.UTC().Format("2006-01-02")
		}
	}
	return line
}

// egressLine says where the node's traffic actually leaves from, and flags a node whose measurement
// disagrees with what it was told to do. An unmeasured node prints nothing: "unknown" is not "direct".
func egressLine(node admin.NodeView) string {
	if node.Egress == "" {
		return ""
	}
	line := node.Egress
	if node.EgressIP != "" {
		line += " via " + node.EgressIP
	}
	if node.EgressAt != nil {
		line += " (measured " + node.EgressAt.UTC().Format(time.RFC3339) + ")"
	}
	if node.EgressWant != "" && node.EgressWant != node.Egress {
		line += ", but the node is configured for " + node.EgressWant
	}
	return line
}
