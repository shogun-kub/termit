What each release changed, written for the people who run Termit. Newest first;
`0.1.1` was prepared but never released — its work is part of `0.2.0`. The GitHub release for a version
carries every section back to the last release: the versions in between were handed out only as
pre-releases, and whoever installs the release skipped them.

## 0.8.2 — 2026-12-18

### Added

- **The management server and a node can share one machine and one address.** Two DNS names point at
  one box: nginx remains the only listener on `:80` and `:443` and routes by SNI/`Host`; the server
  listens on plain HTTP on loopback (`127.0.0.1:9443` by default) behind its own `termit-mn.conf`
  vhost, and the node keeps `termit.conf`. Each role keeps its own certificate, ACME account, webroot
  and renewal schedule, with the shared `:80` listener serving separate challenge webroots. A fresh
  combined install picks the other decoy archetype for the second role unless the operator names one.
  Both install orders work: the second installer detects the existing role, moves a standalone server
  behind nginx and converges. The box needs 2 vCPU, 2 GB RAM and 10 GB disk, and its failure or a block
  loses both roles; larger meshes keep a separate server or replica.

- **`termit-mn uninstall [--purge] [--dry-run]`.** Removes the server's units, `termit-mn.conf`
  vhost and any old `inet termit_mn` firewall table, leaving a co-located node serving. Without
  `--purge` the configuration, database, certificates, ACME webroot and service user stay; `--purge`
  removes them as well. The menu, completion and `--help` include it.

### Changed

- **A node syncs immediately after `termit-uv upgrade`.** The new binary converges and then runs a
  sync, so its agent version reaches the server without waiting for the next cycle. A failed sync is
  a warning, and the upgraded node keeps serving.

- **The MASQUE sidecar moves to usque 5.0.0.** Linux archives are pinned by SHA-256, `init` now checks
  the installed binary's digest, and the start step restarts both usque units when the binary or unit
  changes, so a node on an older pin actually moves. The transport-switch test covers `wireguard`,
  `proxy` and `usque` as fallbacks for one another.

- **Dependency refresh.** Go 1.27.5 is required to build (security and bug fixes in `net/http`,
  `encoding/json`, `mime` and the toolchain). Hysteria moves to 2.14.1 (binary and `core/v2` module),
  `golang.org/x/crypto` to 0.62.0 and `modernc.org/sqlite` to 1.64.0; the controlled tidy brings
  `x/net` 0.65.0, `x/sys` 0.51.0, `x/text` 0.45.0 and `x/exp` with it. Xray stays at 26.11.9, and the
  Cloudflare WARP package still comes from Cloudflare's apt repository.

- **One firewall owner on a combined host.** `inet termit_uv` is the only firewall table when both roles
  share a box; `termit-mn firewall on` refuses there and points at `termit-uv firewall on`. Both guards
  share the node's table and ban sets and ignore loopback, and a leftover `inet termit_mn` table makes
  a co-located `init` refuse until it is removed.

### Fixed

- **A combined management server can complete its first ACME order.** Under the server unit's
  `UMask=0077`, the challenge webroot directories and marker were created owner-only, so nginx running
  as another user could not read the token. The public challenge directories are now explicitly `0755`
  and the marker files `0644`, while private certificate keys stay `0600`.

- **`termit-mn uninstall` removes its systemd unit files.** It stopped and disabled the units but left
  `/etc/systemd/system/termit-mn*.service` and the timers behind; they are now removed and systemd is
  reloaded.

- **A node enrolled after an epoch rotation gets the mesh's current epoch.** Enrollment now records
  the current credential epoch instead of always starting at 1, and a subscription derives each pair
  credential from the lower of the owner's and peer's epochs, as sync already did. A node that joined
  after `termit-mn epoch rotate` therefore sees the same pair credentials as every existing peer.

- **Removing one role leaves the other serving.** `termit-mn uninstall` leaves the node, its vhost and
  nginx alone. `termit-uv uninstall` leaves the server's vhost and certificates alone, and the stock
  nginx default vhost returns only when no Termit vhost remains; nginx keeps running.

- **The sniffing advisory is resolved.** The Go record was corrected on 2026-12-16 to name
  `github.com/apernet/hysteria/extras/v2` over 2.5.0–2.8.2, fixed in 2.8.2; `govulncheck` no longer
  reports GO-2026-5288 and the stale exclusion was removed from `deploy/vulnerabilities.json`.

## 0.8.1 — 2026-12-16

### Added

- **A node can budget its bytes.** A `traffic` block in the node's configuration gives it a cap for the
  plan, a share for the mesh, and a reserve under the cap. The node stops the mesh's clients at the share
  and every proxied client at the cap, keeps the server's probe, and serves again when the period turns
  over. `termit-uv status` gains one `traffic:` line, and `status --json` the same numbers. Nothing is
  throttled: a capped client is removed from the core, so its next connection fails at once. The count is
  the interface in the chosen direction (egress by default), so SSH, ACME, the decoy and the sync are
  inside it — that is what a provider bills.
  Without the block the node counts nothing and its core configuration stays byte for byte what it was.

- **The server knows which node is out of budget.** A node reports its budget on every sync and the
  registry keeps the last report (`uv_traffic`, schema 12). A node that reported a spent budget leaves
  every peer set and every subscription at its next sync, and `termit-mn uv show` prints its numbers and
  its verdict. The report replicates like the rest of the registry, so a replica filters the same way. A
  node sends the field only to a server that declared `traffic_reports` in its answer, so an upgraded node
  does not lose its sync to a server that has not been upgraded yet.

## 0.8.0 — 2026-12-07

### Added

- **The menu picks where the WARP tunnel lives.** *Network → egress (WARP) → tunnel* asks which of the
  three transports to use — `wireguard` inside the core, `proxy` through warp-cli, `usque` through the
  MASQUE sidecar — and converges with `init --warp-transport`. The flag existed since the sidecar
  arrived, but the menu offered only the mode and the rotation, and `docs/guide/menu.md` neither listed
  it nor explained its absence.

- **The management server bans what hammers its URLs.** A node's guard reads nginx's access log; the
  server is its own web server, so it now writes every 4xx answer to
  `/var/lib/termit/mn/failures.log` in the same shape, and `termit-mn guard` counts that file with the same
  ladder: ten refusals from one source inside five minutes earn a five-minute ban in `inet termit_mn`, and
  a repeat doubles it up to an hour. A wrong subscription token, a mistyped path and a scanned port now get
  the same answer, and the ban lives in nftables, so the source stops reaching the TLS listener at all. A
  per-source budget stops a flood from becoming a flood on disk, and a subscription token never reaches the
  log. The budget on `/sub` that was counted per token gained a per-address one too: a guesser changes the
  token with every request, and the old counter never fired. A node the operator disabled is the one
  exception: its link is a real token, so the client still gets 404, and that refusal is never counted. A
  rotated link is the opposite by design: rotation is what cuts off whoever still holds the old one, so its
  404 is counted like any guess.

- **Both binaries complete their own command lines.** `termit-uv completion bash|zsh` and
  `termit-mn completion bash|zsh` write a script with the commands, their subcommands and the flags each
  one takes; source it from a shell start-up file, or drop it where that shell looks for completions. The
  script is built from the same command tree the help prints, so a new command reaches completion together
  with the help, and the flag table is held to the flag declarations in the source by a test that reads it
  rather than running a command.

- **The second vantage is visible without reading a journal.** `termit-mn status` prints `vantage: mn2 for
  node1.example.com`, or `vantage: none — a node only this server cannot reach stays unreachable`, so an
  operator looking at a node's failure knows whether anything else was watching it; the line is
  configuration, and `uv show` stays the live answer. `/metrics` counts the checks a peer answered under
  `termit_mn_probe_vantage_total{vantage="mn2"}`, so a delegation that stopped producing verdicts is a flat
  series on a dashboard.

- **A server can ask a peer on another network about a node it cannot reach.** `prober.vantage` names one
  peer from `mesh.peers` and the domains it is asked about; on `POST {prefix}/peer/probe` that peer runs
  its own prober against one target and answers with what it saw and when. The home server asks only after
  its own attempts failed, and an `ok` from the other side overrules the local failure, so a blocked path
  no longer blocks the node. `termit-mn uv show` prints `last probe: … ok via mn2` when the verdict came
  from elsewhere, and a peer that does not answer — or answers from an old cycle — changes nothing. It is
  a delegation: only the home server writes state, and the credential is the mesh one replication already
  uses.

- **The management server measures where a node's traffic actually leaves from.** On every probe cycle it
  fetches Cloudflare's trace through the node's own tunnel and records the address the request arrived from
  and whether WARP carried it — the same evidence a client would produce, not the node's word. `termit-mn uv
  show` prints it beside what the node says its configuration asks for, so a tunnel that died and fail-open
  that sent traffic out directly reads as `direct … but the node is configured for warp` instead of looking
  healthy. A node that could not be measured prints nothing: unknown is not direct. Schema 11 stores the
  fact, the exit address and the intention; the journal carries them to a replica.

- **A node can serve its profile over WebSocket as well as XHTTP.** A client that cannot read the XHTTP
  profile — stock sing-box above all — has a second way in once the node is asked for it:
  `termit-uv init --profile-ws` serves the same node, certificate and client credential at `/ws/<hash>/`
  from an inbound of its own, reports it at the next sync, and the subscription then carries a second
  `vless://` link with `type=ws`. It is off by default: the rendering costs a second inbound and a second
  nginx location, and the core itself marks its WebSocket transport deprecated. The path is derived from
  the node's XHTTP path, not stored, so nothing new is minted and a re-run converges.

- **A replica can drop its copy of a node another server homes.** `termit-mn uv forget --force <id|domain>`
  deletes this server's record of a node whose home is a peer — nothing is journaled, because this server
  never announced the row, and the peer keeps its authority. It is the repair for a domain held twice (a node
  re-enrolled on both sides of an outage): the peer's next entry for that node is then applied instead of
  colliding with what was left behind. A row this server homes is refused; that one is `uv rm` then
  `uv forget`.

- **The master key can come from the environment.** `serve` (and `init`) read `TERMIT_MN_MASTER` first — hex, 32+ bytes, the shape `systemd-creds` hands over — and fall back to `master_key_file`. A standby can therefore be given the key without ever writing it to disk, and `termit-mn status` prints which source this process used, so a host that is not ready to take over says so before the outage.

- **The replication journal is pruned.** The daily retention pass keeps the newest 1000 entries of this server's own log and drops the rest; a peer further behind than that takes a snapshot, which is the path a new peer takes anyway. A replica keeps the cursor, not a copy of a peer's log, so the table only ever holds one log.

- **A replica can take over the nodes of a home that never comes back.** `termit-mn home adopt --from <peer>`
  makes this server the home of every node that peer homed (or one, with `--uv`). No cooperation is needed:
  the replica already holds the rows and the agent keys, sealed with the shared master key, so the nodes keep
  working without a visit — point the mesh's name at this server and their next sync lands here. It raises
  `home_term`, and it refuses while the old home still answers: an alive home means `home handoff`, not a
  rescue. A home that returns later pulls the adoption and stops writing the row. Nodes enrolled on the old
  home after this server's last pull are unknown here and have to enroll again.

- **A node can be moved to another management server.** `termit-mn home handoff --uv <id or domain> --to
  <peer>` moves one node inside the mesh: the target must be within `mesh.lag_max` journal entries of the old
  home (or `--force` says you accept that a node enrolled since its last pull has to re-enroll), it takes the
  row over with a new agent key and a `home_term + 1` that orders every later merge, and the command prints
  the key once. The old home records the same home and term without journaling — the change is announced by
  the new home's journal. An event that still claims an older term is skipped with the cursor advancing, so a
  server returning from a partition cannot undo a handoff it missed. Schema 9 adds `home_term`.

- **A node whose home server is down keeps working through a replica.** A second management server in the
  mesh answers such a node with the last desired state it holds, marked `read_only` in the response and in
  `termit-uv sync`'s output, and keeps the node's report. Its puller posts that report to the home, which
  applies it exactly as if the node had synced there — and ignores a report older than what it already
  knows, so a queue from an outage cannot rewind a row. The report is refused for a node the receiver does
  not home. Schema 8 adds `mesh_report`.

- **A second management server can hold a copy of the registry.** `mesh:` in `config.yaml` names the peers;
  each pulls the other's journal over HTTPS (a snapshot first, the journal after, a snapshot again across a
  pruned gap) and applies it in one transaction, so a node enrolled on one server is in the other's
  subscriptions within `pull_every`. The credential is an HMAC of the master key, derived rather than
  stored, and the two replication endpoints are read-only. `termit-mn status` shows each peer, how far
  behind it is, and whether this server holds the key. A replica refuses any write to a row another server
  homes, and its scheduler no longer probes those rows. The rest of the mesh — a node syncing to a replica
  while its home is away, `home handoff`, adoption and the quorum gate on a credential epoch — is in the
  entries below; [`docs/OPERATIONS.md`](docs/OPERATIONS.md) §3.4 is the runbook and
  [`docs/MN-API.md`](docs/MN-API.md) §3.5 is the wire.

- **The menu reaches two commands it could not before.** `termit-mn` gains "check for an update"
  (`update --check`): asking whether a newer release exists no longer means agreeing to install it.
  `termit-uv` gains "run one agent cycle" (`agent --once`): a self-check and a sync without waiting for
  the timer. Every other command the help lists was already reachable; the exceptions that remain (the
  commands a systemd unit runs, `version`, and the menu itself) are listed with their reasons in
  `docs/guide/menu.md`, and a test fails when a documented command is in neither place.

- **The server backs its registry up before it updates.** `termit-mn update --apply` writes a `termit-mn
  backup` archive before it replaces the binary, prints the path, and refuses to go on if it cannot. A
  schema migration moves the database forward and the previous binary then refuses a file it did not
  write, so the archive — not `termit-mn.prev` — is what a failed upgrade rolls back to. `mn.sh` does the
  same on an upgrade.

- **The server can declare the oldest node build it supports.** `min_agent_version: v0.7.0` in the
  server's configuration travels in every sync answer; a node below it prints one line in `termit-uv
  status` and a warning in the `doctor` report, and keeps serving. Nothing is refused: an old build is a
  node to upgrade, not a node to drop, and a refusal keyed on the server's word can strand a healthy box.
  The value is read at startup, like the enrollment rule, and a server that names no floor sends nothing.

- **The WARP tunnel can restart on a schedule.** `warp.restart_every: 6h` writes `RuntimeMaxSec=` into
  the unit that carries the tunnel — the core's on `wireguard`, where a restart re-establishes the
  WireGuard handshake and every proxied connection reconnects; the MASQUE sidecar's on `usque`. A tunnel
  that has run for hours ages: the first request after an idle period can take seconds, and a fresh
  process bounds the damage. Off by default; refused on `proxy`.

### Changed

- **Every menu label starts with a capital.** The screen mixed both spellings — `State` and `Network`
  above entries reading `show` and `rotate` — and nothing said which was right, so a new entry could go
  either way. Both catalogs now capitalise every label, the chrome included (`← Back`, `Quit`), in
  English and in Russian; a test walks both catalogs, so the next label added cannot drift.

- **A release is one archive per architecture.** `termit_<version>_linux_<arch>.tar.gz` holds both
  binaries, the two bootstrap scripts, the server's units and a `SHA256SUMS` that covers them. The release
  page carries the two archives, the two scripts and one `SHA256SUMS` instead of fourteen loose files.
  `uv.sh` and `mn.sh` download the archive, check it against the release's `SHA256SUMS` and unpack it;
  an unpacked archive installs offline from the directory it made (`./uv.sh --version v…`).
  `termit-uv upgrade` and `termit-mn update --apply` take the binary out of the same archive, so a binary
  is published in one place and one digest covers it.

- **The menu says what the documents say.** The node menu's membership group is «Прокси-сеть» instead
  of «Меш», and the ban menu says «бан» where the node state says «блокировка»: one word used to mean
  both the engine's bans and a blocked node.

- **A live node can take the agent key a new home issued.** `termit-uv agentkey --install <file>` writes the
  key into the node's state and prints the identity it left and the one it took, so `termit-mn home handoff`
  can be finished on a node that is serving: give it the key, point it at the new home with `termit-uv init
  --mn <url>`, sync. The file must be 0600 and the node must already have an identity; the old key stops
  working at once, which is why the command names both. The menu has the same entry under *Node*, and the
  handoff command now prints the two commands to run instead of naming `init --relocate`, which refuses a
  live node.
- **The pair credentials can be rotated: `termit-mn epoch rotate`.** One command moves every node to `credential_epoch + 1`, and every pair is re-derived from the master key, the two ids and the epoch — so a leak of the master key or a node's credentials is answered without touching a node's identity or agent key. It is gated on the mesh being whole: every configured peer is asked its epoch first, and a peer that does not answer (or one already ahead) stops it with nothing changed. The rotation is one journal entry, applied by every server with one statement; the mesh digest includes the epoch, so nodes resync within one poll instead of a day, and `termit-mn status` prints the epoch so two servers that disagree are visible. The menu has the same entry under Service, with a warning about the window: until both ends of a pair have synced, that pair carries nothing.

- **`credential_epoch` is pinned as a migration, not a field.** A test runs every operator write — a state
  change, transports, a key or token rotation, a pin, a sighting, a schedule, a relocation — and fails if the
  epoch moves; handoff and adoption are covered too. The epoch only ever moves through `epoch rotate`, which
  waits for every configured management server (the quorum gate `IMPLEMENTATION_PLAN.md` §5.2.1 asks for).

### Fixed

- **A clean install with the QUIC transport no longer fails on its own certificate.** The transport's
  config names `tls.cert`, and Hysteria2 reads the whole file before it listens, so the trial start that
  validates it ran against a `fullchain.pem` the same install had not issued yet:
  `invalid config: tls.cert: stat /var/lib/termit/uv/certs/fullchain.pem: no such file or directory`, and
  the first `init` on a fresh node stopped there. The step now runs after the certificate step.

- **A failed check reaches `uv show` with its class and its latency.** The check row had no wire tags, so the
  admin socket sent Go field names while the CLI decoded snake_case: every failed check printed `failed ()`
  and no check printed how long it took. The row carries the shape the CLI reads, and a test pins it.

- **The registry stores what a node announced, not what it would get by default.** A node that reported no
  renderings was recorded as serving `xhttp`, the kind's effective default, so the server's copy of "what
  this node serves" disagreed with the node's own report. The stored set is now the announced one, and a
  test holds it.

- **The MASQUE sidecar rebuilds a lost tunnel by itself.** `termit-usque.service` now runs
  `usque socks … --always-reconnect`. A tunnel lost while nothing was flowing used to wait for the next
  request, and a sidecar whose state machine still believed the old session was open answered every new
  request from a dead connection: `warp status` said `egress: unavailable`, the core fell back to direct,
  and the node kept serving with its own address on the wire until the sidecar was restarted. With the
  flag the tunnel is re-established on loss, idle or not.

- **A node is homed by the server that enrolled it.** A row created by `enroll` (or by redeeming an invite)
  was stored with an empty home, and an empty home means "this server" to every ownership check: a replica
  that pulled such a row answered for the node and wrote it, so one node had two authorities. The row now
  names the server that created it, and `uv show` prints the `home:` line again.

- **One stale id does not stop replication.** A replica that homed a node under an id its peer did not have,
  while the peer held its own record for the same domain (a node re-enrolled on both sides of an outage),
  hit the domain index on write; the whole batch failed and the cursor stopped there, so every later entry
  from that peer queued behind it and the mesh stopped learning. The foreign row is now skipped the way a
  superseded one is — the local record stays, the cursor advances — and an operator decides which record is
  real. The way out of two records for one domain is to free both and enroll once.

- **An operation that contacts a peer answers instead of timing out.** `epoch rotate`, `home handoff` and
  `home adopt` ask the other server before they act, and the admin socket answers within 30 seconds. A peer
  that stopped answering used to consume that whole budget, so the operator got `i/o timeout` on the socket —
  which says nothing about whether the operation ran. A peer request made from an admin operation now has its
  own 10-second bound, so the refusal arrives as a refusal, and the drill that cuts the link between two live
  servers asserts exactly that.

- **The WARP health probe speaks the tunnel's family.** It fetched a dual-stack name, which resolves to
  IPv6 on most hosts; a tunnel that carries only IPv4 could not carry it, the probe failed, and the
  balancer read that as "WARP is down" and sent every proxied flow direct — the node looked up while
  revealing its own address. The probe now fetches the family's address literal (`1.1.1.1` or its IPv6
  twin), and `warp status` and `doctor` fetch the same one.

## 0.7.0 — 2026-11-27

### Added

- **`termit-uv upgrade` takes the release the server names.** Without `--to` the target is the version the
  management server reported at the last sync — not `latest`, and never a pre-release: a node follows its
  server. The binary is checked against the release's `SHA256SUMS`, written beside the running one, swapped
  in with the previous file kept as `termit-uv.prev`, and the new binary converges the node; a converge
  that fails puts the previous binary back. `--check` says what a run would do, `--release-base` points at a
  mirror, and the menu offers the entry only when there is something to install.

- **`termit-mn update` does the same for the server.** `--check` (the default) follows the
  `releases/latest` redirect and says whether this build is behind; `--apply` downloads, verifies, swaps,
  restarts the unit and restores the previous binary if the restart fails. Neither the check nor its
  result appears in `status`: a status call must not reach GitHub.

- **Both menus are a tree.** Eight groups on the node (State, Network, Clients, Mesh, Defence, Site, Node,
  Help) and seven on the server, at most ten choices per screen, the group named in the title and `0` to go
  back up. The four tables that were already menus (WARP, devices, firewall, bans) and the node verbs became
  real levels, so every command is two keystrokes away and nothing is buried.

- **The server's menu picks a node instead of asking for its id.** The mesh is drawn as a list; a number, a
  domain, an id or any unique part of a domain answers the question, two matches ask again rather than
  guess, `0` cancels, and when the server cannot be reached the question falls back to a typed domain.

- **The wizard asks about Hysteria2.** One yes/no between egress and hardening: the answer is remembered in
  the draft, reaches `init` as `--hysteria`, and is repeated in the summary with the port it opens. The
  default stays TLS-only.

- **`termit-mn invite create` prints what to forward.** The wizard command, the server's URL and the code,
  and the note as the person's name: the other side answers two questions and assembles nothing by hand.

- **`termit-mn invite policy` changes the enrollment rule.** `invite`, `invite+approval` or `open`, written
  by editing one value in the YAML so the operator's comments survive, loaded again before the file is
  replaced, and followed by the sentence that matters: the running server keeps the old rule until it
  restarts. `open` needs `--force`; the menu asks a second time.

- **`termit-uv doctor` reports three groups and a verdict.** Host, node and tunnel, each with its own tally,
  and a closing line that says problems found, ok with warnings or ok. The JSON carries the group too.

- **The menu header is the node's card.** Besides domain and fingerprints it names the transports the node
  serves, where proxied traffic leaves, the server's build (marked when this node is behind it), how much of
  the mesh it sees with the degraded count, and when it last synced. All of it local: a probe on every
  keystroke is not a header.

- **The client page says what its links are for.** The header carries the node's egress line, and a link
  from the second transport is marked `(QUIC)` with the note that it is the one to pick for voice and video.

- **A certificate is not requested for a name that does not point at this host.** The `dns` check compares
  the A record with this machine's addresses and now fails instead of warning, so `init` stops before it
  spends a Let's Encrypt attempt the CA can never complete, and `renew-cert` refuses for the same reason —
  five failed authorizations block the name for an hour. A node behind a proxy or a NAT port-forward
  declares that once with `acme.allow_remote_ip: true` and is told, in the warning, that reaching the node
  through that address is now its promise. `termit-uv doctor` reports the same check. An answer that comes
  from the host's own `/etc/hosts` (`127.0.1.1`) counts as this machine, so a node whose host name is its
  domain is not refused its own name.

- **The tunnel is measured, not just named.** `termit-uv warp status` prints how long the trace through the
  tunnel took, and `doctor` says the same and warns when it takes more than two seconds: an exit that answers
  in seconds is unusable to every client even while the egress check is green.

- **`termit-mn uv show` says which transport the probe took.** A node that serves the TLS profile and
  Hysteria2 is probed on one leg; the view lists both declared transports and marks the one that was tested,
  so "ok" can no longer stand for a transport nobody checked.

- **`doctor` compares the table in force with the configuration.** A node whose applied table was rendered
  before a UDP port was added, or before `ssh_from` was narrowed, gets a warning naming the fields and the
  command that fixes it, instead of a clean report.

### Changed

- **The page of client links exists without being asked for.** `init`, `sync`, the agent's cycle and a
  device change mint its random address the first time and keep it afterwards, instead of waiting for
  `termit-uv options`: a node that never ran that command had links but no page, and `status` had no
  `options:` line to print. `termit-uv options --rotate` still moves the address. The mesh heading counts
  machines, not rows: a peer that serves a second transport is one node, and which transports it serves is
  its owner's choice.

- **Three wizard questions say what the answer is for.** The domain asks for the whole name — subdomain
  and domain together; the contact address says it is the mailbox that receives expiry notices; the ACME
  directory says to just press Enter when the answer is not known.

- **An empty answer to a question that names something already in existence cancels.** A node, an invite
  code: the prompt says so, and the action runs nothing. Questions that set a new value still ask again.

### Fixed

- **The page of client links is readable by nginx.** A page minted by a process with a restrictive
  umask left its directory `0700`, and nginx answered `403` to the owner's own address — which is what
  the lab found on the first node that minted one itself. The directory is now set public explicitly,
  whatever umask the writer runs under, and a test holds it there.

- **The egress probe waits for the MASQUE relay.** `init --warp-transport usque` used to probe while the
  relay was still starting, go out through the balancer's fallback and report the node's own address as the
  tunnel's exit. It now waits for the port and, if it never comes up, says it could not verify instead.

- **`init --hysteria` prints the firewall hint only when the table really lacks UDP/443.** It used to say
  the table was rendered without the port even when it was in it.

- **`warp.family` is documented as a `wireguard` setting.** The MASQUE sidecar is dual-stack and takes no
  family flag, so on `usque` a non-default family is refused at load time and the default means nothing;
  the operations guide, the config comment and both guides say so.

- **The firewall table and the configuration no longer drift apart unseen.** `firewall status` names the
  fields that moved — `ports`, `udp_ports`, `ssh_from`, `default_deny` — and prints the applied UDP ports;
  `firewall restore`, the boot unit, writes the same warning to the journal when the record it restores is
  older than the configuration; and `init` prints the QUIC hint on every run, not only when `--hysteria` was
  passed. The table is still applied only by `firewall on`: a host firewall that re-renders itself at boot
  is a change of exposure nobody confirmed.

- **`termit-uv sync` records the server's build.** The command reconciled the peers, the subscription
  and the probe schedule but left `server_version` where the agent's last cycle put it, so `upgrade` and
  the menu's update offer named the old release for up to a day after the server was upgraded. The
  production pass found it; the command now writes the field the agent writes.

## 0.6.0 — 2026-11-22

### Added

- **The MASQUE sidecar: `warp.transport: usque`.** The third way to reach WARP is a pinned MASQUE client
  (`usque` 4.2.1, digest-checked) that runs as its own unit, user and state, and exposes a loopback SOCKS5
  listener that carries **UDP as well as TCP**. The core dials it through `termit-usque-relay.service`, a
  loopback relay: usque refuses a UDP datagram that does not come from the port of the connection that asked
  for the association, and the core's SOCKS client does not reuse it. The core's document sends both
  protocols to the WARP hop, so the proxy transport's split — UDP to `direct`, because warp-cli has no UDP
  association — does not apply; `warp status` says which transport carried the flow and whether UDP went
  through the tunnel, and `warp rotate` registers a new device.

- **The node learns which build its server runs.** The sync answer carries `server_version`, the node
  remembers it beside the last sync and `termit-uv status` prints it as `server:`. Nothing follows from it yet
  — the menu offer and the update command are `0.7.0` — but the field is what they will read, and it costs one
  line in the answer. An older server sends nothing and an older node ignores it, so the mesh can mix builds.

### Fixed

- **The page shows a peer's label as words, not as escapes.** The label travels in the URI fragment, where a
  space is `%20`, and the page printed it verbatim: `then5.bookinet.ru%20(QUIC)`. The fragment is decoded for
  display now — which also restores the `(degraded)` marker, because that suffix arrives encoded too, so a
  degraded peer was not being marked on the page at all.
