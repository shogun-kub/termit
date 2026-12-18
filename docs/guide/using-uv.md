# Using a node (termit-uv)

[English](using-uv.md) · [Русский](ru/using-uv.md)

Everything that happens on the machine you own: install it, join the mesh, connect a phone, and the
commands you will actually type. If you have not read [how Termit works](overview.md), start there —
one page, and it explains what a node and the server are.

You need: a Debian 13 box, root access, a DNS name pointing at it, ports 80 and 443 free, and an
invite code from whoever runs the management server ([running the server](using-mn.md)).

If the management server already runs on this same machine, `termit-uv init` detects it, moves it
behind nginx on a loopback port under its own DNS name and gives the node the other decoy archetype;
the box then needs 2 vCPU, 2 GB RAM and 10 GB disk and loses both roles when it fails. Either install
order works: a server installed after a node puts itself behind the node's nginx and takes the other
decoy archetype unless `--decoy-template` names one. See [A management server and a node on one
address](../OPERATIONS.md).

If you would rather pick from a list than remember flags, run `termit-uv` with no arguments on the node: that
is [the interactive menu](menu.md), and every entry prints the command it runs.

## Before you touch the box

1. **Point DNS at it.** Create an `A` (and `AAAA` if you have IPv6) record for `node1.example.com`.
   Certificate issuance and enrollment both depend on it, and enrollment compares the record with the
   address your request came from — so do this first, then wait for the record to resolve.
2. **Free the ports.** A fresh Debian has nothing on 80/443; a box that already serves a site must be
   emptied of it first. `ss -lntp | grep -E ':(80|443) '` tells you.
3. **Know what WARP does.** WARP is on by default: proxied traffic leaves through Cloudflare's
   network. If you would rather egress from your own address, install with `--no-warp`. Nothing else
   in the guide changes.

## Install

Download the installer, then run it — never pipe a URL into a shell. `wget` is not guaranteed: Debian's
minimal and netinst images ship neither it nor `curl`, so install one first (`apt-get update &&
apt-get install -y wget`). `curl -fsSLO <same URL>` works too:

```bash
apt-get update && apt-get install -y wget   # only when the image has neither

wget -q https://github.com/shogun-kub/termit/releases/latest/download/uv.sh

sh uv.sh \
  --domain node1.example.com --email you@example.com \
  --mn https://mn.example.com/6rfjdqfn5nno --invite ABCD-EFGH-IJKL
```

Without `--version` the script installs the newest published release; `--version vX.Y.Z` pins the
one you name, and a `v<version>p<n>` build is how a tester installs a pre-release. `vX.Y.Z` is a
release tag — `v0.8.2`, for example.

`--mn` must be the URL the server printed at `termit-mn init`, **including the API prefix**:
`https://mn.example.com/6rfjdqfn5nno`, not the bare host. The prefix is where the API lives, and a node
given only the host reaches nothing — it will say so rather than reporting a bad invite.

The script downloads the release archive for your architecture, verifies it against `SHA256SUMS`, unpacks
it, installs `termit-uv`, runs `termit-uv init` (which does the actual work) and then `termit-uv enroll`
with your invite. A release is one archive per architecture; unpack it and run `./uv.sh` from the
directory it made, and the script installs from that tree without downloading anything. `--mn`
reaches both: `init --mn` writes it to the configuration as `mn.url`, which is what the agent reads on
every sync, and `enroll` uses it for the registration itself. Running `termit-uv enroll --mn URL`
yourself later also records the URL when the configuration has none.

`--wizard` replaces the flags with questions: the script installs the binary and hands the terminal to `termit-uv wizard`, which asks for the domain, the email, the server, the invite and the rest.

Useful variations:

| Goal | Flag |
|---|---|
| install and converge, join later | `--no-enroll` |
| let it ask instead of passing flags | `--wizard` — installs the binary, then runs `termit-uv wizard` |
| see what would happen, change nothing | `--dry-run` |
| a mirror or a local directory instead of GitHub | `--base-url https://mirror.example.com/termit` |
| verify against a digest you have | `--sha256 <hex>` (the binary; `--checksum-file SHA256SUMS` covers the archive) |
| your own build, not a release | install the binary yourself and run `termit-uv init` |
| opt out of WARP | `--no-warp`, later `termit-uv warp mode off` |
| change how WARP carries traffic | `termit-uv init --warp-transport wireguard` (inside the core, TCP and UDP), `usque` (the MASQUE sidecar, TCP and UDP, for a box whose `warp-cli` cannot carry UDP) or `proxy` (the `warp-cli` sidecar, TCP only) |
| choose which family leaves through WARP | `termit-uv init --warp-family ipv4` (the default; destinations of the other family are refused) or `ipv6` — the core's own WireGuard transport only; on the MASQUE sidecar a non-default family is refused |

The script refuses to install bytes it cannot verify. If it stops, the message names the file and the
expected digest.

### Without the script

Two commands, and the same result:

```bash
install -m 0755 termit-uv /usr/bin/termit-uv
termit-uv init --domain node1.example.com --email you@example.com
```

## What `termit-uv init` does

Each step is idempotent: a step whose effect is already there does nothing, so re-running is the way to
repair a partial install. With the QUIC transport enabled two more appear — `hysteria-binary` and
`hysteria-config` — and without it `hysteria-off`, which does nothing on a node that never had it. The
MASQUE transport (`--warp-transport usque`) adds `usque-binary` and `usque-register` the same way, and
`usque-off` removes it from a node that no longer uses it. The sidecar is pinned to usque 5.0.0: `init`
checks the installed binary's SHA-256, and `start` restarts both usque units when the binary or unit
changes, so a node on an older pin takes the new one.

| Step | What it does |
|---|---|
| `preflight` | checks root, Debian version, systemd, architecture, clock, free ports, DNS, the ACME directory, `/dev/net/tun`, disk, memory and `apt`, plus the combined-host size and leftover-table checks when a management server is present — one line per check, with a hint when something is off |
| `user` | creates the unprivileged `termit` user |
| `dirs` | `/etc/termit/uv`, `/var/lib/termit/uv`, `/var/www/termit` |
| `packages` | installs `nginx`, `ca-certificates`, `curl` |
| `colocation` | moves an installed management server behind nginx on loopback before this node takes `:80/:443`; does nothing on a node-only host |
| `warp` | registers the node's WARP identity for the tunnel; with `--warp-transport proxy` it installs and connects `cloudflare-warp` instead; skipped when WARP is off |
| `xray-binary` | downloads the pinned proxy core, verifies its SHA-256, installs it |
| `identity` | generates the node's UUID, request path and decoy seed — **once, never again** |
| `decoy` | generates the decoy site |
| `xray-config` | writes the core configuration and validates it with `xray -test` |
| `web` | writes the nginx vhost and validates it with `nginx -t` |
| `units` | writes and enables the systemd units and the renewal timer |
| `certificate` | gets the free certificate from Let's Encrypt by answering its check on port 80 |
| `start` | starts the core, nginx and the agent, and verifies they stay up |
| `warp-egress` | fetches the Cloudflare trace through the node's own tunnel and says where it came out; a warning, never a failure |

On success it prints a summary and the identity fingerprint. A failure names the step and the command
that failed; `--only <step>` re-runs just that one.

## Join the mesh

```bash
termit-uv enroll --invite ABCD-EFGH-IJKL                  # --mn URL if the config does not have it
termit-uv status                                          # enrolled? peers? certificate?
```

`termit-uv enroll` stores an agent key and a subscription token in the state file (`0600`, shown once) and
runs the first sync. If the server is in `invite+approval` mode the node stays `pending` until the
operator approves it — that is normal, not an error:

```bash
termit-mn uv approve node1.example.com        # on the management server
```

## Connect a phone or laptop

There are two different things, and it matters which one you use:

| | Subscription | A local device |
|---|---|---|
| What it contains | this node **plus every healthy peer** | only this node |
| Where it lives | on the management server | only on this node |
| How you get it | `termit-uv status` prints the URL | `termit-uv device add --label phone` prints a `vless://` URI |
| Use it for | your own client, when you want the whole mesh | a device that should use one node, or a client that does not support subscriptions |

Both are also on the owner's private page (`termit-uv options`): it lists the node's own device, the local
devices and the mesh, and it re-renders itself when a device is added or removed and on every sync — the
agent's daily cycle included, so a peer that joins or leaves the mesh reaches the page without a command.
Every link it shows carries both dialects of the fragmentation switch — Happ's `fragment=…` and
`sb.tls.fragment=1`/`sb.tls.record_fragment=1`, which `podkop-engine` and the patched sing-box builds read
from the URI — so the same link works in either client without being edited by hand.

That is not universal: **Throne** and the NekoRay family it comes from parse neither, because they keep
TLS fragmentation in their own settings — in Throne for Android it is *Edit profile → “TLS Client Hello
fragment”* (a tri-state, default “Keep default”, beside “TLS record fragment”), or, once for everything,
*Settings → Presets → “TLS Client Hello fragment”* with its implementation and size; on the desktop build
the same three live in the profile under “TLS Camouflage Settings”. The JSON form of the subscription
carries it as `"fragment": true` and `"record_fragment": true`, so a client that imports the profile
instead of the link gets it without a click.

Each row also opens a QR code under the copy button: point the phone's camera at it and the client imports
the link, which is the one gesture a phone has and the reason the page exists. The code is drawn by the
node itself — the page references no external host — and it is the same secret as the text, so a
screenshot of it is as much of a leak as a copied link.

The page also answers "what does this node do" without a second command: the header carries its egress
(`egress: all via wireguard`, `off (direct)`, …), and a link from the second transport is marked
`(QUIC)` with the note that it is the one to pick for voice and video — that is the transport a call
uses, and the page is where an owner is when they need to know it.

```bash
termit-uv status
# subscribe:  https://mn.example.com/sub/AbCdEf...
```

Paste that URL into the client's "subscription URL" field. The core must read the profile: a core on Xray
reads XHTTP — Happ, v2rayNG, v2rayN, NekoRay, or `podkop-engine` on OpenWrt. Stock sing-box has no XHTTP:
unpatched it falls back to plain VLESS, the node answers `400`, and the client reports `unknown version:
72` (`72` is `H`, the first byte of `HTTP/1.1`). Such a client needs the second rendering, and the node
serves it only when asked:

```bash
termit-uv init --profile-ws     # serve the profile over WebSocket too; --no-profile-ws takes it away
```

The node then reports both renderings at its next sync, and the subscription carries a second link marked
`(WS)`: the same node, the same credential and the same certificate over WebSocket, on a path of its own.
Paste that one into a sing-box client. It is off by default because it costs a second inbound and a
second nginx location, and because the core itself says its WebSocket transport is deprecated — enable it
for the client that needs it, not for every node. For sing-box builds patched with XHTTP, or a client
that wants rules, add `/json`: the same peer list as a profile with a selector, a `direct` outbound and
private ranges kept direct.

The client fetches the list again on its own schedule; when a peer comes or goes, one refresh is all
it takes. The URL is a secret: it carries your credentials. If it leaks, rotate it on the server
(`termit-mn sub rotate node1.example.com --domain mn.example.com`) and the old one stops working.

## A second transport over QUIC (optional)

The node can serve its certificate on UDP/443 too, with Hysteria2 — a protocol built for lossy mobile
networks. Voice calls and video feel the difference first; ordinary browsing does not need it, and nothing
is installed until you ask.

```bash
termit-uv init --hysteria      # install and serve it; the menu has Network → QUIC transport
```

The flag writes the block the transport needs (`hysteria: {}`) and adds `443` to
`security.firewall.udp_ports`: a UDP port that is not in that list falls into the core's scan counter, and
the guard would ban the owner's own QUIC traffic. An already-applied table is not touched by `init` — the
firewall is applied only by `firewall on` — so re-apply it to publish the port:

```bash
termit-uv firewall on && termit-uv firewall confirm
```

`init` then installs the pinned binary, writes `/etc/termit/uv/hysteria.yaml`, and starts
`termit-hysteria` as its own unprivileged user. It ends with a sync, because what a node serves reaches the
server in a sync request and nowhere else. From that point:

- `termit-uv uri`, `termit-uv device add` and `termit-uv device list` print the `hy2://` link beside the
  `vless://` one, labelled `(QUIC)`, and so does the page from `termit-uv options`;
- the subscription from your server carries the same second link, and the sing-box profile gets a
  `hysteria2` outbound;
- the transport is announced by the sync `init` ends with; `termit-uv sync` does the same by hand, and
  nothing on the server needs configuring.

What it costs: about 50 MB of memory, and its unit caps it at 256 MB; 4–9 % of one core per 100 Mbit/s
carried. The pinned release is Hysteria 2.14.1. The sniffing advisory GO-2026-5288 affected
`hysteria/extras/v2` up to 2.8.2; upstream fixed it in 2.8.2, the Go record was corrected on 2026-12-16,
and this node never enables sniffing. The 256 MB cap and `Restart=always` still stand, so a memory
blow-up in the transport cannot take the TLS profile or anything else on the node with it.

To turn it off, run `termit-uv init --no-hysteria`: the unit is stopped,
disabled and removed with its configuration and the pinned binary, the port closes, and the next sync
drops the second link from the subscription.

## Day to day

```bash
termit-uv status               # identity, certificate, peers, last sync, WARP state
termit-uv doctor               # host, node and tunnel checks in three groups, with a hint per failing check
termit-uv doctor --json        # the same, machine-readable
termit-uv net                  # sample the TCP counters: is the node dropping, or the path?
termit-uv sync                 # reconcile the core with the server's peer set now
termit-uv sync --check         # exit 4 if the node drifted from the server's set, change nothing
termit-uv agent --once         # one full cycle in the foreground, for a drill
termit-uv unblock              # ask the server to re-verify this node and lift a block
```

`termit-uv status`, so you know what you are looking at:

```
domain:       node1.example.com
installed:    2026-11-09T18:20:01Z
identity:     a10ceae7
proxy path:   e9438a65
decoy:        portal (seed 5927413a)
local users:  2 (phone, laptop)
core:         xray 26.11.9 at /usr/lib/termit/bin/xray
certificate:  expires 2027-02-08T12:06:44Z (in 89 days)
management:   enrolled 2026-11-10T06:16:10Z
subscribe:    https://mn.example.com/sub/AbCdEf...
peers:        2 (node2.example.com, node3.example.com)
options:      https://node1.example.com/915aa2413e4a124bfed884ca5029c967/
server:       vX.Y.Z
support:      meets the server's minimum vX.Y.Z
last sync:    ok 2026-11-10T14:51:11Z
next sync:    2026-11-11T14:55:13Z
warp:         on (via 104.28.1.1 (AMS))
self-check:   ok 2026-11-10T11:17:04Z
```

`support:` on that screen is the oldest node build the server supports, `min_agent_version` in its
configuration: a node below it says so here, `termit-uv doctor` warns, and nothing stops working on
that account — the fix is `termit-uv upgrade`.

The agent syncs at the server-given time plus a small per-node jitter, checks itself (the node's own
view of the internet), applies the peer set and goes back to sleep. Between those cycles it wakes on the
interval the server gives it — fifteen minutes by default, `mesh_poll` in the server's configuration —
and reads the server's `healthz`, which carries a digest of the mesh: when the mesh has changed (a node
joined, left, was blocked or moved) it syncs at once, so a new node appears everywhere within one
interval. You do not need a timer of your own; the systemd units are installed by `termit-uv init`.

## A byte budget

A monthly plan ends a node the day its bytes run out, usually without warning. Termit can stop proxying
before that: it counts what crosses the node's interface, keeps a reserve under the cap, and serves again
when the period turns over.

The count is the node's interface traffic in the direction you choose — egress by default — so SSH,
ACME, the decoy and the sync are inside it. That is what a provider bills, and it is why the reserve
exists.

```yaml
# /etc/termit/uv/config.yaml
traffic:
  cap: 900GiB          # what the plan allows
  mesh_cap: 600GiB     # the part of it the mesh may pull; at least half of cap
  reserve: 5GiB        # kept free under cap; a tenth of cap when the cap is small
  period_start: 1      # the day of the month the plan renews, 1 to 28
  direction: egress    # egress, ingress or both
  interface: eth0      # default: the interface that holds the default route
```

Only `cap` is required. `mesh_cap` defaults to the whole cap, `reserve` to five gibibytes or a tenth of a
smaller cap, `period_start` to the first of the month, `direction` to `egress`, and the interface to the one
holding the default route. Sizes accept `KiB`, `MiB`, `GiB`, `TiB` and plain bytes.

The agent reads the file at startup, so restart it; the first sample then asks the core for the
counters the mesh share needs. `status` gains one line, and this one comes from a node with a 3 GiB
cap:

```bash
systemctl restart termit-uv-agent
termit-uv status
```

```
traffic:      5.3 MiB of 3 GiB used (256 MiB kept free), ends 2027-01-01; mesh 0 B of 2 GiB
```

Two caps, two different things:

| Reached | Stops | Keeps serving |
|---|---|---|
| `mesh_cap` | the mesh's clients — the credentials other nodes hand to their users | your own devices (`termit-uv device add`) and the server's probe |
| `cap` − `reserve` | every proxied client, your own devices included | the server's probe, so the node stays checked and still reports |

The same node with a deliberately tiny cap, which is how the acceptance test reaches the limit in a
minute:

```
traffic:      cap reached: 1.2 MiB of 400 KiB; proxying is off until 2027-01-01
```

Nothing is throttled. A client of a capped node is removed from the core, so its next connection fails at
once instead of crawling. The node stays limited until the period turns over, or until you raise the cap
above what has been used and restart the agent. The server learns the verdict at the node's next sync and
drops the node from every peer set and every subscription, so the mesh stops offering a link that answers
nothing.

`termit-uv status --json` carries the same numbers under `traffic` — `cap`, `mesh_cap`, `reserve`, `used`,
`mesh_used`, `direction`, `interface`, `period_start`, `period_end`, `limited` — for a dashboard that
should alert before the plan ends rather than after.

The budget is not per-user accounting and not billing: the mesh cap measures the bytes of the credentials
the node hands out, and the full cap measures the interface. One consequence is worth knowing: a cap
stops proxying, not SSH. A plan that SSH and the daily sync would spend on their own runs out whatever
the cap says.

## Command reference

| Command | What it does | Main flags |
|---|---|---|
| `termit-uv init` | install or converge this node | `--domain`, `--email`, `--locale ru\|en`, `--happ-fragment VALUE`, `--no-warp`, `--warp MODE`, `--warp-selected LIST`, `--dry-run`, `--only`, `--skip`, `--acme-ca`, `--xray-version`, `--xray-download-base`, `--warp-transport wireguard\|usque\|proxy`, `--warp-family ipv4\|ipv6`, `--harden`, `--decoy-template`, `--acme-skip-tls-verify`, `--relocate`, `--agent-key-file` |
| `termit-uv doctor` | diagnose the host, the node and the tunnel in three groups, and close with one verdict; changes nothing | `--json` |
| `termit-uv net` | tell a lossy path from a broken node, by sampling the TCP counters | `--seconds 60`, `--json` |
| `termit-uv status` | identity, certificate, peers, the server's build, sync, WARP | `--json` |
| `termit-uv enroll` | register with the server | `--invite`, `--mn`, `--force`, `--no-sync` |
| `termit-uv sync` | reconcile peers now | `--check`, `--dry-run`, `-v` (print the peer set) |
| `termit-uv agent` | run the daily loop in the foreground | `--once` |
| `termit-uv device` | local devices on this node | `list`, `add --label NAME [--uuid ...]`, `remove NAME` |
| `termit-uv uri` | print a `vless://` URI for this node | `--label` |
| `termit-uv options` | render the private page of client links and print its address | `--rotate`, `--quiet` |
| `termit-uv wizard` | walk through a first installation, remembering the answers; asks for the language first | `--fresh` |
| `termit-uv warp` / `termit-uv warp status` | report egress | `--json` |
| `termit-uv warp mode` | change egress | `off`, `all`, `selected --selected a.example,b.example` |
| `termit-uv warp rotate` | register a new WARP device | |
| `termit-uv unblock` | ask the server to re-verify and unblock | `--domain`, `--vless-url`, `--no-sync` |
| `termit-uv upgrade` | replace this node's binary with a published release, converge and sync | `--to vX.Y.Z` (default: the server's version), `--check`, `--release-base URL` |
| `termit-uv migrate` | move this node to its new domain | `--relocate`, `--domain`, `--no-sync` |
| `termit-uv agentkey` | show this node's credential identity, or install the key a new home issued after `home handoff` | `--install FILE` |
| `termit-uv menu` | the interactive menu, which the bare command opens on a terminal | `--config` |
| `termit-uv warp-relay` | the loopback relay in front of the MASQUE sidecar; its unit runs it | |
| `termit-uv renew-cert` | renew the certificate now | `--force` (reissue even if not due) |
| `termit-uv renew-site` | regenerate the decoy site | `--template product\|portal`, `--seed`, `--dry-run` |
| `termit-uv uninstall` | remove what Termit created | `--purge` (also config, state, certificates, user), `--dry-run` |
| `termit-uv firewall` | the host firewall: `status`, `on`, `off`, `confirm`, `rollback`, `refresh`, `restore` | `--ssh-from`, `--default-deny`, `--dry-run` |
| `termit-uv bans` | what the ban engine decided: `list`, `offenders`, `block IP`, `unban IP`, `unblock IP` | |
| `termit-uv guard` | the ban engine: `status`, `run --once` | |
| `termit-uv completion` | write a shell completion script | `bash`, `zsh` |
| `termit-uv version` | build and protocol version | |

Commands that read the configuration accept `--config <path>`, and most take `-v`/`--verbose`. The hardening
half — `firewall`, `bans` and `guard` — stays off until you ask: [Hardening a node](hardening.md) is their
page.

**Tab completion.** `termit-uv completion bash > ~/.local/share/bash-completion/completions/termit-uv`
completes the commands, their subcommands and every flag the command in front of you takes; zsh takes
`termit-uv completion zsh > "${fpath[1]}/_termit-uv"`, and either shell can source the script from its
start-up file instead.

## Recipes

**Move the node to a new domain.** Add the new DNS record, then on the node:

```bash
termit-uv init --domain node2.example.com --relocate --agent-key-file /root/agent.key
termit-uv migrate --relocate --domain node2.example.com
```

`termit-uv init --relocate` keeps the agent key (it is the node's identity to the server), mints a fresh
identity for the new name and does not enroll; `termit-uv migrate --relocate` asks the server to verify the
new address and swap the record. Peers pick the change up on their next sync.

**Rebuild a box that died.** On the server, `termit-mn uv agentkey node1.example.com` prints the agent key
(the node is not disturbed). On the new box:

```bash
termit-uv init --domain node1.example.com --agent-key-file /root/agent.key --relocate
termit-uv migrate --relocate
```

**Replace the decoy site.**

```bash
termit-uv renew-site --template product        # product or portal
```

**Change egress.**

```bash
termit-uv warp mode off                        # direct from your own address
termit-uv warp mode all                        # back to WARP (default)
termit-uv warp mode selected --selected example.com,api.example.org
```

**Uninstall.** `termit-uv uninstall` removes the units, the core and the nginx vhost, and stops services;
`--purge` also removes the configuration, state, certificates and the `termit` user. Packages it
installed are left alone, and no other nginx site is touched. On a combined host the server's
`termit-mn.conf` and certificates stay, and the stock nginx vhost returns only when no Termit vhost
remains. The server keeps the record until `termit-mn uv rm` — tell the operator, or peers will list a
node that no longer exists until checks fail.

## Where things live

| Path | Contents |
|---|---|
| `/etc/termit/uv/config.yaml` | your configuration — the only file you edit |
| `/var/lib/termit/uv/state.json` | identity, secrets, subscription token (`0600`) |
| `/var/lib/termit/uv/` | journal of install runs |
| `/usr/lib/termit/bin/xray` | the proxy core |
| `/var/www/termit/` | the decoy site and the ACME challenge directory |
| `/etc/nginx/sites-enabled/termit.conf` | the generated vhost, a link to `sites-available/termit.conf` |

Units: `termit-xray.service`, `termit-uv-agent.service`, `termit-uv-renew.timer` (certificate) and
`termit-uv-renew.service`. `systemctl status termit-uv-agent` and `journalctl -u termit-uv-agent`
answer most questions.

Next: [Running the server](using-mn.md) · [When something goes wrong](troubleshooting.md)
