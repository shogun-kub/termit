# Termit operations

How Termit is put together and operated: what runs where, installation, the daily cycle, egress,
certificates, clients, monitoring. The design is in [`DESCRIPTION.md`](DESCRIPTION.md), the wire contract in
[`PROTOCOL.md`](PROTOCOL.md), the adversaries in [`THREAT_MODEL.md`](THREAT_MODEL.md).

Procedures done under pressure — upgrading, backup and restore, recovery, uninstall, the triage table — are
in [RUNBOOK.md](RUNBOOK.md). This document is the reference: what runs where, how it is set up, and why it
behaves the way it does.

If you are installing Termit for the first time, start with the guide instead — it is written for the
person who owns one node: [how Termit works](guide/overview.md), [a node](guide/using-uv.md), [the
server](guide/using-mn.md), [troubleshooting](guide/troubleshooting.md). The same pages exist in
Russian under [`guide/ru/`](guide/ru/overview.md). This document goes further, and assumes you know
what a TLS certificate and an ACME challenge are.

Conventions used below:

- Run everything as `root` (or with `sudo`); nothing in this document works as an unprivileged user.
- `mn.example.com` is the management server, `node1.example.net` a node. Replace them with your names.
- The binaries are `termit-mn` and `termit-uv`; both accept `-v` for info-level logging.
- Exit codes are the same in both binaries: `0` success, `1` failure, `2` usage error. `termit-uv sync
  --check` adds `4` for "the node differs from the server".

---

## 1. What runs where

| Host | Unit | Listens on | Owns |
|---|---|---|---|
| MN | `termit-mn.service` | `:443` (TLS), `:80` while an ACME order is in flight | SQLite registry, master key, its own certificate, admin socket, probe worker |
| UV | nginx (distribution unit) | `:80`, `:443` | TLS, the decoy site, the ACME webroot, the one proxy location |
| UV | `termit-xray.service` | `127.0.0.1:8443`, API on `127.0.0.1:10085` | the proxy core |
| UV | `termit-uv-agent.service` | outbound only | the daily cycle: self-check, sync, core reconciliation |
| UV | `termit-uv-renew.timer` | — | the daily certificate check |
| UV | `termit-uv-guard.service` | — | the ban engine, when `security.guard.enabled` (§13.4) |
| UV | `termit-uv-blocklist.timer` | — | the network blocklist refresh, when a URL is configured (§13.5) |
| UV | `termit-uv-firewall.service` | — | puts a confirmed table back at boot (§13.7) |
| UV | the tunnel: a WireGuard outbound inside the core, `warp-cli` on `warp.transport: proxy`, or the `usque` pair on `usque` | `127.0.0.1:40000` in proxy mode only | where proxied traffic leaves, when WARP is on |
| UV | `termit-usque.service`, `termit-usque-relay.service` | `127.0.0.1:40002`, `127.0.0.1:40001` | the MASQUE sidecar and the relay in front of it, only on `warp.transport: usque` (§6.1) |
| UV | `termit-hysteria.service` | `:443/udp` | the QUIC transport, only when the configuration enables it (§14) |
| MN | `termit-mn-guard.service`, `termit-mn-blocklist.timer`, `termit-mn-firewall.service` | — | the same three, shipped with the release (§13.6) |

On a **combined host** (§3.5) nginx is the only `:80/:443` listener on both names; `termit-mn.service`
listens on `127.0.0.1:9443` plain HTTP behind nginx and never terminates TLS itself. The two roles keep
separate units, state directories and vhosts (`termit.conf` and `termit-mn.conf`).

The table itself is applied by `firewall on` and never by a timer; the boot unit only puts back what was
applied and confirmed, and does nothing when there is no record (§13.7).

Termit never touches host routing, and the one firewall it can create is a single opt-in table that exists
only after `termit-uv firewall on` — so every other service on the box (SSH included) keeps working through
every code path. That is a contract, not a default.

### 1.1 Paths

| Path | What |
|---|---|
| `/etc/termit/mn/config.yaml`, `/etc/termit/mn/master.key` | server configuration and the master key (`0600`) |
| `/var/lib/termit/mn/termit.db`, `…/certs/` | registry, ledger, the server's own certificate |
| `/run/termit/mn/admin.sock` | the admin socket (`0600`, directory `0750`) |
| `/etc/termit/uv/config.yaml` | node configuration (public, `0644`: it holds no secret) |
| `/var/lib/termit/uv/state.json` | node identity, seeds, credentials, schedule (`0600`) |
| `/var/lib/termit/uv/certs/` | the node's `fullchain.pem` (`0644`) and `privkey.pem` (`0600`) |
| `/var/lib/termit/uv/install-journal.json` | the last install run, step by step |
| `/var/lib/termit/uv/warp.yaml` | the WARP registration, `0600`, on the `wireguard` transport only |
| `/etc/termit/uv/hysteria.yaml`, `/etc/termit/uv/usque.json` | the QUIC transport's and the MASQUE sidecar's own configuration (`0640` / `0600`) |
| `/var/www/termit/site/`, `/var/www/termit/acme/` | the decoy tree and the node's ACME webroot (nginx reads them) |
| `/var/www/termit/mn-acme/` | the management server's own ACME webroot on a combined host |
| `/usr/lib/termit/bin/xray`, `…/hysteria`, `…/usque` | the pinned binaries: the proxy core, and the two optional transports |
| `/etc/nginx/sites-available/termit.conf` | the node's generated vhost |
| `/etc/nginx/sites-available/termit-mn.conf` | the management server's vhost on a combined host |
| `/etc/systemd/system/termit-*.service`, `…/termit-uv-renew.timer` | the generated units |

Every file Termit writes is `0600` (secrets), `0644` (public) or a `0750` directory. Configuration
paths are configurable, but there is no reason to move them; an operator who does gets to keep both
tree and layout consistent.

## 2. Sizing and prerequisites

The reference deployment is one cheap VPS per node and one small server for the management plane, and
the implementation is built to that budget:

| Host | vCPU | RAM | Disk | Notes |
|---|---|---|---|---|
| UV | 1 | 1 GB | 10 GB | Debian 13 (trixie), amd64 or arm64 |
| MN | 2 | 2 GB | 10 GB | single binary + SQLite + probe worker |
| Combined MN + UV | 2 | 2 GB | 10 GB | both roles on one address; nginx owns `:80/:443` (§3.5) |

A combined host is intended for a two- or three-person mesh: one address loses both the registry and
one node when it fails or is blocked, so larger meshes want a separate server or a replica. It needs
the MN class of machine; preflight warns when a combined node host has less than 2 GiB RAM, while a
1 vCPU / 1 GB box remains the normal standalone node target.

Per host, before you start:

- **Debian 13** and systemd. Preflight refuses anything older than Debian 12, warns on 12 (the target
  is 13, trixie) and refuses a host without systemd.
- **A name that resolves to this machine.** Both sides validate it: the MN checks that the node's
  domain resolves to the address the enrollment request came from, and both use HTTP-01, so `:80`
  must be reachable from the internet for the first issuance. Point the A/AAAA record at the box
  before installing, not after.
- **Ports 80 and 443 free.** On a node, nginx takes them; if something already serves them, `termit-uv init`
  stops at preflight and says which listener is in the way. On the MN they must be free too.
- **A synchronised clock.** ACME proof and the TLS handshake both fail on a drifting clock; preflight
  warns when `timedatectl` says the clock is not synchronised.
- **`/dev/net/tun` for the `proxy` transport.** An unprivileged LXC container usually has none.
  That is not a failed install: the node records the refusal, keeps the mode you asked for, and sends
  traffic directly (§6). The default `wireguard` transport runs inside the core and needs no device.
- **Outbound access** to the ACME directory, to the node's management server, to `github.com` for the
  pinned Xray release and — on the optional transports — the Hysteria and MASQUE binaries (or your
  mirror), and — when WARP is on — to Cloudflare's package repository and WARP endpoint. Nothing else.

The MN's probe worker needs an `xray-core` binary of its own — `prober.xray_binary` in
`/etc/termit/mn/config.yaml` — because that is what opens a real connection to a node. It is not
optional: without it `termit-mn status` says `prober: unavailable`, and enrollment refuses with
`check_failed: the prober could not check this node; retry`. §3 has the commands, and it belongs after
`termit-mn init` because it edits the configuration `init` writes. A node's own installation gets that
binary as a step; the server does not have that step.

## 3. Install the management server

The bootstrap script resolves a release, verifies it, installs the binary and its unit, gives it the probe
worker, creates the configuration, starts the service and prints the status. Debian's minimal and netinst
images ship neither `curl` nor `wget`, so install one first on such a box:

```bash
apt-get update && apt-get install -y wget   # only when the image has neither
wget -q https://github.com/shogun-kub/termit/releases/latest/download/mn.sh
sh mn.sh --domain mn.example.com --email you@example.com \
  --admin-token-out /etc/termit/mn/admin.token
```

Re-running it **is** an upgrade, and an upgrade needs no flags: the domain comes from the installed
configuration, the release is resolved again, the binary and the unit are replaced, `termit-mn init` keeps
every decision already made — domain, listen, master key, the nodes — the probe worker is brought up to
the pinned release, and the service is restarted.

An installed server can also update itself, without the script and without a reboot:

```bash
termit-mn update                  # --check is the default: follow releases/latest, say whether this build is behind
termit-mn update --apply          # back up the registry, download, verify, swap, restart; roll the binary back if it fails
```

`--apply` keeps the previous binary as `/usr/bin/termit-mn.prev` and restores it when `systemctl restart
termit-mn` fails, so a failed update leaves the server running the build it had. It follows
the `releases/latest` redirect rather than `api.github.com` (which answers `403` on a shared address),
and it never installs a pre-release. Neither the check nor its result appears in `termit-mn status` —
and the server has no `doctor` command to hide one in — because a status call must not reach GitHub.
`--release-base` points at a mirror whose directory layout matches the release's.

| Flag | Effect |
|---|---|
| `--domain` | the name the server answers on; required on a first install, read from the installed configuration on an upgrade |
| `--version` | `vX.Y.Z` (a release tag, `v0.8.2` for example), or a `vX.Y.Zp1` build; **the newest published release by default** |
| `--email` / `--mode` / `--acme-ca` / `--acme-skip-tls-verify` / `--api-prefix` | passed to `termit-mn init` |
| `--admin-token-out` | where `init` writes the admin token instead of printing it |
| `--prober-version` / `--no-prober` | the probe worker's Xray-core release (default: the one the nodes run), or none |
| `--base-url` / `--checksum-file` / `--sha256` | a mirror, a local `SHA256SUMS` or a pinned digest, as in `uv.sh` |
| `--dry-run` | verify the downloads and print what would be done, change nothing |

Re-running the script is still the way to change the probe worker or the unit: `termit-mn update`
replaces the binary and nothing else. If a node is already installed on the same host, `termit-mn init`
detects it and enters co-located mode by itself (§3.5): the server moves to `127.0.0.1:9443` behind the
node's nginx, uses its own ACME webroot and picks the other decoy archetype unless `--decoy-template`
names one.

By hand, with the binary and the unit taken from a release and verified against its `SHA256SUMS` (§12),
the steps are what the script does, in the same order:

```bash
install -m 0755 termit-mn /usr/bin/termit-mn
install -m 0644 termit-mn.service /etc/systemd/system/

termit-mn init --domain mn.example.com \
        --email you@example.com \
        --mode invite          # invite | invite+approval (default) | open
```

`termit-mn init` creates the configuration, the database, the master key, the first admin token and the first
invite code, and prints them **once** (the `--admin-token-out` variant says where the token went instead of
printing it):

```
domain:       mn.example.com
listen:       :443
api prefix:   /6rfjdqfn5nno
masking site: portal (what a prober gets for every path the API does not claim)
config:       /etc/termit/mn/config.yaml
database:     /var/lib/termit/mn/termit.db (schema 9)
master key:   /etc/termit/mn/master.key (generated now)
master key id: <fingerprint>

admin token (shown once, store it now):
  <token>

first invite code (shown once, 1 use(s)):
  ABCD-EFGH-IJKL

show a node the way in (the prefix is part of the URL; without it the node cannot reach the API):
  termit-uv enroll --mn https://mn.example.com/6rfjdqfn5nno --invite <code>

back up /etc/termit/mn/master.key together with the database: without it no pair credential can be derived.
```

The key can also be handed over through the environment instead of the file: `serve` (and `init`) read
`TERMIT_MN_MASTER` first — 32+ bytes of hex — and fall back to `master_key_file` only when it is empty. That
is what `systemd-creds` is for: a standby takes the key that way and it is never written to disk.
`termit-mn status` prints which one this process used (`key: from the key file` or `key: from
TERMIT_MN_MASTER`), so a host that would have to be given a key before it could take over says so before the
outage rather than during it.

Store both values now. The admin token is needed for every `termit-mn` command; put it in the environment
rather than in a shell history, or in a file for the jobs that have no shell:

```bash
export TERMIT_MN_ADMIN_TOKEN='<token>'
```

A timer, a cron job or a configuration-management task has no shell to export from, so the CLI can read
the token from a file instead. It reads only what it is told to read — there is no default path, because a
stale file in a well-known place would authenticate silently:

```bash
install -m 0600 /dev/null /etc/termit/mn/admin.token
printf '%s\n' '<token>' > /etc/termit/mn/admin.token
termit-mn status --token-file /etc/termit/mn/admin.token
export TERMIT_MN_ADMIN_TOKEN_FILE=/etc/termit/mn/admin.token

# what a backup timer looks like
termit-mn backup --out /var/backups/termit --token-file /etc/termit/mn/admin.token
```

Precedence, highest first: `--token`, `--token-file`, `TERMIT_MN_ADMIN_TOKEN`,
`TERMIT_MN_ADMIN_TOKEN_FILE`. An explicit flag beats the environment, and passing both `--token` and
`--token-file` is refused rather than guessed. The file must be a regular file, mode `0600` or narrower,
owned by the user running the command, and at most 4 KiB; anything else is refused with the fix in the
message, because a world-readable token file is a leaked credential that looks like a tidy setup.

`termit-mn init --admin-token-out FILE` writes the token to a file instead of printing it. That is how a
provisioned server keeps its only copy out of an operator's scrollback; if the write fails, `init` prints
the token and exits non-zero rather than leaving a server with a credential nobody has seen.

Then start it (the script does this at the end of its run):

```bash
systemctl daemon-reload
systemctl enable --now termit-mn
journalctl -u termit-mn -n 30 --no-pager
```

The first start **issues the certificate before it serves TLS**; it takes as long as the ACME order
does and refuses to start if it fails. That is deliberate: a management API that silently falls back
to HTTP is worse than one that does not come up. Watch for:

```
level=INFO msg="issued a certificate" domain=mn.example.com not_after=…
level=INFO msg="serving TLS" domain=mn.example.com listen=:443 not_after=…
level=INFO msg="admin socket ready" path=/run/termit/mn/admin.sock
```

The probe worker (§2 says why it is not optional) is the last thing the script installs. By hand it is
the same pinned core the nodes run:

```bash
apt-get update && apt-get install -y unzip
wget -q https://github.com/XTLS/Xray-core/releases/download/v26.11.9/Xray-linux-64.zip
unzip -o Xray-linux-64.zip -d /usr/local/lib/termit
chmod 0755 /usr/local/lib/termit/xray
sed -i 's|^  xray_binary: ""|  xray_binary: /usr/local/lib/termit/xray|' /etc/termit/mn/config.yaml
systemctl restart termit-mn
```

Verify:

```bash
curl -sS https://mn.example.com/6rfjdqfn5nno/healthz | jq .   # {prefix}/healthz, see §3.1
termit-mn status
```

`termit-mn status` is the one screen to open first:

```
server:   mn.example.com
listen:   :443
api:      /6rfjdqfn5nno
decoy:    portal
version:  termit-mn vX.Y.Z (commit …, built …, api 1, profile v1)
uptime:   3h12m (started 2026-11-10 11:18)
database: /var/lib/termit/mn/termit.db (412.0 KiB, schema 9)
prober:   ready (/usr/local/lib/termit/xray)
queue:    0 due, next 2026-11-11 12:34 UTC
cert:     2027-02-08T12:06:44Z (in 89 days)
nodes:    3 (3 active)
check:    every 24h, times below are UTC

DOMAIN           STATE   FAILED  LAST CHECK        NEXT CHECK        LAST SEEN
node1.example.net  active  0     2026-11-10 13:29  2026-11-11 12:34  2026-11-10 13:31
```

The `prober` and `queue` lines are the two that catch a mesh that looks fine and is not: `unavailable`
means no check can produce a verdict, and a growing `due` count means the scheduler is not keeping up.
Neither is a node failure, and neither changes a node's state.

### 3.1 The API prefix

`api_prefix` is the path the node API is served under. `init` picks a random one on a fresh install
(`--api-prefix` overrides it), so the server answers `404` to `/api/v1/enroll`, `/healthz` and every
other name a scanner tries, while DPI sees one more HTTPS host that serves nothing recognisable. The
prefix is an identifier, not a credential: it is in every node's configuration and in `termit-mn status`.

```yaml
api_prefix: /6rfjdqfn5nno
```

A configuration written before this option existed has no `api_prefix` and keeps serving the historical
`/api/v1`, which is what makes an upgrade a no-op for the nodes.

**Changing it on a running server is a migration, not a setting.** The prefix is half of every node's
`mn.url`, and a node that is not told about a change cannot reach the API at all. In order:

1. Edit `api_prefix` in `/etc/termit/mn/config.yaml`, then `systemctl restart termit-mn`.
2. On **every** node: update `mn.url` under `mn:` in `/etc/termit/uv/config.yaml` to the new URL, then
   `systemctl restart termit-uv-agent`.
3. `termit-uv sync --check` on each node, and `termit-mn uv list` on the server, until every node is
   `active` again.

Nodes already enrolled keep working across the change as soon as step 2 lands: no credential is derived
from the prefix. Do it with the mesh in front of you, not on a Friday.

### 3.2 The masking site

The server answers a visitor with an ordinary-looking page, the same generator the nodes use, so a
prober that finds `mn.example.com` sees a website instead of a machine answering `404 page not found`:

```yaml
decoy:
  template: portal      # portal or product
```

```bash
curl -sS https://mn.example.com/ | head -3         # the landing page
curl -sS -o /dev/null -w '%{http_code}\n' https://mn.example.com/nothing   # 404, the site's own page
```

It is generated at startup from the domain, a seed stored in the database and the template, and held in
memory: no directory, no files to keep in step. The seed is minted once by `termit-mn init` (or by the
first start after an upgrade) and never changes, so the site is stable across restarts. To change the
archetype, edit `decoy.template` and restart — that is the whole procedure. `termit-mn status` prints
the template on the `decoy:` line.

The site never shadows the API: the prefix, `/sub/…` and `/metrics` are matched first.

### 3.3 Behind a reverse proxy

The server terminates TLS itself, so a proxy in front of it must pass the connection through rather than
terminate it: the certificate, the ACME renewal and the masking site stay the server's. nginx does that
with the stream module, routing on the SNI before any TLS is parsed (`libnginx-mod-stream`), and it tells
the server who the client was in a PROXY protocol header:

```nginx
# /etc/nginx/stream.d/mn.conf, included from a stream{} block in nginx.conf
map $ssl_preread_server_name $mn_backend {
    mn.example.com       10.0.0.5:443;
    default              127.0.0.1:8443;   # the sites nginx terminates, moved off :443
}

server {
    listen              443;
    proxy_pass          $mn_backend;
    proxy_protocol      on;                # the server reads this from trusted_proxies
    ssl_preread         on;
}
```

and the server lists the proxy, using the address the proxy connects from:

```yaml
trusted_proxies: [10.0.0.5]
```

`trusted_proxies` is what makes that header believable: it is read only from an address on the list, so a
client cannot claim an address by sending one itself. Without it the server ignores forwarded protocols
on purpose — the enrollment DNS proof ("the domain must resolve to the address the request came from"),
the rate-limit key and the recorded last address are all made of the peer address. A node behind a
terminating proxy that the server does not trust fails enrollment with `dns_mismatch` while being
perfectly healthy: it is the proxy's address that does not resolve to the node.

Two things that are easy to get wrong, and both are silent:

- **Port 80 still has to reach the proxy.** The server renews over ACME HTTP-01, so the proxy forwards
  `/.well-known/acme-challenge/` for that name to the server's challenge listener
  (`acme.challenge_listen`, `:80` by default) and may redirect everything else:

  ```nginx
  server {
      listen 80;
      server_name mn.example.com;
      location /.well-known/acme-challenge/ { proxy_pass http://10.0.0.5:80; }
      location / { return 301 https://$host$request_uri; }
  }
  ```

- **`$remote_addr` needs the realip module.** `proxy_protocol` in a `listen` parses the header only into
  `$proxy_protocol_addr`; `$remote_addr` changes only with `set_real_ip_from 127.0.0.1; real_ip_header
  proxy_protocol;` in `http{}`. Without it every site behind the hop logs the loopback address and
  forwards it upstream.

### 3.4 A second management server

Two servers can share one registry so that either answers a node's sync and renders a subscription while
the other is down. It is replication inside one mesh, not a load balancer and not automatic failover: every
node still has exactly one home, and only that home decides (`IMPLEMENTATION_PLAN.md` §5.2.1).

1. **Give both servers the same master key**, once, out of band: the key file of the first copied to the
   second. The key travels no other way, and a peer never sees it: the replication credential is an HMAC of
   it, derived on each side (`MN-API.md` §2.4). A host that holds the key can derive every node's
   credentials — that is what makes it a home — so a second copy belongs on a host you would let take over.
2. **List the other server on each side** in `config.yaml`:

   ```yaml
   mesh:
     peers:
       # The name labels the peer in status and logs. The url is its base address, API prefix included.
       - name: mn2
         url: https://mn2.example.com/34xpus3fnghw
         # Optional: pin its leaf certificate, so a wrong host behind the name cannot answer.
         leaf_sha256: "3f:0a:5c:…"
     pull_every: 5m
     lag_max: 500
   ```

3. **Restart both.** Each pulls the other every `pull_every`: the first pull takes a snapshot of the whole
   registry, later ones read the journal from the cursor. A peer that prunes past the cursor is snapped
   again rather than patched over.

`termit-mn status` grows a `mesh:` block — this server's id in the shared journal, whether it holds a
master key, the epoch it is at, and per peer whether it was reached and how many entries behind it is:

```
mesh:     mn_7f3a… (master key: yes, epoch 1)
  peer mn2      https://mn2.example.com/34xpus3fnghw — up to date (412 entries)
  peer mn3      https://mn3.example.com/34xpus3fnghw — 12 behind (cursor 400 of 412)
```

**Moving a node to another home.** `termit-mn home handoff --uv <id or domain> --to <peer>` moves one node;
the menu offers the same under *Service*. The target must be within `mesh.lag_max` journal entries of this
server, or `--force` says you accept that a node enrolled since the target's last pull has to re-enroll. The
command prints the node's new agent key — it is shown once — and here is what it costs:

```
termit-mn home handoff --uv node1.example.com --to mn2
node:      uv_9f3c1a2b4d5e
new home:  mn2 (mn_2b8e…, term 3)
agent key: <printed once>
```

The node keeps its id, its certificate and its pair credentials; only the agent key changes, and the old one
stops working as soon as the new home holds the row. Give the node the new key and its new address, in this
order:

```bash
# on the node, with the key from the command above in a file nobody else can read
install -m 0600 /dev/stdin /root/agent.key <<'EOF'
<the key>
EOF
termit-uv agentkey --install /root/agent.key   # prints the identity it left and the one it took
termit-uv init --mn https://mn2.example.com/<api-prefix>
termit-uv sync                                 # the node answers to the new home from here
shred -u /root/agent.key
```

`init` on an installed node converges and keeps everything it already decided, so `--mn` is the supported way
to move a live node's address. Until the two commands have run, the node cannot sync and its peers keep the
last state they were given. The new home announces the handoff in its own journal, so the old one stops
writing the row the moment it pulls.

A node whose box has to be rebuilt instead uses `termit-uv init --relocate --agent-key-file <file>` on the
fresh install, with the same key: that path mints the identity the rebuilt box has to start from.

**When the home never comes back.** `home handoff` needs the old home to give the node up, which a dead
machine cannot do. `termit-mn home adopt --from <peer>` takes over every node that peer homed (or one, with
`--uv`), and it is the one path that needs no cooperation. Work through it in this order — the steps before
the adoption are the ones that make it safe, and the ones after it are what makes it work at all.

1. **Be sure it is dead, not just unreachable from here.** The command can only tell "no answer", which is
   also what a partition looks like; the host, the provider's console and its power state are the evidence.
2. **Read how much you are missing.** `termit-mn status` shows the peer as `cursor X of Y`: `Y − X` events of
   its journal never reached this server, and everything they carried (an enrollment, a block, a transport
   change) is unknown here. Write those numbers down; they are the change record.
3. **Make sure this server holds the master key** — `termit-mn status` says `master key: yes`. Without it the
   adoption leaves nodes whose pair credentials this server cannot derive, which is worse than being down. If
   it says `no`, install the key file (`0600`, root, `master_key_file`) and restart `termit-mn` first.
4. **Back up.** `termit-mn backup --out <archive>`: the adoption writes every adopted row, and a restore is
   the way back (it needs the server stopped).
5. **Plan the name.** A node has one `mn.url` (decision 9). Move the DNS record or VIP to this server and make
   sure this server presents a certificate valid for that name, or every agent refuses the connection — if the
   mesh name is the dead server's own, this server needs `domain:` set to it and a certificate for it.
6. **Adopt.** `termit-mn home adopt --from <peer>`, or with `--uv <id|domain>` for one node. It refuses while
   the peer answers ("not gone: use `home handoff`") and whenever something answers with an error, so a
   refusal is a stop, not a retry.
7. **Move the name**, then check it from outside: `curl https://<name><prefix>/healthz` must answer, and the
   certificate must be the one for that name.
8. **Prove a node.** Its next sync (or `termit-uv sync` on it) answers without `read_only`, the log here says
   `sync served` rather than `sync served read-only`, and `termit-mn uv show <node>` prints
   `home: <this server's id> (term N)`: the row names the server that owns it, and a row that says anything
   else is not this server's to write.
9. **Retire the dead peer.** Remove it from `mesh.peers` and restart `termit-mn`, or every pull keeps failing
   against it. If it was the only peer, the mesh is a single server again, which is a fine place to be.
10. **Re-enroll what this server never saw.** A node enrolled on the dead home after cursor `X` fails with
    `agent key is not valid`: `termit-mn invite create --domain <domain>` here, then
    `termit-uv enroll --invite <code> --force` on the node (forget a stale row first if the domain is taken).
11. **If the old home comes back**, do not move the name back. Either wipe it, or start it as a replica — with
    this server in its `mesh.peers` it pulls the adoption within one interval, sees `home_term + 1` and stops
    writing the rows (`uv show` there shows `home: mn_… (term N)`). Returning a node to it is a `home handoff`.

**Two records for one domain.** A node enrolled on both sides of an outage (on the dead home before it went,
and again here) leaves each server holding a record for the same domain under a different id. Replication
skips the peer's record for a domain this server already serves — the local one wins, the cursor moves on —
so the two servers keep their own id and neither learns the other's, which is why the skip is in the log and
`uv list` on the two servers differs. That is not something the mesh resolves: the server holding the copy it
does not want drops it with `uv forget --force <id|domain>` — a row another server homes is this server's
copy, not its node, so the command deletes the local record and journals nothing, and the owner's next entry
for that node is then applied instead of colliding. Decide which record is real first: the id the node is
actually enrolled under, and the other is the one to drop. A record a peer homes cannot be handed back either
(`home handoff` answers `this server does not know that node` until the peer's record for that id arrives) —
dropping the copy is the way out of that too, and then the peer's next entry (or an enrollment here, if that
peer is not coming back) fills the domain again.

**Two homes for one node, at the same term.** If both servers adopted the same node while the mesh was apart,
each raised its own copy to the same `home_term`, and replication refuses it as a conflict: the pull logs
`pull failed` every interval, and neither side learns the other's rows until one of the records is gone. This
is the one case the term cannot settle on its own — delete the record you do not want (`uv rm`, `uv forget`)
on the server that holds it, keep the other, and the journal resumes. Handoffs are ordered by term; adoptions
taken in the dark are ordered by an operator.

Adoption does **not** rotate the master key. If the dead home may have fallen into the wrong hands,
its copy of the key is the entire mesh's credentials: that needs an epoch rotation and re-enrollment
of every node. `epoch rotate` refuses while a configured peer does not answer, which is exactly the
state an adoption starts from: do it once the mesh is whole again — retire the dead peer first — and
not while it is apart.

**Rotating the pair credentials.** `termit-mn epoch rotate` moves every pair credential in the mesh to the
next epoch (`credential_epoch` + 1 on every node). Do it when the master key or a node's credentials may have
leaked: every pair is derived from the master key, the two node ids and the epoch, so a bump re-keys every
relationship at once without touching a node's own identity or its agent key.

```
termit-mn epoch rotate
epoch:     1 → 2
re-keyed:  3 node(s)
journal:   entry 412
peers:     [mn2 answered before the rotation]
```

The command is gated on the mesh being whole: it asks every configured peer what epoch it is at, and refuses
with nothing changed if one does not answer or is already ahead. A bump on half the mesh is the worst state
this system can be in — nodes derive different pair values and every check still passes — so the gate is the
whole point, and there is no `--force`: bring the peer back, or rotate where the newer epoch already is.

Then the window: **every node has to sync before its pairs work again.** A node applies the new UUIDs only
from a sync answer, so until both ends of a pair have synced, that pair carries nothing. The mesh poll
notices the change within one cycle (the digest now includes the epoch), but do not wait for it — run
`termit-uv sync` on every node right after the rotation, then check `termit-mn status` on each server: both
must show the same `epoch` in the `mesh:` line. They will disagree until the peer's journal entry lands,
which is at most one `pull_every`. A node enrolled after a rotation joins the mesh's current epoch; while
a peer's row still carries an older one, sync and subscriptions derive the pair from the lower epoch, so
both directions agree.

**What a replica does and does not do today.** It holds a copy of every node row and the transports each
node serves, it refuses any write to a row another server homes, and its scheduler probes only its own
nodes. A node whose home is away can sync to it: the answer is the last state the home published, marked
`read_only`, and the node's report is kept there and handed to the home, which applies it as if the node had
synced directly. A node can be moved to it by an explicit handoff, and the nodes of a home that is gone for
good can be adopted by it. It does not take a node over on its own (no automatic failover — a split brain
between two live homes is worse than a day of stale peers), and this is why the mesh is not announced in the
guide yet. The journal keeps the newest 1000 entries of this server's own log (the daily retention pass prunes the
rest; a peer further behind than that takes a snapshot instead), and a replica never keeps a copy of a peer's
log at all — it keeps the cursor.

A trusted address that sends no header keeps its own address, so the server can be upgraded before the
proxy is told to send one, and a proxy that is trusted for one name only still serves the rest.

### 3.5 A management server and a node on one address

Both roles can share one machine and one address through **two DNS names** — the management server's
name in `mn.url` and the node's member name in the registry. Do not split one name by path: that
breaks the certificate, SNI and the subscription URLs. The minimum combined machine is the MN class
(2 vCPU, 2 GiB RAM, 10 GiB disk); a 1 GB node box gets a preflight warning. The box is built for a
two- or three-person mesh: losing it costs both the registry and one node, so larger meshes want a
separate MN or a replica.

**What runs where.** nginx is the only `:80/:443` listener and serves both names by SNI/`Host`: the
node's `termit.conf` routes its decoy tree and xray paths, while the server's `termit-mn.conf`
terminates TLS with the server's own certificate and forwards plain HTTP to `127.0.0.1:9443`
(configurable with `listen`). The server receives the real client address from nginx in
`X-Real-IP` and trusts it only from loopback; it never proxies and has no route in the core. Both
roles keep their own binaries, units, state directories (`/var/lib/termit/mn`, `/var/lib/termit/uv`),
certificate and ACME account. Each role renews its certificate, validates the result with `nginx -t`,
and only then reloads nginx. The single `:80` listener serves `/.well-known/acme-challenge/` from the
node's `/var/www/termit/acme` or the server's `/var/www/termit/mn-acme` according to `Host`; no second
ACME listener exists.

**Install order.** The installers stay separate (`mn.sh`, `uv.sh`) and either order works. When the
second role is installed it detects the first and enters co-located mode automatically:

- **Node first:** `mn.sh` runs `termit-mn init`, which writes `behind_nginx: true`,
  `listen: 127.0.0.1:9443`, its own `acme.challenge_webroot` and, unless `--decoy-template` names one,
  the other decoy archetype. Starting `termit-mn` puts `termit-mn.conf` in nginx, obtains the
  server's certificate through the shared `:80` challenge listener, and listens on loopback.
- **Server first:** its standalone `:443` listener is moved behind nginx by the node's `colocation`
  step (`termit-uv init`): the server configuration gains the loopback listen and webroot, the server
  restarts, writes its own vhost and yields the public ports. A node installed after a server keeps
  its own vhost, identity and certificate.

The node's preflight refuses a co-located init while a leftover `inet termit_mn` table is applied:
remove it with `termit-mn firewall off` or `nft delete table inet termit_mn` first.

A check that leaves from this box is a self-check, not evidence that the node is reachable from
outside. For a co-located node configure `prober.vantage` with a peer on another network
(`docs/IMPLEMENTATION_PLAN.md` §5.2.4); a peer's `ok` overrules a local failure while no answer
changes nothing, and `termit-mn status` names the delegation.

**Firewall and guards.** `termit-uv firewall on` owns the single `inet termit_uv` table; on a combined
host `termit-mn firewall on` refuses and points at `termit-uv firewall on`, and no `inet termit_mn`
table is created. Both guards write into the node table's shared ban sets (the node guard reconciles
the union of both `bans.json` records), and loopback is never banned. The table keeps `:22`, `:80` and
`:443` open (plus configured UDP ports), so ACME on `:80`, the API behind nginx and the admin unix
socket are not cut.

**Lifecycle and backups.** `termit-mn update` restarts only `termit-mn`; a node update leaves the
server alone. `termit-mn uninstall` removes only the server's units, `termit-mn.conf` and any old
`inet termit_mn` table; without `--purge` the configuration, database, certificates, ACME webroot and
service user stay, and `--purge` removes them as well. `termit-uv uninstall [--purge]` removes only the
node's. The stock nginx vhost returns only when no Termit vhost remains, and nginx keeps running. Keep
two backups: `termit-mn backup` for the registry
(the archive includes the master key — without it no pair credential can be derived) and a node
snapshot of `/etc/termit/uv`, `/var/lib/termit/uv` and the node's certificate files. The master key
never goes into the node's archive.

## 4. Install a node

The bootstrap script resolves a release, verifies its checksum, installs the binary and then lets
`termit-uv init` do the work. It never installs an unverified binary — and it is a file you keep, not
something piped from a branch:

```bash
termit-mn invite create --note "node1" --uses 1
# prints the code once, and the line to hand over:
#   sh uv.sh --mn https://mn.example.com/6rfjdqfn5nno --invite ABCD-EFGH-IJKL
#   for: node1

# on the fresh node, as root
apt-get update && apt-get install -y wget   # only when the image has neither
wget -q https://github.com/shogun-kub/termit/releases/latest/download/uv.sh
sh uv.sh \
  --domain node1.example.net --email you@example.com \
  --mn https://mn.example.com/6rfjdqfn5nno --invite ABCD-EFGH-IJKL
```

`deploy/install/uv.sh` is that script. If a management server is already installed on the same host,
`termit-uv init` detects it, moves it behind nginx on loopback and shares `:80/:443` (§3.5). Flags
worth knowing:

| Flag | Effect |
|---|---|
| `--version` | the release to install, `vX.Y.Z` (a release tag, `v0.8.2` for example) or a `vX.Y.Zp1` build; **the newest published release by default** — `releases/latest` is followed for the tag, so a pre-release is never picked by accident |
| `--base-url` | release directory: an `https://` URL, a `file://` URL or a local path (a mirror, or a USB stick); a local one needs only `cp`, but it cannot answer "newest", so `--version` is required |
| `--checksum-file` / `--sha256` | verify against a local `SHA256SUMS` or an explicit digest, for a private build |
| `--no-warp` / `--warp selected --warp-selected …` | the WARP decision (`all` is the default) |
| `--mn URL` | the management server, prefix included; written to `mn.url` by `init` and used by `enroll` |
| `--no-enroll` | install and converge, skip enrollment |
| `--wizard` | install the binary, then run `termit-uv wizard` instead of converging from the flags |
| `--dry-run` | verify the download, then run `termit-uv init --dry-run` without installing anything |

Re-running the script **is** an upgrade: the binary is replaced and `termit-uv init` converges the
rest, keeping the identity, the Xray path and the certificate. Without `--version` it takes the newest
release, so an upgrade is `sh uv.sh --no-enroll`; `--version vX.Y.Z` installs exactly that one, which is
also how a node that must not move is kept where it is. The invite code is passed on the command line and
is visible in `ps` for the duration of the run; revoke it afterwards if that matters
(`termit-mn invite revoke`).

An installed node also has its own way to move, and it is the one that follows the mesh rather than the
release feed:

```bash
termit-uv upgrade --check    # what a run would install; downloads nothing
termit-uv upgrade            # the version the server reported at the last sync
termit-uv upgrade --to vX.Y.Z   # or exactly one, when the operator decides
```

The default target is `server_version` from the last sync — what `termit-uv status` prints as `server:`
— never `latest` and never a `vX.Y.ZpN` build: a node follows its server (`DESCRIPTION.md` §13.2). The
digest is checked against the release's `SHA256SUMS`, the binary is written beside the running one, the
old file is kept as `termit-uv.prev`, and the **new** binary then runs `init --config <the same file>`;
a converge that fails puts the previous binary back. A converge that succeeds is followed by the same
**new** binary's `sync --config <the same file>`, so the server records the new build and transport set
at once and the node's schedule moves with it; a sync that fails is reported and leaves the new release
in place (run `termit-uv sync` when the server is back). `--release-base` points at a mirror, and the
menu's Node group says when there is nothing to install.

If you would rather be asked than remember flags, the wizard is the same installation with questions —
`sh uv.sh --wizard` installs the binary (the newest release, or the one `--version` names) and hands over
to it:

```bash
termit-uv wizard
```

The first question is the language (`ru` or `en`, Russian by default) because the menu and the page of
client links are written in it; then the domain, the contact address, the ACME directory (empty for the
public one, then the question whether to verify a private CA's certificate), the masking site, the egress
mode, whether to serve the QUIC transport on UDP/443 (off by default), whether to harden the node
(unchecked — see below), the invite code and the management server URL. It
then runs the same `init` with the same flags. Answers are kept in `wizard.yaml` beside the configuration,
so an interrupted run continues where it stopped and `Enter` accepts what is already there (`--fresh`
forgets them). On an installed node it asks nothing: it runs the pipeline in dry-run mode and, when every
step reports its effect present, prints the status and exits — unless the registration never finished, in
which case the kept code is spent and the enrollment retried. An installed node behind this build is the
third case — the wizard names it and tells the operator to run `termit-uv init`, because converging is
init's job and doing it from a questionnaire would hide the upgrade. The last thing a fresh install prints
is the address of the [page with every link](#80-one-page-with-every-link).

Without the script, the two commands it wraps are:

```bash
install -m 0755 termit-uv /usr/bin/termit-uv
termit-uv init --domain node1.example.net --email you@example.com \
  --mn https://mn.example.com/6rfjdqfn5nno
termit-uv enroll --invite ABCD-EFGH-IJKL
```

`termit-uv init` runs one pipeline of steps, in this order, and every step is idempotent:

| Step | What it does |
|---|---|
| `preflight` | root, Debian version, systemd, architecture, clock, free ports, DNS, ACME reachability, `/dev/net/tun`, disk, memory, `apt` |
| `user` | creates the unprivileged `termit` user |
| `dirs` | `/etc/termit/uv`, `/var/lib/termit/uv`, `/var/www/termit` |
| `packages` | installs `nginx`, `ca-certificates`, `curl` |
| `warp` | registers the node's WARP identity for the in-core tunnel; with `--warp-transport proxy` installs and connects `cloudflare-warp` instead, with `usque` installs the MASQUE sidecar and its relay (skipped when WARP is off) |
| `xray-binary` | downloads the pinned release, verifies its SHA-256, installs it |
| `identity` | generates the node's UUID, XHTTP path and decoy seed **once** |
| `decoy` | generates the site |
| `xray-config` | writes the core config, checks it with `xray -test` |
| `web` | writes the vhost, checks it with `nginx -t` |
| `units` | writes and enables the three units and the timer |
| `certificate` | issues the certificate over HTTP-01 through the webroot |
| `start` | starts the core, nginx and the agent, and verifies they stay up |
| `warp-egress` | fetches the Cloudflare trace through the node's own tunnel and says where it came out; a warning, never a failure |

The QUIC transport and the MASQUE sidecar add their own steps between these (`hysteria-binary`,
`hysteria-config`, `usque-binary`, `usque-register`) plus the step that retires them when the
configuration stops asking for them; they exist only while it does.

Useful flags: `--dry-run` (report, change nothing), `--only <steps>` / `--skip <steps>`,
`--no-warp` (opt out of WARP), `--warp selected --warp-selected a.example,b.example`,
`--warp-transport wireguard|proxy|usque`, `--hysteria` / `--no-hysteria` (the QUIC transport, §14),
`--xray-download-base` (a mirror, a `file://` URL or a local path), `--acme-ca` (a non-production
directory, for a lab), `--harden` (turn on the host firewall and the ban engine in the configuration).

`--harden` configures; it does not apply. It sets `security.firewall.enabled` and
`security.guard.enabled`, which installs the guard's unit and makes `status` say what is left to do, and
the table is still your `termit-uv firewall on` — the one command that undoes a mistake five minutes
later (§13.2). The wizard asks the same question, unchecked, and passes the same flag; no install puts a
table on a host while nobody is watching. To undo the configuration: `termit-uv init --harden=false`.

Preflight is the place to read when something is wrong; it prints one line per check with a hint:

```
  root      ok    running as root
  ports     ok    :80 and :443 are free
  dns       ok    node1.example.net → 203.0.113.7
  tun       ok    /dev/net/tun is missing, which the wireguard transport does not need
  disk      ok    8.6 GB free on /var/lib/termit/uv
```

Then enroll:

```bash
termit-mn invite create --note "node1" --uses 1     # on the MN, prints the code
termit-uv enroll --invite ABCD-EFGH-IJKL           # on the node
```

`termit-uv enroll` registers the node, stores the agent key and the subscription token in the state file
(`0600`, never printed again) and runs the first sync. In `invite+approval` mode the answer is
`state: pending`, and the node joins the mesh only after:

```bash
termit-mn uv approve node1.example.net
```

Check both ends:

```bash
termit-uv status            # identity, certificate, peers, warp line, last install steps
termit-uv doctor            # three groups — host, node, tunnel — each with a tally, then one verdict
termit-mn uv show node1.example.net   # state, last probe, last self-check, state history
```

## 5. The daily cycle, and how to watch it

The agent owns the node's clock. It wakes at the server-given `next_sync_after` plus a stable
per-node jitter (ten minutes at most), and runs:

1. a **local self-check** — the proxy port, the API port, the certificate window, WARP;
2. a **sync** — report the self-check and the current leaf fingerprint, receive the peer set;
3. **reconciliation** — the core's client set is updated, hot (Xray API) first, with a validated
   restart as fallback and rollback on failure.

A failed cycle does not hammer the server: one that could not reach it, or could not apply its answer,
is retried on a 5 min → 1 h backoff, while a refusal — the server answered and said no — waits out the
normal interval instead. The node's state is the server's probe to decide, not the agent's.

**Between the cycles the agent polls the mesh.** It wakes every fifteen minutes — `policy.mesh_poll` in
`/etc/termit/mn/config.yaml`, which the server hands to the node in its sync policy — and reads
`{prefix}/healthz`, which carries `mesh_generation`, a digest of who is in the mesh and in what shape.
When the digest differs from the one the last sync applied (a node joined, left, was blocked, moved or
came back), the agent reconciles at once instead of waiting for its scheduled time: a fresh node
appears in the rest of the mesh within one interval. The poll needs no credential and names nothing, and
a poll it cannot read changes nothing — the scheduled cycle will report the outage with its backoff.
**`mesh_poll: 0` turns the poll off**: a node then learns about a join at its next scheduled sync, and
the node makes no request between cycles at all. The default is fifteen minutes.

To run one cycle by hand:

```bash
termit-uv agent --once
termit-uv sync --check      # report drift, change nothing, exit 4 when the node differs
termit-uv sync              # reconcile now
```

What to watch:

```bash
systemctl status termit-uv-agent termit-xray nginx termit-uv-renew.timer
journalctl -u termit-uv-agent -u termit-xray -n 50 --no-pager
termit-uv status
termit-mn status                    # server, prober, queue, certificate, nodes
termit-mn uv show node1.example.net # state history and the last ten checks
termit-mn check now node1.example.net   # one cycle, on demand
```

`termit-mn uv show` ends with a check series, newest first, with both kinds in it:

```
checks (newest first):
  2026-11-10 14:30  probe  ok
  2026-11-10 13:32  probe  ok
  2026-11-10 11:17  self   ok
```

A probe that fails while the node's own `self` row passes is a path problem between the server and the
node; the two rows are why both kinds are kept.

Logs are structured and go to stderr, which means the journal. Identifiers are logged; credentials,
keys and UUIDs are not.

### 5.1 A second vantage for a node this server cannot reach

A check that times out is a verdict: after `policy.block_after_failed_cycles` cycles the node is blocked,
even when the path between this server and that node is the broken part. That happens for real — a node
co-located with its server behind hairpin NAT (`IMPLEMENTATION_PLAN.md` §5.2.3), or one provider's path to
one node failing while every other node is fine.

The fix is one peer on another network asked what it sees. It is a delegation, not a federation: only the
home server decides and writes state, and the peer never touches the registry.

```yaml
# /etc/termit/mn/config.yaml
prober:
  xray_binary: /usr/local/lib/termit/xray
  url: https://cp.cloudflare.com/generate_204
  vantage:
    peer: mn2                       # a name from mesh.peers
    domains: [node1.example.com]    # the nodes it is asked about
```

The list of domains is explicit on purpose: the delegation hands the peer the ability to connect to a node
it does not own (the probe credential, the secret path, the pin), and a rule that inferred it would hide
which node is delegated to whom. The call uses the mesh credential replication already carries, so there is
no second secret to mint or rotate. `termit-mn` refuses to start with a peer that is not in `mesh.peers`, an
empty list, or something that is not a domain.

**How the answers combine** — the same rule the retry aggregation uses, extended to vantages:

| this server | the peer | verdict |
|---|---|---|
| ok | — | ok; the peer is not asked at all |
| failed | ok | ok — another network reached it, so the node serves |
| failed | failed | failed; every observation that concluded said the same |
| failed | no answer | failed on this server's own evidence, as before |
| unknown | any | unknown; nothing moves |

A peer that is down, has no prober, or answers from a cycle that has already passed contributes nothing:
`termit-mn uv show` then names no vantage, and the node keeps its state. `uv show` prints the vantage when
one answered — `last probe: … ok via mn2` — so an `ok` this server did not produce cannot be mistaken for
its own.

`termit-mn status` prints the delegation itself — `vantage: mn2 for node1.example.com`, or
`vantage: none — a node only this server cannot reach stays unreachable` — so an operator looking at a
node's failure knows whether a second pair of eyes was ever configured for it. The line is configuration,
not liveness: whether the peer is answering right now is in `uv show` and the check history. `/metrics`
then counts what a peer answered under `termit_mn_probe_vantage_total{vantage="mn2"}`, so a delegation
that stopped producing verdicts is visible on a dashboard instead of only in a journal.

## 6. Egress: WARP

WARP is **on by default** (`warp.mode: all`). The reason is in the design: an application on a client's
device asks "what address am I coming from?", and a node that answers with its own address is a node
that can be found and blocked. Proxied traffic leaves through Cloudflare's network instead; the node's
own traffic (SSH, the decoy, ACME, the agent) never does.

```bash
termit-uv warp status             # mode, the transport's own state, and where a real fetch came out
termit-uv warp status --json
termit-uv warp mode off           # opt out: traffic exits from the node's address
termit-uv warp mode all           # the default
termit-uv warp mode selected --selected example.com,api.example.org
```

`termit-uv warp mode` rewrites the route, re-runs `xray -test`, restarts the core if it is running and
restarts the agent, because a running agent holds the configuration it read at start. `termit-uv status`
shows the result:

```
warp:         all, on (via 104.28.1.1 (AMS))
```

Values you may see for the state: `on` (traffic exits through WARP), `direct` (WARP is down and
fail-open sent traffic out from the node's address), `blocked` (`warp.fail_open: false`: traffic is
being refused rather than exposed), `off`, `not-installed` (there is no identity: the node was installed
with `--no-warp`), `unavailable` (the host cannot run the chosen transport at all — on `proxy`, no
`/dev/net/tun` or no package for the architecture) and `unknown` (the self-check could not tell).
`not-installed` and `unavailable` are states, not errors: `termit-uv warp status` reports them and
exits 0.

Fail-open is a routing decision inside the core, not a configuration rewrite: an `observatory` probes
WARP every 30 s through the tunnel, and a `balancer` with `fallbackTag: direct` sends new connections
direct while WARP does not answer. Recovery is equally automatic. With `fail_open: false` the route
names the WARP outbound directly, so the node fails closed instead — the right choice for an owner who
would rather lose connectivity than expose the address.

### 6.1 The transport: WireGuard inside the core, the proxy, or the sidecar

`warp.transport` decides where the tunnel lives. `wireguard` is a WireGuard outbound inside the core —
one process, no package, no loopback port — and it carries UDP as well as TCP. `proxy` is the older
path, still opt-in: `warp-cli` in proxy mode, a SOCKS5 listener carrying TCP only, with UDP going direct
and `warp status` saying so. `usque` is the third: the MASQUE client runs as a pinned sidecar
(`termit-usque.service`, user `termit-usque`, loopback SOCKS5 on `127.0.0.1:40002`), and because that
listener associates UDP, both protocols reach WARP without the core speaking MASQUE and without a host
route. The core does not dial the sidecar directly: `termit-usque-relay.service` (`termit-uv warp-relay`) listens on
`127.0.0.1:40001` and forwards each association from the very port of the control connection it opened,
because usque refuses a datagram that does not come from it and the core's SOCKS client does not reuse
the port. It exists for the day Cloudflare's client cannot carry UDP, and for the day MASQUE is the only
door: the core's outbound is a SOCKS hop either way, so switching between `proxy` and `usque` changes the
sidecar, not the routing. Registering the device accepts Cloudflare's terms of service on the operator's
behalf (`usque register --accept-tos`), the same acceptance a `warp-cli` registration already makes; an
install has no stdin to answer the prompt with.

```bash
termit-uv init --warp-transport wireguard   # registers the node, writes the identity, applies it
termit-uv warp status                       # mode, transport, and where traffic really leaves
termit-uv warp rotate                       # a new WARP identity, deliberately
```

A configuration written before the key existed reads as `proxy`, and nothing migrates it silently: the
next `init --warp-transport wireguard` registers the node and applies the new route. Switching back is
the same flag with `proxy`, which reinstalls `cloudflare-warp` and restores the split route. The identity
is `/var/lib/termit/uv/warp.yaml`, `0600`, written once — a re-run of `init` reuses it, and `uninstall
--purge` removes it with the rest of the state.

**The tunnel carries one address family.** `warp.family` is `ipv4` (the default) or `ipv6`: the document
keeps the tunnel address of that family and gives the peer that family's default route. Destinations of
the other family are **refused**, not routed direct: they cannot go through a tunnel that does not carry
them, and sending them direct would put the node's own address on the wire — the identifier the tunnel
exists to hide. A client sees a connection that fails and can report it; what it never sees is an address
it did not ask for. The cost is named: a service reachable only over the untaken family does not work
through the node, which with the default family means IPv6-only services. IPv4 is the default because
Cloudflare's IPv6 egress is what large services tend to mark as unsafe, and because a provider's own IPv6
is not something the node can fix. The health probe fetches an address of that family for the same
reason: a dual-stack name resolves to IPv6 on most hosts, and a tunnel that carries only IPv4 would fail
every probe and fall back to direct.

**`warp.family` is a `wireguard` setting.** The MASQUE sidecar is dual-stack and takes no family flag: a v6
destination goes through the tunnel over IPv6 and exits at Cloudflare's v6 address. That is not the node's
own address and so not the leak this section closes, but it is not "refused" either — `warp status` shows
the address Cloudflare saw, which names the family actually used. Setting `warp.family: ipv6` on a `usque`
node is refused at load time (`warp.family only applies to the wireguard transport`); the default `ipv4` is
accepted and means nothing.

A domain is not matched by these rules — the node's document resolves names in the outbound — so the
refusal covers destinations that arrive as an address, which is what a client that resolved AAAA sends.
Nothing in the node chooses to send IPv6 traffic out; a client that needs an IPv4 path for a v6-only name
must be configured for it on the client side.

```bash
termit-uv init --warp-family ipv6   # exit through Cloudflare's IPv6 instead
termit-uv warp status               # the address Cloudflare sees has the family in use
```

**A tunnel that has run for hours is restarted on a schedule.** `warp.restart_every` (off by default)
writes `RuntimeMaxSec=` into the unit that carries the tunnel: the core's (`termit-xray.service`) on
`wireguard`, where a restart re-establishes the WireGuard handshake and every proxied connection
reconnects; the sidecar's (`termit-usque.service`) on `usque`. Both age — after an idle period the first
request through the tunnel can take seconds — and a fresh process bounds the damage to one restart rather
than an evening of slow pages. Nothing else restarts: the relay, the certificates and the core keep their
state on `usque`, `fail_open` covers the seconds the tunnel is down with direct egress, and a negative
value is refused at load time, as is the key on `proxy`, which has no unit of its own.

The sidecar also runs with `--always-reconnect`, so a tunnel lost while it was idle is rebuilt on the spot
instead of answering every request from a dead connection until something restarts it.

**Registration is a warning, not a gate.** Cloudflare's API is unreachable from whole networks — in
Russia the range is routinely blocked — so a node that cannot register still installs: the step reports
the reason, the core is written with direct egress, and the run succeeds. `termit-uv warp status` and
`termit-uv doctor` say the exit is direct until `termit-uv init --only warp` succeeds on a network that
can reach Cloudflare.

**The install ends by checking the exit.** When WARP is on and the node is registered, the last step
(`warp-egress`) fetches Cloudflare's trace through the node's own tunnel and reads the address it came
from. A tunnel that is configured but carries nothing is the failure this project exists to avoid, and
registration succeeding does not prove the tunnel works: the API answers over HTTPS while the WireGuard
endpoint can be filtered. A wrong or failed answer is a warning naming the address, never a failed
install — the node is a working node, it is just exiting directly.

If the host cannot run WARP — no `/dev/net/tun` or no package for the architecture, both of which only the
`proxy` transport needs — `termit-uv init` and `termit-uv warp mode` say so with the exact reason and the
node keeps working with direct egress. Nothing is silently
degraded, and `termit-uv uninstall` disconnects the tunnel it left behind.

A node behind a network that filters the WireGuard endpoint does not need a different release:
`termit-uv init --warp-transport proxy` puts it back on the 0.3.x path, where the tunnel is Cloudflare's
own client over HTTPS. The transport is a per-network decision, not a per-version one — the `0.4.0`
production pass found one node of two in that position.

### 6.2 Refusing BitTorrent

`security.bittorrent_block: true` makes the core look at the first bytes of every connection and
blackhole the ones it recognises as BitTorrent. It is off by default and it is not part of the firewall:
it lives in the generated core configuration, and sniffing costs a little CPU on every connection.

```yaml
security:
  bittorrent_block: true
```

Re-run `termit-uv init` (or wait for the daily cycle) and the rule is regenerated into the config; the
core is reloaded the same way any config change is — hot update first, validated restart second. To
undo it, set the key back to `false` and re-run.

Two properties are deliberate and easy to "improve" by accident: `routeOnly: true` keeps the
destination the client asked for (without it a sniffed HTTP `Host` replaces the address and the tunnel
dials a name the node resolves), and `destOverride` stays empty (BitTorrent is classified whether or not
a protocol is listed, so listing `http`/`tls`/`quic` buys nothing and parses every connection).

The block sits on `protocol: bittorrent` in the routing table, before the egress rules, so it applies
whatever the WARP mode is. It cannot be checked from a script: the way to verify it is to run a real
torrent client through the node and watch the handshake die while a normal HTTPS request through the
same client still works. The generated document itself is covered by
`internal/uv/xray/testdata/xray-bittorrent.json` and accepted by the pinned core (`xray -test`).

## 7. Certificates

Both sides use ACME HTTP-01. A node answers the challenge through the nginx webroot it already
serves — Termit never opens a second public port for it — and the MN binds `:80` only while an order is
in flight (`acme.challenge_listen`).

On a node:

- `termit-uv-renew.timer` runs daily with up to an hour of jitter, `Persistent=true`, and calls
  `termit-uv renew-cert`. It renews when the certificate is inside `acme.renew_before_days` (default 30) of
  expiry, reloads nginx and leaves the core alone (it speaks plaintext behind nginx).
- `termit-uv renew-cert` runs the same check on demand; `--force` replaces a healthy certificate, which is
  what a drill or a recovered CA wants.
- Nothing is written until the CA returns a chain: a failed renewal keeps the old certificate
  serving, and `termit-uv status` reports the last run as failed with the failing step. `termit-uv doctor` fails
  below 0 days and warns below 14.
- The agent reports the new leaf on its next sync; the server follows the pin, so a renewal does not
  break the probes.
- Issuance is refused while the domain does not resolve to this host: the CA's fetch could never
  complete, and five failures block the name for an hour. `termit-uv doctor` shows the same `dns` check,
  and `termit-uv init` stops on it before the certificate step runs. A node behind a proxy or a NAT
  port-forward — where the name points elsewhere on purpose — declares it once:

  ```yaml
  acme:
    allow_remote_ip: true
  ```

  With it the check is a warning, and reaching the node through that address becomes the operator's
  promise: whatever answers the A record must forward `:80` (the challenge) and `:443` (the service).

On the MN, `termit-mn serve` issues a certificate at startup if it is inside `acme.renew_before_days`, then
re-checks every six hours. A renewal replaces the files and the running server serves the new pair on
the next handshake — no restart, no window where the old one is already gone:

- Nothing is written until the CA returns a chain, so a failed attempt leaves the current certificate
  serving. The failure is logged (`certificate renewal failed; the current certificate stays in
  service`) and retried six hours later.
- `termit-mn status` and `termit_mn_certificate_expiry_timestamp_seconds` read the certificate from disk, so a
  renewal is visible immediately rather than after the next restart.
- The renewal needs `:80` for the HTTP-01 challenge. If something else on the host holds it, the
  attempt fails and is logged; the certificate keeps serving until that is fixed.

To move a deployment off production Let's Encrypt (a lab, a private CA with an ACME endpoint):

```bash
termit-uv init --acme-ca https://acme.lab.example/dir --acme-skip-tls-verify   # lab only
```

`--acme-skip-tls-verify` is reported by `termit-uv doctor` for as long as it is on. Run `termit-uv doctor` after
changing anything about the CA.

## 8. Clients, devices and subscriptions

The owner's own devices are **local users** on the node: they are written into the core config and
never sent to the MN.

```bash
termit-uv device list
termit-uv device add --label phone        # prints the new device's vless:// URI
termit-uv device remove phone
termit-uv uri                             # this node's own URI, for the default device
```

### 8.0 One page with every link

Handing out links one `termit-uv uri` at a time is fine for a shell and awkward on a phone, so the node can
also serve a page that collects them:

```bash
termit-uv options            # re-render it and print the address (init and sync already created it)
termit-uv options --rotate   # new address; the old one answers 404
```

`https://<node-domain>/<32 hex characters>/` shows this node's own device, every local device, every mesh
peer the subscription describes, and the two subscription forms, each with a copy button and — for the links
— a QR code the phone's camera can read. The code is drawn in-process by `internal/uv/options`: no encoder
service and no CDN, because the page must reference no external host and the credentials must not leave the
node. It is the same secret as the text, so a screenshot is a leak in exactly the way a copied link is. It is
a **static file in the decoy site's tree**, so nginx needs no new location, and the consequences are worth
knowing:

- The path is generated once and lives in the state file (`options.token`), not in the configuration;
  `termit-uv status` prints the address, so it can be found again months later.
- Anyone with the address sees the same links — the model is the subscription token's — so the page
  carries `noindex`, is served with the site's own headers, and is only as safe as the browser history it
  ends up in.
- `init`, `renew-site` and `sync` re-render the page when it exists, because the decoy step rewrites its
  whole tree and the peer set moves under it. None of them *creates* one: a node whose owner never asked
  for a page stays without one.
- The page is built from what the node can see. With the management server unreachable it says so and
  shows the local device only — exactly when a link is worth having.
- The node's own entries carry the fragmentation it configured (`happ_fragment`), the mesh entries carry
  the server's: set both to the same value and the page speaks with one voice. A link carries every
  dialect at once, because the owner copies it without being asked which client they run: Happ reads
  `fragment=…`, `podkop-engine` and the patched sing-box builds read `sb.tls.fragment=1` and
  `sb.tls.record_fragment=1`. A fresh node writes `proto.DefaultHappFragment`; a configuration that
  predates the key keeps its links plain, and `init --happ-fragment ""` turns all three off deliberately.
- The page is written in the configured language (`locale: ru` or `en`, Russian by default), as are both
  menus — but only where the console can show Cyrillic: on a C or latin-1 locale the menus fall back to
  English, because a screen of question marks is worse than English. The page never falls back, since a
  browser always has the glyphs, and this node's own device appears once, under "this node", not again in
  the mesh list it also belongs to.

The subscription is the mesh view: one URL per node, containing that node's own profile plus every healthy
peer, with a **pair credential** per peer — valid on that pair and nowhere else.

```bash
termit-uv status                    # shows this node's subscription URL
termit-mn sub rotate node1.example.net --domain mn.example.com   # new token, old one stops working
```

- `https://<MN>/sub/<token>` — base64 of one `vless://` URI per line. This is what a client's
  "subscription URL" field wants.
- `https://<MN>/sub/<token>/json` — the same peers as a sing-box profile with a selector, a `direct`
  outbound and private ranges kept direct.

Both are stable for a given peer set and carry an `ETag`, so a caching client costs one `304`. Rotating the
token revokes a client that should no longer see the mesh; it does not touch the node's own devices, which
never leave the box.

Fragmentation is the one client-side defence that costs nothing on a path that does not need it: the same
handshake, in more pieces. It is stated three ways because clients differ in where they can be told:

```yaml
subscription:
  fragment: false                            # sing-box profile: split across TCP segments
  record_fragment: true                      # sing-box profile: split across TLS records
  happ_fragment: "100-200,1-3,tlshello,6"    # Happ: the per-link fragment= parameter
```

A fresh `termit-mn init` writes that: fragmentation on, because the paths this project is deployed against
freeze a plain ClientHello often enough that it should not depend on somebody remembering a switch. A
configuration written before these keys existed keeps whatever it says — the loader never adds them — so an
installed server changes only when its operator asks:

```bash
termit-mn init --record-fragment --happ-fragment 100-200,1-3,tlshello,6   # on
termit-mn init --no-fragmentation                                        # off, all three
```

The two booleans reach both documents, because the same client may take either. In `/json` they add
`tls.fragment` and `tls.record_fragment` — never by writing `false`, because sing-box validates strictly
and refuses a field it does not know. In the plain list they appear per link as `sb.tls.fragment=1` and
`sb.tls.record_fragment=1`, the spelling `podkop-engine` reads from a URI; a client that does not know a
parameter ignores it, so one list serves Happ and podkop alike (`podkop-engine` r13 knows both). Enable
`record_fragment` when connections hang right after the handshake starts, or when the same profile works
from one network and not another: on a path recorded in `podkop-engine`'s notes that froze every Chrome
ClientHello, 0 of 15 connections got through without it and 15 of 15 with it.

`happ_fragment` is a different mechanism: Happ reads the value from the link itself, so the plain base64
list carries it and a phone needs no setting at all. The value is Happ's `length,interval,packets[,maxSplit]`,
appended as a custom parameter before the label, where a client that does not know it ignores it and
`ParseVLESSUrl` still round-trips. The fourth field is the one that matters: it bounds the number of pieces
and therefore the delay. Measured with Happ's own ping against these two nodes — 769 ms without
fragmentation, 446 ms with `300-500,1-5,tlshello`, 464 ms with `100-200,1-3,tlshello,6`. The fragmented
handshake came out *faster*, because the plain ClientHello was paying for a first packet that never arrived.
Leave the bound off with a small length and the reverse happens: Happ's documentation example
`1-10,5-20,tlshello` cuts a ~700-byte handshake into 70–1500 pieces with 5–20 ms between them, measured at
more than five seconds on the same profile.

The server never looks at any of these, so a node needs no reconfiguration; the value only ever
changes the text a client downloads.

### 8.1 Which clients can use the profile

The profile is VLESS + **XHTTP** (`mode=packet-up`) + TLS, and XHTTP is not a transport every client
has. Check the core, not the store listing:

| Client | Core | Works |
|---|---|---|
| Happ, v2rayNG, v2rayN, NekoRay, FoXray | Xray | yes |
| podkop + `podkop-engine` r11 or newer (OpenWrt) | sing-box with the XHTTP transport patched in | yes |
| Hiddify, Streisand, sing-box itself | sing-box | no — no XHTTP transport upstream |
| Husi | sing-box fork | partial; its XHTTP client is not interoperable with Xray's inbound |

**A node with the QUIC transport has a second link per entry**, `hy2://user:password@domain:443?sni=domain`
labelled `(QUIC)`, and the JSON subscription form carries a `hysteria2` outbound with the same tag. The
user name and password are derived from the same credential the `vless://` link carries, so the two links
are interchangeable credentials for the same node, not two accounts. Any client that speaks Hysteria2 can
use it — the podkop family, Hiddify, NekoBox, the reference `hysteria` client — but it needs UDP/443 to
reach the node, which is the point and also the catch: a network that blocks QUIC or UDP makes that link
useless while the TLS profile keeps working. Points to remember: `hy2://` carries no XHTTP path and no
fragmentation parameters, so a client that applies the profile's fragmentation to it is doing nothing
useful; and the label suffix is the only difference between the two lines, which is what makes them easy
to tell apart in a client's list.

A client without XHTTP does not report "unsupported transport": it falls back to plain VLESS over TLS,
the node answers its request with an HTTP `400`, and the client's VLESS reader reports the first byte
of `HTTP/1.1` as a version — `unknown version: 72` (`72` is `H`). Treat that message as "wrong client",
not "broken node".

Happ's per-server ping is not a health check for this profile. It reports "Ошибка TLS-рукопожатия"
while the tunnel carries traffic, because it probes something other than the secret path (a fixed
health-check URL, or the path without the XHTTP handshake). Judge a profile by a real request —
`https://www.cloudflare.com/cdn-cgi/trace` answering with `warp=on` — and leave the ping alone. The
same warning applies to any client that shows a synthetic latency number instead of moving data.

The subscription's `/json` form is a sing-box profile, so it is only useful to the builds that have
XHTTP: stock sing-box rejects the `xhttp` transport it declares.

The URIs carry `fp=firefox`, an `extra` block with `xPaddingBytes` and `xmux`, and no `alpn`. `fp` is a
client-side uTLS fingerprint the node never inspects; `firefox` is the measured choice because a `chrome`
ClientHello is frozen on some consumer paths when several connections open to one host at once.
`xPaddingBytes` pads each request so its size is not a constant, at a few hundred bytes per POST. `xmux`
reuses one connection for many proxied connections — measured through the node's nginx hop, 20 proxied
connections took 1 TCP connection with it and 5–8 without — which matters on a lossy path, where every
new connection is another chance to lose a handshake. No `alpn` is offered because the transport is
HTTP/1.1 on the wire: nginx terminates TLS and forwards HTTP/1.1 to Xray.

## 9. Node lifecycle operations

Every one of these is audited on the server.

| Goal | Command | Notes |
|---|---|---|
| list nodes | `termit-mn uv list` | state, failed cycles, last seen, agent version |
| inspect one node | `termit-mn uv show <id\|domain>` | state history, last probe, last self-check |
| admit a pending node | `termit-mn uv approve <node>` | `invite+approval` mode |
| reject a pending node | `termit-mn uv reject <node>` | becomes `removed`; credentials stop working |
| block a node | `termit-mn uv block <node> --reason "…"` | operator override, audited |
| unblock a node | `termit-mn uv unblock <node>` | operator override; the node keeps its credentials |
| remove a node | `termit-mn uv rm <node>` | `removed`; it disappears from peers' sets |
| delete the record | `termit-mn uv forget <node>` | only after removal; erases the credentials |
| read a node's agent key | `termit-mn uv agentkey <node>` | for an owner who lost it; does not break the node |
| replace a node's agent key | `termit-mn uv reissue <node>` | the old key stops working immediately; the new one is shown once |
| check now | `termit-mn check now <node>` or `termit-mn check now --all` | one cycle, on demand |
| tune the schedule | `termit-mn policy set check_interval 12h` | runtime override; `policy show` lists the keys |
| tune the grace | `termit-mn policy set block_after_failed_cycles 4` | how many consecutive failed checks block a node (1–30, default 2 = one grace check); attempts inside a cycle count once |
| change the enrollment rule | `termit-mn invite policy --mode invite\|invite+approval\|open` | edits `enrollment.mode` in the YAML, comments intact, validated before the write; the running server keeps the old rule until `systemctl restart termit-mn`. `open` needs `--force` |
| **update the server** | `termit-mn update --check` then `termit-mn update --apply` | backs the registry up first, then the newest published release, verified, swapped, `termit-mn` restarted; rolls the binary back if the restart fails, and the archive is the rollback if the database moved forward (§3) |
| **uninstall the server** | `termit-mn uninstall [--purge] [--dry-run]` | removes only the server's units, `termit-mn.conf` and any old `inet termit_mn` table; without `--purge` configuration, database, certificates, webroot and user stay, and `--purge` removes them; on a combined host the node keeps serving and the stock vhost stays parked (§3.5) |
| **update a node** | `termit-uv upgrade` (on the node) | installs the build the server reported (`termit-uv status` prints it as `server:`), verifies it, keeps `termit-uv.prev`, converges and syncs with the new binary; `--check` reports only, `--to vX.Y.Z` names a release (§4) |
| **node blocked itself** | `termit-uv unblock` (on the node) | Scenario B: the server re-verifies DNS and the tunnel before re-admitting |
| **node moved host** | `termit-uv migrate --relocate --domain new.example.net` | Scenario C |
| **node rebuilt, state lost** | `termit-uv init --relocate --agent-key-file <file>` then `termit-uv migrate --relocate` | reuses the record; mints a new identity |

Two overrides are worth understanding before you use them:

- **`block` and `unblock` are the operator's word against the prober's.** An operator block is not
  undone by a passing check: the node stays blocked until `unblock` (or the node asks with
  `termit-uv unblock`, which re-runs the checks). This is deliberate — otherwise a flapping check would
  flap the mesh.
- **`reissue` rotates the agent key, not the pair credentials.** The node must be given the new key:
  a running node cannot pick it up by itself, so the usual path is `termit-uv init --relocate
  --agent-key-file` on a box whose state is being rebuilt, or `termit-uv enroll --force` (which consumes an
  invite and creates a new record). Reissuing is for a key that may have leaked.

### 9.1 What the states mean

| State | Meaning | What fixes it |
|---|---|---|
| `pending` | enrolled, waiting for an operator | `termit-mn uv approve` |
| `active` | checks pass, in every subscription | — |
| `unavailable` | one failed cycle; still in subscriptions, labelled degraded | a passing check |
| `blocked` | the configured number of consecutive failed checks (default two), or an operator decision | `termit-uv unblock` from the node, or `termit-mn uv unblock` |
| `removed` | out of the mesh for good | a new enrollment |

`unknown` is not a state: it is the absence of a verdict. A prober that cannot run, a DNS resolver that
cannot answer and a node whose certificate could not be read all leave the state untouched.

## 10. Monitoring

- `GET {prefix}/healthz` on the MN — liveness plus build identity, `200`/`503`. The prefix is
  `api_prefix` from `/etc/termit/mn/config.yaml`, and `termit-mn status` prints it. Put it behind your
  usual external monitor.
- `GET /metrics` on the MN — Prometheus text, **loopback only**. It lives on the same TLS listener as
  everything else, at the root of the host (`https://127.0.0.1/metrics`) and not under the API prefix, and
  it answers `403` to any other address. Scrape it from the same host:
  enrollments, syncs and check outcomes by result, a check-duration histogram, node counts by state,
  the scheduler's backlog, whether a probe worker exists, and the server certificate's expiry.
  `docs/PROTOCOL.md` §3.2 lists every family.
- `termit-mn status` — the same numbers, plus per-node state and the effective interval.
- `termit-mn uv show <node>` — one node's recent checks and state history.
- `termit-uv status --json`, `termit-uv doctor --json` — machine-readable node state, for a local
  monitoring agent. Every check in the doctor report carries the `group` it belongs to (`host`, `node` or
  `tunnel`), the same three the screen prints.
- Journald: both binaries log structured lines to stderr. `journalctl -u termit-mn -u termit-uv-agent
  --since -1h`.

A useful alert set, in the order that matters:

| Alert | How |
|---|---|
| the server is down | `{prefix}/healthz` fails twice in a row |
| no checks are happening | `termit_mn_prober_up == 0` for 5 minutes, or `termit_mn_check_queue_due > 0` and growing |
| the scheduler is behind | `termit_mn_check_queue_oldest_due_seconds` above a few hours |
| a node is blocked or unavailable | `termit_mn_nodes{state="blocked"}` above zero, or `termit-mn status` |
| the server certificate is expiring | `termit_mn_certificate_expiry_timestamp_seconds - time() < 14 days`; read the renewal section (§7) and the journal — a restart makes the server try again at once |
| a certificate under 14 days on a node | `termit-uv doctor` / `termit-uv status` on the node, or `openssl x509 -enddate` |
| a burst of refusals | `rate(termit_mn_enrollments_total{result="refused"}[15m])` |
| disk over 90% | the host's usual check; a full disk stops SQLite writes and ACME |

## 11. Known limitations

- **Accepting the `proxy` transport needs a host with `/dev/net/tun`.** The default `wireguard`
  transport, fail-open, the route and the refusal are tested; installing and connecting the `warp-cli`
  sidecar is on the release checklist for a host where it can run.
- **The Docker Compose harness does not exist.** The lab is the acceptance gate.
- **Neither binary updates itself on a timer.** `termit-uv upgrade` and `termit-mn update` exist, but
  an operator runs them: nothing pulls a release on a schedule, and nothing should — an unattended proxy
  should not change itself. `termit-uv upgrade` follows the server's version, so a node moves when its
  server does; `termit-mn update` follows `releases/latest`, so the server moves when an operator says
  so.
- **Blocking is cooperative.** A node that ignores the server's answer keeps serving; see
  [`THREAT_MODEL.md`](THREAT_MODEL.md) §6.
- **The host firewall survives a reboot only once it was confirmed.** `termit-uv-firewall.service`
  restores what the record says was applied and confirmed (§13.7); a table that was applied and never
  confirmed does not come back, and neither does one an operator took down. The bans survive on their
  own — `bans.json` outlives the reboot and the guard refills the kernel from it, as soon as the table
  exists again.

## 12. Building and publishing a release

A release is one command, and CI runs the same one on a tag:

```bash
go run ./deploy/release --version vX.Y.Z --out dist
```

`vX.Y.Z` is the version being cut — `v0.8.2`, for example — and it is the branch, the tag and the
changelog heading at once.

It cross-compiles both binaries for `linux/amd64` and `linux/arm64` with `CGO_ENABLED=0 -trimpath`, stamps
`internal/version` (version, commit, date), packs one archive per architecture and writes `SHA256SUMS`:

| File | What it is |
|---|---|
| `termit_<version>_linux_<arch>.tar.gz` | both binaries for that architecture, `uv.sh`, `mn.sh`, the server's units and a `SHA256SUMS` that covers them |
| `uv.sh`, `mn.sh` | the bootstrap installers (§4), beside the archives under their unversioned names, because `releases/latest/download/uv.sh` cannot name a versioned archive |
| `SHA256SUMS` | covers the two archives and the two scripts, in `sha256sum -c` format |

The names are a contract with `uv.sh` and `mn.sh`, which fetch
`<base>/<version>/termit_<version>_linux_<arch>.tar.gz`, verify it against `<base>/<version>/SHA256SUMS`
and unpack it; a renamed archive is a broken installation, so the tool refuses a version that is not a
`vX.Y.Z` tag rather than sanitising it. The archive carries its own `SHA256SUMS` and the files are packed
with the modes they need, so an unpacked tree can be checked with `sha256sum -c` before anything is
installed. Verify a directory the way an operator would:

```bash
cd dist/<version> && sha256sum -c SHA256SUMS
```

The archive is gzip-compressed on purpose: zstd would be smaller, but a minimal Debian image has no `zstd`
binary, and an installer that needs a package before it can install is a worse trade than a few megabytes.
The build is reproducible given the same toolchain, commit and `--date`:

```bash
go run ./deploy/release --version vX.Y.Z --out /tmp/a --commit "$(git rev-parse --short HEAD)" --date 2026-11-10T00:00:00Z
go run ./deploy/release --version vX.Y.Z --out /tmp/b --commit "$(git rev-parse --short HEAD)" --date 2026-11-10T00:00:00Z
diff /tmp/a/<version>/SHA256SUMS /tmp/b/<version>/SHA256SUMS
```

Publishing is a tag push on `main`, after the branch process in `docs/RELEASE.md` §1 has put a tested tree there:
`.github/workflows/release.yaml` builds the directory, runs `sha256sum -c SHA256SUMS`, asserts `uv.sh` is
executable and attaches everything to the GitHub release, `uv.sh` included — the install URLs in the
documentation point at `releases/download/<version>/uv.sh`. The workflow publishes every release with
`prerelease: true`. Removing that flag is a separate decision taken afterwards; it is never part of the
tag, and a release may remain a pre-release. Clearing the flag alone leaves `releases/latest` where it
was: GitHub only moves that pointer when the release is edited with `make_latest`
(`gh release edit <version> --latest`, or `make_latest: true` through the API), and until it moves
`releases/latest/download/...` — the URL the guide installs from — still answers with the previous
version. A maintainer can do the same by hand with `gh release create` and the files from
`dist/<version>/`: the assets are plain files, so nothing depends on the workflow. A published release
is never rewritten, retagged or deleted, even if it contains critical bugs; the fix is a new release.

Before that tag exists, a `release/<version>` branch is built by hand:
`gh workflow run release.yaml --ref release/<version> -f publish_prerelease=true`. The workflow numbers the
build itself: the pre-release is `v<version>p<n>`, `n` being one more than the highest `v<version>p*` tag
that already exists, so the first build of a version is `vX.Y.Zp1` and the counter never resets for that
version. The artifacts carry that same version — installed with `sh uv.sh --version vX.Y.Zp1` — and the
body is that version's section of the changelog, because a section per build would be noise. That is how
testers get a build without anything being published from `dev` or `main`.

A **release** body is longer. Versions handed out only as pre-releases were never installed by a
participant, so the body of the next release counts back to the last one that was:
`go run ./deploy/release --version vX.Y.Z --notes --since vX.Y.Z` prints the section of the version it
was asked for and stops at the one `--since` names. The workflow works that value out itself — the
newest GitHub release not flagged pre-release — so nobody has to remember which version participants
last saw. `--since` refuses a version
the changelog has no section for, and one that is not older than the release being cut: a typo must not
silently publish everything or nothing.

CI gates every push to `main`, `dev` and `release/**`, and every tag and pull request: `gofmt`, `go vet`,
the unit suite with `-race`, the cross-build, the release tool's own tests and `govulncheck`. It never
publishes except through the two doors above. The lab suite is the acceptance gate and is run by hand
(`docs/LAB.md`); CI does not claim it.

After the push, drop what the build left behind:

```bash
go run ./deploy/clean --dry-run     # what would go, and how much it frees
git push && go run ./deploy/clean   # the habit: the artifacts are spent once they are published
```

It removes the release directory, stray binaries, the local development state and everything in the scratch
directory that is not on its keep list — the Go toolchain, the caches and the lab's notes stay, so the next
build is as fast as this one. When space is the problem, `--build-cache` is the cheap half: it drops the
compiled output (gigabytes after a release cycle) and keeps the downloaded modules, so the next build
recompiles for a few seconds and downloads nothing. `--module-cache` drops the modules as well and costs a
download; `--all` does both; `--toolchain` removes Go itself.

## 13. The host firewall (opt-in)

Termit ships a firewall and never turns it on. One nftables table per component — `inet termit_uv` on a
node, `inet termit_mn` on the server, and only `inet termit_uv` on a combined host (§3.5) — exists only
after an operator types `termit-uv firewall on`; `init`, `sync`, the agent, the menus and every timer
leave it alone, and `firewall off` deletes it and
leaves the host exactly as it was. That last sentence is a lab assertion, not a promise: the test
compares `nft list ruleset` before and after. Nothing here is required for the tunnel to work — it is
host hardening for a machine with a public address.

### 13.1 What the table contains

In the order the input chain evaluates it:

| Rule | Why |
|---|---|
| `iif lo accept` | loopback is not a decision |
| `ct state established,related accept` | a connection already flowing is not re-judged |
| `ct state invalid drop` | malformed state is never legitimate |
| `ip saddr @blocked4 drop`, `ip6 saddr @blocked6 drop` | the downloaded list (§13.5) |
| `ip saddr @banned4 drop`, `ip6 saddr @banned6 drop` | what the guard banned |
| `icmpv6 type { nd-*, packet-too-big, destination-unreachable, time-exceeded } accept` | without NDP and PMTU messages IPv6 stops working |
| `tcp dport { 22, 80, 443 } accept` | what a node publishes — or, with `ssh_from`, port 22 only from the listed networks |
| `udp dport { … } accept` | `security.firewall.udp_ports`, empty unless the node serves a QUIC transport. It has to come before the meter: an unlisted UDP port is counted there, and the guard bans for what the meter counted |
| `meter scan4m { … } add @scan4 { … }` | counts attempts to everything else per source, in the kernel — present only when the guard is configured (§13.4), because the guard is what reads the set |
| `counter drop` | with `default_deny`, everything else is refused |

Two properties are worth knowing: **the table is one atomic transaction** — `firewall on` feeds the whole
ruleset to `nft -f -`, which commits it or nothing, and re-applying replaces rather than merges — and
**bans live in sets, not rules**, so adding or removing one element never leaves the chain half-written.

### 13.2 Turning it on without locking yourself out

```bash
termit-uv firewall on --dry-run              # print the rules; changes nothing
termit-uv firewall on                        # arm the timer, apply, record
termit-uv firewall confirm                   # within five minutes, from the same session
```

`on` arms a five-minute rollback timer **before** it applies anything. If `confirm` does not run in time,
the timer runs `termit-uv firewall rollback`, which deletes the table and stops the timer — that is what
makes the command safe over the connection it might cut, and it is worth testing once on purpose. `status`
names the state:

```
firewall:   on, not confirmed — the table is removed in 4m55s unless you run `termit-uv firewall confirm`
firewall:   on, confirmed 3m ago
firewall:   off since 1s ago
```

`status` also prints the table's own ports (`table:`) and its UDP ones (`udp:`), and names the fields where
the record is older than the configuration — `udp_ports`, `ports`, `ssh_from`, `default_deny`. That drift is
what a reboot otherwise hides: the boot unit restores the record as confirmed and writes the same warning to
its journal. `firewall on` then `confirm` is the only thing that makes the two agree.

If you reach SSH from a fixed address, restrict port 22 to it — the networks are compiled into the table,
so the restriction survives a rebuild:

```bash
termit-uv firewall on --ssh-from 203.0.113.0/24,2001:db8::/32
```

Port 22 is then refused from everywhere else even with `default_deny: false`: a restriction that holds
only when the rest is denied is not a restriction. `ssh_from` in the configuration does the same for every
future `on`.

### 13.3 The way back

```bash
termit-uv firewall off        # removes the table and the timer; the host is as it was
```

No confirmation, no argument, and it works from any state — after a rollback it is a no-op. On a host you
have locked yourself out of, wait out the five minutes: the timer runs locally over systemd and needs no
SSH.

### 13.4 The ban engine

With `security.guard.enabled: true`, `init` installs and starts `termit-uv-guard.service`. It watches two
signals and does one thing with them:

| Signal | Evidence | First ban | Repeat |
|---|---|---|---|
| Port scan | the kernel's scan set: attempts to ports the host does not serve, N per window | 1 hour | 24 hours |
| Failed requests | the web server's log: 4xx answers from one source, counted in a window | 5 minutes | doubling to 1 hour |
| You | `termit-uv bans block <ip>` | permanent | until `bans unblock` |

A repeat only escalates inside `security.guard.ladder_window`, measured **from the end of the previous
ban**: coming back a day later earns the long ban, coming back a week later starts over. When the ladder
has nothing harder to offer the source is marked an *offender* — nothing blocks it forever, and
`termit-uv bans offenders` is where you decide.

The guard never applies or removes the table, only elements inside it, which is why it is safe to leave
running: with no table applied it reads nothing and does nothing.

```bash
termit-uv guard status              # is it on, and what has it decided
termit-uv bans list                 # what is banned now, and why
termit-uv bans offenders            # sources the ladder ran out of rungs for
termit-uv bans block 203.0.113.7    # permanent, my decision
termit-uv bans unban 203.0.113.7    # lift it now; the ladder remembers the offence
termit-uv bans unblock 203.0.113.7  # lift a permanent block of mine
```

Decisions live in `/var/lib/termit/uv/bans.json` and survive a reboot; the kernel's sets do not, and the
guard refills them on its next pass. `unban` lifts a ban but keeps the offence, so the next one earns the
longer ban — it is not a way to forget what happened.

**Never banned, whichever signal fires**: loopback, the private and link-local ranges, the management
server (resolved from `mn.url`, cached for ten minutes), your own `ssh_from` networks, and the WARP
endpoint the node's tunnel dials (read from `warp.yaml`, whether WARP is on or off — banning it would cut
the node's own egress). `bans block` refuses them too — a ban there cuts you off, not an attacker. To
block an address in one of those ranges anyway, do it with `nft` directly and know what you are doing.

### 13.5 The blocklist

A list of networks you never want to hear from again — a hosting provider, a scanner's range, an abusive
subnet — comes in over a URL:

```yaml
security:
  firewall:
    blocklist_url: https://example.net/termit/blocklist.txt
    blocklist_refresh: 24h
```

`http(s)` and `file` URLs and nothing else: no git, no rsync. The file is one network per line, `#` starts
a comment, a bare address means its `/32` or `/128`; overlapping and duplicate entries are normalised and
sorted on the way in, so the digest does not move when the order of a source does. The body is capped at
4 MiB.

`init` installs `termit-uv-blocklist.timer` when there is a URL: the oneshot runs a minute after the timer
starts, then once per `blocklist_refresh`, with jitter and across reboots.

```bash
termit-uv firewall refresh                 # fetch, validate, put in force
termit-uv firewall refresh --dry-run       # fetch and validate only
termit-uv firewall refresh --url file:///root/list.txt   # one-off, test a list before you commit to it
termit-uv firewall status                  # how many networks are in force, and when they were fetched
```

The list in force lives in `/var/lib/termit/uv/blocklist.txt`, and the kernel's sets are rebuilt from that
file, not from the network: a refresh that finds the source unchanged still reloads the kernel, which is
what repairs a reboot. A failed download, a body that does not parse and an empty list are all refused
with "the list in force was left alone" — an empty blocklist silently unblocks everything, which is worse
than an outdated one.

`firewall on` loads the file too, so a table applied after a reboot comes back with its networks. With no
table applied, a refresh writes the file and leaves the kernel alone.

### 13.6 The management server

The server can carry the same table, with its own name and ports. The commands are the same with a
different binary. The server is its own web server, so it writes what nginx writes on a node: every 4xx
answer becomes one line in `/var/lib/termit/mn/failures.log`, and the guard counts that file with the same
ladder it applies to a node's log. What it does not have is a proxy core to sniff.

```bash
termit-mn firewall status|on|off|confirm|rollback|refresh|restore
termit-mn bans list|offenders|block IP|unban IP|unblock IP
termit-mn guard status|run [--once]
```

The table is `inet termit_mn` and it publishes **22, 80 and 443**: 80 stays open for every node's
certificate renewal, not only while its own order is in flight. On a combined host (§3.5) the server
refuses `firewall on`: `inet termit_uv` is the single owner of the input hook, and the node's
`termit-uv firewall on` applies the table; both guards then write bans into that table's shared sets,
and loopback is never banned. The server's units are plain files in
`deploy/systemd`, not rendered by the binary, so `firewall on` **refuses to run until the rollback timer is
installed** — an apply with no way back is worse than a refused command:

```bash
install -m 0644 termit-mn-firewall-rollback.service \
                   termit-mn-firewall-rollback.timer \
                   termit-mn-firewall.service \
                   termit-mn-guard.service \
                   termit-mn-blocklist.service \
                   termit-mn-blocklist.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable termit-mn-firewall
systemctl enable --now termit-mn-guard termit-mn-blocklist.timer
```

Do not enable the rollback timer: the command starts it, and it exists to fire once. The blocklist timer
runs `termit-mn firewall refresh` daily; its interval is the timer file, not
`security.firewall.blocklist_refresh`, because the server's units are edited rather than generated.

The guard and the refresh run as root because nft does, confined as the node's are: `ProtectSystem=strict`,
writes only to `/var/lib/termit/mn`, and `RestrictAddressFamilies` **including `AF_NETLINK`** — without it
every cycle fails with "Unable to initialize Netlink socket". The ban record and the blocklist live beside
the database, so the backup in `RUNBOOK.md` §10 carries them.

### 13.7 What survives a reboot

The table is a kernel object, so a reboot empties it — but the record of what was applied does not.
`termit-uv-firewall.service` runs at boot, before `network-pre.target`, and hands the decision to
`termit-uv firewall restore`:

| The record says | At the next boot |
|---|---|
| the apply was **confirmed** | the table comes back, ports, `ssh_from` and `default_deny` included, and no timer guards it — you already accepted exactly this table |
| the apply was still **waiting** and its five minutes have not run out | the table comes back and the rollback timer is armed with what is left of the window |
| the apply was **never confirmed** and the window is gone | nothing: nobody ever vouched for that table |
| you ran `firewall off` | nothing: the record says you took it down |

Nothing to restore is not an error — the unit exits 0 and the journal says so. `termit-uv firewall restore
--dry-run` shows what a reboot would do before you reboot.

Restoring a waiting apply **arms the rollback timer**, which writes the timer's units, so the boot unit's
sandbox allows writes to the unit directory; both units say so in `ReadWritePaths`. Without that line the
pending case fails at boot with `read-only file system` and the table does not come back (that was
`0.3.0`); a confirmed apply was never affected, because it arms nothing. The server has the same unit as
`deploy/systemd/termit-mn-firewall.service` (§13.6), enabled the same way.

### 13.8 What it does not do

- It does not rate-limit proxied traffic. Your clients are not throttled — that would add latency to the
  one thing the node exists for.
- It does not touch routing, NAT or WARP. Proxied traffic still leaves through the WARP tunnel — inside
  the core by default, through the loopback sidecar on `warp.transport: proxy` — and direct traffic still
  goes direct.
- It does not survive a **configuration loss**. If the record goes and the configuration still asks for a
  table, `firewall on` is the only way back: the boot unit restores what was applied, it does not invent
  one.
- It does not hide the node from a targeted observer. It refuses scans and probes; see
  [`THREAT_MODEL.md`](THREAT_MODEL.md).

## 14. The QUIC transport

The node can serve a second transport beside the TLS profile: Hysteria2 on UDP/443, with the same
certificate and the same decoy. It is off by default, and a node that never enables it installs nothing
and opens no port.

```bash
termit-uv init --hysteria      # on: writes the block and publishes the port
termit-uv init --no-hysteria   # off: retires the unit, the configuration and the binary
```

Both flags go through `init`, so everything else converges as usual. `--hysteria` writes what an operator
would have written by hand — and the part they forget:

```yaml
hysteria: {}            # the block is the switch; its presence enables the transport
security:
  firewall:
    udp_ports: [443]    # required while the firewall is on
```

A UDP port missing from that list falls into the core's scan counter and the guard bans the owner's own
QUIC traffic, so the flag adds it. The applied table is not touched — the firewall is applied only by
`firewall on` — and `init` says so; publish the port with `termit-uv firewall on` followed by
`termit-uv firewall confirm`. `--no-hysteria` removes the block and leaves the port in the list: it is the
operator's line, and a node may publish it for something else.

Both flags end the run with a sync: what a node serves reaches the server in a sync request and nowhere
else, so without one the mesh keeps the previous set — an old second link, or none for a transport that
was just turned on — until the node's next cycle, which can be a day away. A node that is not enrolled is
told that the server will learn it at the first sync after enrollment.

**The sniffing advisory, and why it no longer applies.** GO-2026-5288 describes a crafted QUIC packet that
can drive a sniffing server out of memory. The record was corrected on 2026-12-16 to name
`github.com/apernet/hysteria/extras/v2` over 2.5.0–2.8.2 with the fix in 2.8.2; this node pins 2.14.1,
never enables the vulnerable path (the generated `hysteria.yaml` has no `sniff` block), and the gate no
longer carries an exclusion for it. What stays, as for any memory blow-up in the transport: it runs as an
unprivileged user, its unit caps it at `MemoryMax=256M`, and `Restart=always` turns a blow-up into a
restart of the transport alone instead of an OOM that takes nginx and the core with it.

`termit-uv init` then installs the pinned binary, writes `/etc/termit/uv/hysteria.yaml`, installs
`termit-hysteria.service` and starts it after the core.

**The switch turns both ways.** `init --no-hysteria` retires it: the step `hysteria-off`
stops and disables the unit, removes the unit file, the configuration and the pinned binary, and says so
in its journal line. What stays is the `termit-hy` user — no shell, no home, no writable path; `uninstall
--purge` removes it — and the manifest entry, which is how uninstall still knows what this node once had.
One cleanup is the operator's: a leftover `udp_ports: [443]` in the security section is their own line,
and with nothing listening behind it the firewall is simply accepting packets nobody answers.

How it is put together, and why:

- **It runs as its own user.** `termit-hy` reads the certificate's private key, and the core's user must
  not: the certificate directory belongs to the transport's group and is unreadable by the core.
- **Its traffic goes through the core.** A loopback SOCKS inbound (`127.0.0.1:10801` by default) is where
  every request enters, so WARP, the blocklist, the direct rules and the torrent rule apply to it exactly
  as they do to a client's traffic. Without the hop the transport would dial out on its own and bypass
  all of it.
- **No Brutal, no obfuscation.** `congestion.type: bbr` with `ignoreClientBandwidth`, and the Chrome-shaped
  QUIC handshake the upstream client sends by default. Both choices are about not standing out.
- **Alt-Svc.** The vhost advertises `h3=":443"` while the transport is enabled, so a browser finds the
  QUIC port through the site rather than by scanning.

What it costs on a one-vCPU node: about 50 MB of resident memory, roughly 2 % of a core idle and 0.45–0.9 s
of CPU per 100 MB carried (4–9 % of a core per 100 Mbit/s). Throughput through the hop measured 355–415
Mbit/s on a production node.

Checking it:

```bash
termit-uv doctor                     # a "transport" line appears only while it is enabled
systemctl status termit-hysteria
ss -lnu | grep :443
```

There is no password to set. Every pair's user name and password are derived from that pair's UUID, which
both the node and the server already hold: the node writes them into the transport's configuration, and the
server writes the same values into the participant's link. Adding or removing a peer is a sync, not a
configuration change on the node.

## 15. A byte budget

A provider's monthly plan is a hard number, and the node can stop proxying under it instead of dying at
it. `traffic` in `/etc/termit/uv/config.yaml` switches the meter on; without the block nothing is counted
and the core config is unchanged byte for byte.

```yaml
traffic:
  cap: 900GiB          # required; the plan's own number
  mesh_cap: 600GiB     # the mesh's share; >= half of cap, <= cap (default: cap)
  reserve: 5GiB        # free under cap (default: 5GiB, or a tenth of a cap below that)
  period_start: 1      # the day of the month the plan renews, 1..28 (default: 1)
  direction: egress    # egress | ingress | both (default: egress)
  interface: eth0      # default: the interface holding the default route
```

Sizes accept `KiB`, `MiB`, `GiB`, `TiB` and plain bytes; an invalid combination fails the configuration at
load, not at the third week of the month: `mesh_cap` below half of `cap`, `reserve` at or above `cap`, a
`period_start` outside 1–28, an unknown direction, or an interface name that is not a valid one.

The meter samples `/sys/class/net/<interface>` once a minute and stores the number in the node's state. It
counts the interface in the chosen direction, `egress` by default, so SSH, ACME, the decoy and the sync are
included — that is what the provider bills.
The mesh's share is a second, independent count, read from the core's per-user counters: the generated
config turns those on only when a budget exists, and the sum covers the credentials the node was given for
other nodes, not the owner's own devices and not the server's probe.

At `cap` − `reserve` the node stops every proxied client except the probe, reports `limited` with scope
`full`. At `mesh_cap` it stops only the mesh's clients and leaves the owner's devices, with scope `mesh`.
Either verdict is cleared by the period rollover, or by raising `cap` above what has been used and
restarting the agent. A node that cannot read the core's counters is at an unknown for the mesh cap, and
an unknown never moves a node.

Where the numbers surface:

| Place | What it shows |
|---|---|
| `termit-uv status` | one `traffic:` line, only when a budget is configured |
| `termit-uv status --json` | the same as an object under `traffic` |
| `termit-mn uv show` | the last report the node sent, and the verdict |
| `uv_traffic` table | the stored report, one row per node that ever sent one |

A node that reported `limited` leaves every peer set and every subscription at its next sync, because a
link to a node that refuses clients answers nothing. Its state stays `active`: the probe is the client the
cap keeps, so the checks keep passing, and the registry shows the verdict in `uv show` instead of inventing
a state for it.

Only the node's home writes the report. A replica answers a node read-only, keeps what the node sent in
`mesh_report`, and the home applies it when the servers next talk; from there it replicates like the rest
of the registry, so every server filters the same way. A node without a budget sends an empty report,
which is how a limit an operator removed stops being believed.

