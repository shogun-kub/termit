# Termit

[![ci](https://github.com/shogun-kub/termit/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/shogun-kub/termit/actions/workflows/ci.yaml)

[English](README.md) · [Русский](README.ru.md)

A private proxy mesh for a small group of people who each own a VPS.

Every participant runs **termit-uv** on their own Debian box. It turns the box into a disguised
VLESS-over-XHTTP endpoint with a generated decoy website, a self-renewing certificate and opinionated
traffic rules — proxied traffic leaves through Cloudflare's WARP network by default, the box's own
traffic never does. One small **termit-mn** keeps the group honest: it holds the membership list,
probes every node from the outside, and hands each owner a single subscription URL containing every
healthy node, with a credential that is valid for exactly one pair of nodes.

```
   phone ──┐                       ┌── laptop
           │  VLESS / XHTTP + TLS  │
           ▼                       ▼
   ┌───────────────┐       ┌───────────────┐
   │ UV node A     │       │ UV node B     │        one box per participant,
   │ xray + nginx  │       │ xray + nginx  │        decoy site, own certificate
   │ WARP egress   │       │ WARP egress   │
   └───────┬───────┘       └───────┬───────┘
           └──────────┬────────────┘
                      ▼   daily sync, TLS 443
             ┌──────────────────┐
             │ MN               │  registry, prober, subscriptions
             │ never proxies    │  admin CLI over a unix socket
             └──────────────────┘
```

Optionally a node serves the **same certificate over QUIC** as well — Hysteria2 on UDP/443, off by
default — for participants whose network treats UDP better than it treats TCP. Its traffic still leaves
through the node's WARP tunnel, because it enters the same core rather than going around it.

## Documentation

Start with the guide. It is written for the person installing a node, not for the maintainer, and there
is a Russian version beside every page.

| English | Русский | What it covers |
|---|---|---|
| [Quickstart](docs/guide/quickstart.md) | [Быстрый старт](docs/guide/ru/quickstart.md) | two machines to a working phone, the shortest path |
| [How Termit works](docs/guide/overview.md) | [Как устроен Termit](docs/guide/ru/overview.md) | the idea, the diagrams, what you need, the order of installation |
| [Using a node](docs/guide/using-uv.md) | [Как пользоваться узлом](docs/guide/ru/using-uv.md) | install, enroll, connect a phone, every command |
| [Running the server](docs/guide/using-mn.md) | [Как запустить сервер](docs/guide/ru/using-mn.md) | install, invite nodes, watch and manage them |
| [The interactive menu](docs/guide/menu.md) | [Интерактивное меню](docs/guide/ru/menu.md) | doing all of it from a numbered menu instead of flags |
| [Hardening a node](docs/guide/hardening.md) | [Защита узла](docs/guide/ru/hardening.md) | the host firewall, the ban engine and the blocklist, and the way back |
| [When something goes wrong](docs/guide/troubleshooting.md) | [Если что-то пошло не так](docs/guide/ru/troubleshooting.md) | the failures you are likely to meet, and what to do |
| [Updating a mesh](docs/guide/updating.md) | [Обновление меша](docs/guide/ru/updating.md) | from 0.6.0 to 0.7.0, and how both sides update themselves after it |

The reference documents go deeper, and assume you are comfortable with TLS, ACME and systemd:

| Document | Contents |
|---|---|
| [`docs/DESCRIPTION.md`](docs/DESCRIPTION.md) | the design: architecture, credential model, state machine, protocol, invariants, security |
| [`docs/RUNBOOK.md`](docs/RUNBOOK.md) | something is wrong: triage, the recovery playbooks, upgrade, backup and restore, uninstall |
| [`docs/OPERATIONS.md`](docs/OPERATIONS.md) | the reference: what runs where, sizing, WARP, certificates, clients, monitoring |
| [`docs/PROTOCOL.md`](docs/PROTOCOL.md) | the wire contract: endpoints, payloads, problem codes, subscription formats |
| [`docs/THREAT_MODEL.md`](docs/THREAT_MODEL.md) | adversaries, mitigations, residual risk, and what is deliberately not defended |
| [`docs/RELEASE.md`](docs/RELEASE.md) | the release process and the checklist that runs before every tag |
| [`docs/QUESTIONS.md`](docs/QUESTIONS.md) | decisions made, and the ones still open |
| [`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) | milestones, acceptance criteria, risks; why the releases look the way they do |
| [`CHANGELOG.md`](CHANGELOG.md) | what each release changed — [`CHANGELOG.ru.md`](CHANGELOG.ru.md) is the same in Russian |
| [`AGENTS.md`](AGENTS.md) | rules for anyone — human or agent — changing this repository |

## Quick start

The management server first — a node needs a server to join, not the other way round. The shortest path is
[Quickstart](docs/guide/quickstart.md); the reasoning is in [How Termit works](docs/guide/overview.md), and the
server has its own page in [Running the server](docs/guide/using-mn.md).

```bash
# on the server (Debian 13, ports 80/443 free, DNS pointing at it)
wget -q https://github.com/shogun-kub/termit/releases/latest/download/mn.sh
sh mn.sh --domain mn.example.com --email you@example.com   # --version vX.Y.Z pins a release
termit-mn invite create --note "node-a"                    # prints the code once

# on the node (Debian 13, ports 80/443 free, DNS pointing at it)
wget -q https://github.com/shogun-kub/termit/releases/latest/download/uv.sh
sh uv.sh --wizard
```

In these commands `vX.Y.Z` is a release tag — `v0.8.2`, for example.

`wget` is part of a standard Debian 13 install; `curl -fsSLO <same URL>` works identically if you have
it, and the installers themselves fetch with either.

The wizard asks for the node's name, the server's address — including the API prefix that `init` printed —
and the invite code. Then `termit-uv status` prints the subscription URL to paste into a client, and
`termit-mn status` shows the mesh. A release is one archive per architecture; the installer verifies it
against `SHA256SUMS` and refuses anything it cannot verify, and an unpacked archive installs offline with
`./uv.sh` or `./mn.sh` from the directory it made.

## What it is, and what it is not

**It is** a way for a handful of people to share several proxy paths without trusting a commercial
service: each node is owned by one person, credentials are per pair, and a blocked address costs one
path rather than the network.

**It is not** a commercial tunnel service, a reseller panel, or a mesh of strangers. Membership is
by invite, every node belongs to somebody the operator knows, and nothing is metered.

Deliberate design choices worth knowing before you deploy it:

- **The management server never carries traffic.** If it goes down, established connections keep
  working; only membership changes stop.
- **Only proxied traffic uses WARP.** SSH, the decoy site and certificate renewal always take the
  node's own path. Termit never touches host routing, and its firewall is opt-in: one nftables table
  exists only after somebody types `termit-uv firewall on`, and `off` puts the host back exactly as it
  was.
- **A failed check is not a failed node.** A probe that cannot produce a verdict leaves the node's
  state alone; only a genuine negative result moves it out of the mesh.
- **No secrets in logs or metrics.** Logs carry node identifiers; `/metrics` is loopback-only and
  carries no inventory.

## Status

`v0.8.2` is the newest release. M1–M5 are implemented and verified on a three-machine acceptance lab
(Debian 13 in unprivileged containers), and the release pipeline builds verified artifacts for
linux/amd64 and linux/arm64. Since `0.4.0` the WARP tunnel runs inside the proxy core instead of a
sidecar, so it needs no `/dev/net/tun`, and `warp.family` decides which address family leaves through it;
`0.5.0` added the second transport, Hysteria2, and `0.6.0` the MASQUE sidecar, the WARP transport that
carries UDP; `0.7.0` put the daily work behind a menu, added `termit-uv upgrade` and `termit-mn update`,
and gave `doctor` a verdict; `0.8.0` made the mesh plural — a second management server carries the
registry and the subscriptions, a node whose home is away keeps working through it, a node can be handed
to another server, and the pair credentials rotate — and added a second vantage for checks, a WebSocket
rendering of the profile for clients that cannot read XHTTP, the server's own measurement of where a
node's traffic leaves from, and shell completion for both binaries; `0.8.1` gives a node a byte budget —
a cap for the plan, a share for the mesh, a reserve under the cap and a period that turns it over — with
the numbers in `termit-uv status` and a server that drops a node at its limit from every peer set and
every subscription; `0.8.2` puts the management server and a node on one machine behind one nginx that
keeps `:80` and `:443`, with a separate certificate, decoy site and ACME challenge directory for each
role, `termit-mn uninstall` to remove the server without stopping the node, a sync right after
`termit-uv upgrade`, and the MASQUE sidecar on usque 5.0.0. The passes behind the releases are
recorded in [`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) (§3.4.11 for `0.3.2`,
§3.5.11–§3.5.15 for `0.4.0`–`0.4.2`, §3.8.2 for `0.6.0`, §4.7 for `0.7.0`): three production hosts — a
management server in a container and two nodes behind real domains — with the host firewall confirmed and
surviving a reboot, the ban engine and the blocklist active, WARP egress verified through Cloudflare's own
trace, the owner's page reachable over TLS, and a phone app passing traffic through both nodes.
`0.8.0` was published on 2026-12-08: the server and the three nodes this repository's owner holds
took it that day, and [`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.2.8 records
what was proved and what the registry still shows on 0.7.0.
`0.8.1` was published on 2026-12-16: the production server and the three nodes this repository's owner
holds took it the same day, migrating the registry 11 → 12; the four other nodes stayed on 0.8.0 until
their owners updated, and [`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.2.9 records the
pass.
`0.8.2` was published on 2026-12-18: the production server and the three nodes this repository's owner
holds took it the same day, with the combined box documented in
[Running the server](docs/guide/using-mn.md) and [Using a node](docs/guide/using-uv.md); four other nodes
stay on 0.8.1 until their owners update, and
[`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.2.10 records the pass, including the
running `usque` binary replacement on `then4` that needed a stop and a re-run.
`v0.3.2` and its predecessors carry their own sections of the same changelog. See
[what is planned](#what-is-planned).

## Requirements

| | |
|---|---|
| Runtime | Debian 13 (trixie), amd64 or arm64, systemd, root |
| Download tool | `wget` (part of Debian 13; `curl -fsSLO <url>` works too if installed) |
| Ports | 80 and 443 reachable from the internet on every box |
| DNS | one name per node and one for the server, pointed at the right box |
| Certificate | issued automatically over ACME (Let's Encrypt by default) |
| Build | Go 1.27.5 or newer; `CGO_ENABLED=0`, no cgo dependencies |

## Building and testing

```bash
go build ./cmd/... ./internal/...                 # both binaries
go test ./cmd/... ./internal/...                  # unit tests
go vet ./cmd/... ./internal/...
gofmt -l cmd internal deploy test                 # must print nothing

go run ./deploy/release --version vX.Y.Z --out dist   # the release directory, as CI builds it
```

Package patterns are explicit on purpose: `references/` holds third-party Go source inside this
module's tree, and `./...` would compile it.

Acceptance runs against real machines over SSH — three Debian boxes (one server, two nodes), optionally
a fourth for the mesh test:

```bash
export TERMIT_LAB_MN=root@mn.example.lan          # and the rest of docs/LAB.md
go test -tags=lab ./test/lab -v -timeout 30m
```

Without those variables the lab suite skips: it is a manual gate, not part of `go test ./cmd/...
./internal/...`. CI runs format, vet, lint, the unit suite with `-race`, a cross-build, the release
tool's tests and `govulncheck`.

## What is planned

No dates: the order is the order it will be attempted, and a release takes an item only once the previous
one is proved on production. The constraints behind each are in
[`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.

**No next release is scheduled yet.**

The server and a node on one machine shipped in `0.8.2`; the decisions are in
[`docs/QUESTIONS.md`](docs/QUESTIONS.md) §0d and the design record in
[`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.2.3.

**Parked** — wanted, understood, and waiting for a reason outside this repository
([`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) §5.3): a relay envelope for two servers that
cannot reach each other directly, the rest of the profile's parameters (XHTTP mode, ALPN, mux — each waits
for a client that needs it), the address family on the MASQUE transport, which upstream has no switch
for, and a published container image, whose open question is which parts of the product belong to the
host rather than to the tunnel.

**Later**

- Other protocol kinds (MTProto), a web admin interface, a Telegram bot, federation between independent
  meshes, node reputation, IPv6-only nodes, non-Debian distributions, and reloading a certificate without
  a restart.

## Licence

AGPL-3.0. See [`LICENSE`](LICENSE).
