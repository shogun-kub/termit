# AGENTS.md

Rules for anyone — human or agent — changing this repository. Read them, then
[`docs/DESCRIPTION.md`](docs/DESCRIPTION.md) for the design.

## Language

Replies are **Russian**; everything committed — `docs/`, `README`, comments, commit messages — is
**English**, except `docs/guide/ru/`, `README.ru.md` and `CHANGELOG.ru.md`, which are Russian on
purpose for Russian-speaking participants and stay in step with their English twins. Read either
language, never ask which to use; a Russian question does not make the write-up Russian — write the
finding in English, explain it back in Russian. Quoted material (errors, log lines, UI strings) and
terms of art (`patch`, `offset`, tool names) stay in their original language.

**Russian text is written with the Russian skills loaded.** Load `ru-text` before touching
`docs/guide/ru/`, `README.ru.md`, `CHANGELOG.ru.md`, `docs/RUNBOOK.ru.md` or a Russian string in
`internal/i18n`: guillemets, «ё» everywhere, a non-breaking space before every em dash, an en dash in
ranges, on every Russian line. Load `simplified-technical-russian` (УТР, ГОСТ Р 58049—2017) when a
Russian page is written or rewritten: one meaning per word, active voice, sentences under twenty
words.

**Documentation is written with the writing skills loaded.** Load `technical-writing` before writing or
rewriting a README, a page under `docs/`, a guide section or a changelog entry, and `docs-sync-audit`
before a release sweep or whenever a code change may have left a document behind. The Russian pages add
the two skills above. A skill says what the page must say and how it is checked: read it before the
first sentence.

## 0. Read first

[`docs/DESCRIPTION.md`](docs/DESCRIPTION.md) — the design, invariants, credential model;
[`docs/IMPLEMENTATION_PLAN.md`](docs/IMPLEMENTATION_PLAN.md) — milestones and the task you probably
implement; [`docs/QUESTIONS.md`](docs/QUESTIONS.md) — decided and open questions, do not silently
re-decide them; [`docs/MN-API.md`](docs/MN-API.md) — the server's API; [`docs/RELEASE.md`](docs/RELEASE.md)
— branches, the tag, what must be proved; [`docs/LAB.md`](docs/LAB.md) — the acceptance lab;
[`docs/MAINTENANCE.md`](docs/MAINTENANCE.md) — this checkout. If a task contradicts them, stop and ask;
do not "fix" the document to match the code.

## 1. What this repository is

`termit-uv` (`cmd/uv`) installs and supervises a VLESS+XHTTP+TLS node on Debian: Xray config, ACME
certificate, decoy site, traffic rules, Cloudflare WARP, daily sync. `termit-mn` (`cmd/mn`) is the
server: registry, prober, credential derivation, subscriptions, admin CLI. One module, Debian 13,
amd64 and arm64; Linux behaviour sits behind build tags.

## 2. Non-negotiable rules

### 2.1 `references/` is read-only input, never part of the product

`references/autoXRAY-multi` and `references/Blitz` are third-party GPL-3.0 projects kept for study.
Never modify, move, rename, format or commit them (gitignored — unstage one you find staged), and
never copy their code: read for behaviour, write idiomatic Go. This project is AGPL-3.0 and those are
GPL-3.0.

### 2.2 The safety invariants are contracts, not suggestions

From `docs/DESCRIPTION.md` §11, restated because they are the easiest thing to break:

1. **Never mutate host routing or firewall state.** No `ip route`, `ip rule`, iptables, nftables: WARP
   only as the core's userspace WireGuard outbound or a loopback SOCKS5 sidecar, never a host tunnel.
2. **`unknown` is not `failed`.** A check that could not run changes **no state**; only a genuine
   negative moves a node.
3. **Validate before applying.** Atomic write, `xray -test`, then activate: hot update first,
   validated restart second, rollback on failure.
4. **Idempotency.** A re-run converges and never regenerates issued credentials, XHTTP paths or
   certificates.
5. **No secrets** in logs, metrics, error text, config examples or tests — agent keys, tokens, UUIDs,
   private keys, ACME account keys.
6. **Direct traffic stays direct.** SSH, the decoy and ACME work through every code path; a change
   that could capture host traffic is wrong.

### 2.3 Autonomous actions are narrow

The agent may restart its own services and rewrite Xray config. It must never reboot the host, change
`sshd` or `/etc/network`, install packages outside `internal/uv/install`'s list, delete user data
outside `/var/lib/termit` and its own files, or contact any host but the configured MN and ACME
directory, and Cloudflare's WARP endpoint and package repository while WARP is on.

## 3. Repository layout

```
cmd/uv, cmd/mn    the two binaries: subcommand dispatch and the interactive menu
internal/cred     pair-credential derivation (immutable vectors, §6)
internal/proto    API types, problem codes, vless URLs, profile parameters
internal/version  version, build metadata, api_version constants
internal/uv/…     agent, install, xray, service (renders a node's units), web, acme, warp, state
internal/mn/…     server, store (SQLite), probe, sub, sched, admin
internal/decoy, internal/termui   the masking site; the shared interactive front end
deploy/…          unit copies for readers, install scripts, release builder, vulnerability gate
                  (accepted advisories in deploy/vulnerabilities.json)
test/lab          SSH acceptance suite (tag `lab`) — the lab is the gate; docs/guide/ru mirrors docs
```

Shared code lives under `internal/` (one module, not a library). No `pkg/` unless a package is really
meant to be imported by another module.

## 4. Toolchain and commands

### 4.1 This development host

Portable **Go 1.27.5** under `.spike-out/tools/go` (gitignored, not on `PATH`). Start every shell with:

```powershell
$env:Path = "$(Get-Location)\.spike-out\tools\go\bin;" + $env:Path
$env:GOCACHE = "$(Get-Location)\.spike-out\gocache"
$env:GOMODCACHE = "$(Get-Location)\.spike-out\gomodcache"
$env:GOPATH = "$(Get-Location)\.spike-out\gopath"
```

The overrides are required: the sandbox denies writes to `%LOCALAPPDATA%` and the build fails with a
permission error instead of a compile error, and the same confinement breaks `curl.exe`, `git`'s
default TLS backend and .NET (`SEC_E_NO_CREDENTIALS`) while `node`, `git -c http.sslBackend=openssl`
and Go clients work — see `docs/MAINTENANCE.md` §4 before blaming the network. Build `golangci-lint`
from source with this toolchain: a prebuilt binary refuses a newer module. Go is pinned by the `go`
directive, patch included, because `govulncheck` gates on the toolchain that built the binary — no
`toolchain` line above CI's. **CGO is off** (`CGO_ENABLED=0`, pure-Go SQLite). `.golangci.yml` says
why `fmt.Fprint*` is outside `errcheck`.

### 4.2 Common commands

```bash
# Patterns are explicit: `references/` holds third-party Go source inside this module's tree.
go build ./cmd/... ./internal/...     # compile everything we own
go test ./cmd/... ./internal/...      # unit tests
go test -race ./internal/...          # race detector on library code
go vet ./cmd/... ./internal/...       # cheap correctness pass
go test ./deploy/...                  # release tool, vulnerability gate, exclusion list
go run ./deploy/vulngate ./cmd/... ./internal/...   # what CI's govulncheck step runs
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0   # once per toolchain
"$(go env GOPATH)/bin/golangci-lint" run ./cmd/... ./internal/...           # lint (CI gate)
go run ./cmd/uv --help                # and: go run ./cmd/mn init --domain mn.localhost --data-dir ./.dev/mn
gofmt -l cmd internal deploy test     # must print nothing
goimports -l cmd internal deploy      # must print nothing
go run ./deploy/release --version vX.Y.Z --out dist   # the release directory, as CI builds it
go run ./deploy/clean                 # drop artifacts and scratch; --dry-run lists them first
```

Windows: PowerShell equivalents or WSL; no `make`-only workflow, every target also a plain `go`
command here.

**Never run `go mod tidy` at the repository root**: it walks `references/Blitz/...` and adds the
MongoDB driver plus a dozen transitive dependencies. Tidy a copy holding only our code: copy `go.mod`,
`cmd` and `internal` into `.spike-out/tidy`, run `go mod tidy` there, copy `go.mod`/`go.sum` back.

### 4.3 Acceptance lab

Two Debian servers over SSH (an MN and, optionally, its replica) and two or three nodes; a manual
gate, not part of `go test ./cmd/... ./internal/...`. What the tests read, where the coordinates live,
the budget and what it cannot prove are in [`docs/LAB.md`](docs/LAB.md). Short version:
`go test -tags=lab -count=1 ./test/lab`, coordinates in the gitignored `.spike-out/lab.md`, never in
the repository, and a red test is repeated once before it is investigated.

## 5. Coding conventions

### Go

- Standard library first; a dependency needs §8's reason.
- `context.Context` on every function that does I/O; no `context.Background()` below `main`/tests.
- Errors: `%w` with context, typed errors where callers branch (`errUnknown`, `errCheckFailed`,
  `errNotDue`); never branch on error strings.
- `log/slog`, structured, one logger injected from `main`, redaction through the central helper.
- No global mutable state; constructors return fully wired structs; inject a `Clock`, never
  `time.Sleep`.
- Files: temp file in the same directory, `fsync`, `os.Rename` (helper in `internal/uv/state`); never
  truncate a live config.
- Platform code behind `*_linux.go` build tags with a non-Linux stub returning a clear error.
- Comments explain *why*, not *what*; table-driven tests, `t.Parallel()` where safe, golden files
  under `testdata/`.

### Configuration and state

- YAML, parsed strictly (`KnownFields(true)`), versioned (`schema_version`); state files are migrated,
  never discarded.
- Config in `/etc/termit/<component>/`, state in `/var/lib/termit/<component>/`, sockets in
  `/run/termit/<component>/`; generated *public* content (decoy tree, ACME webroot) in
  `/var/www/termit/`, because nginx runs unprivileged and cannot traverse `0750`.
- `0600` secrets, `0644` public files, `0750` directories; certificate keys always `0600` — the
  reference implementation's `0744` is a bug we do not repeat.

### Xray config generation

- `internal/uv/xray` owns a typed model; generate JSON from it, never by string templating.
- Deterministic output — stable ordering, no timestamps, no random values; golden tests compare the
  whole document.
- Profile parameters live in `internal/proto/profile.go`, so the client URI builder and the server
  generator cannot drift; `ParseVLESSUrl(BuildVLESSUrl(x))` round-trips are mandatory.
- After writing: `xray -test -config <path>`; on failure restore the previous file and name the
  failing line.

### Decoy site

- Templates are embedded (`go:embed`) and self-contained, with **no external hosts** (no CDN fonts,
  analytics, remote images): a decoy that phones home is a fingerprint.
- Deterministic from `(domain, seed, template)`; the seed is stored at install, and `termit-uv
  renew-site` regenerates the tree without stale files.
- **nginx serves the tree**; the agent never listens on `:80`/`:443`. The page, its nginx location and
  the fake-auth snippet come from one template's data, with a golden test covering both.
- **The server serves its own site from memory** (`internal/mn/server/decoy.go`): same generator, and
  no file tree to keep in step.

## 6. Domain rules that tests must enforce

1. `internal/cred` vectors are immutable once shipped; changing the derivation changes every node's
   credentials — a migration with a new `credential_epoch`, not a refactor.
2. The state machine is a pure function table (`state, event → state, side effects`); every `unknown`
   path keeps the current state. Test the cross-product, not just the happy path.
3. Subscription output is ordered and stable (label, then id): same peers ⇒ byte-identical response
   and ETag.
4. The sync response is the complete desired peer set; `changes` is informational. UV reconciles — a
   missed response must never leave a stale client behind.
5. Never trust MN data blindly: validate UV ids, domains, ports, paths and UUID syntax before writing
   them into an Xray config.

## 7. What a change must include

See §10, and `docs/RELEASE.md` §6 when the change goes into a release. Three rules it does not
repeat: a golden-file update **only** when the generated config genuinely changed, with the reason in
the commit; no test that needs the public internet or the lab in the default `go test` run; and a new
or changed CLI command or flag reaches the menu, or its absence is stated with a reason in
`docs/guide/menu.md` — the menu is a front end for the CLI, not a second, smaller one.
`TestEveryDocumentedCommandIsInTheMenuOrExplained` in both binaries fails when a command is in neither
place; the guide's "What the menu does not offer" is the other half of that contract.

## 8. Dependencies

Standard library, then `golang.org/x/…`, then a maintained module under a compatible licence
(Apache-2.0, MIT, BSD; **not** GPL/AGPL). Record the choice and the rejected alternative, and run
`govulncheck` after adding. No vendoring; the module graph stays small enough for `go mod graph` to be
reviewable. Decided already — do not revisit without a strong reason:

- **ACME** (`SPIKES.md` S6): `golang.org/x/crypto/acme`, not `lego` and not `autocert`. The challenge
  handler and the PEM layout are ours either way.
- **Config** (M1.1): `gopkg.in/yaml.v3`, because the loader needs strict unknown-field rejection and
  the owner edits the file by hand. Rejected: JSON (no comments) and a hand-written YAML subset.

**Before every release, check every dependency for a newer release and discuss any bump with the
owner.** That includes the Go toolchain and modules (`go list -m -u all`), the pinned binaries (Xray,
Hysteria, usque) and Cloudflare WARP's package. A bump to a higher version is a decision taken before
the release, not a surprise inside it; and when a dependency was bumped more than once between
releases, the changelog names only the version that ships.

## 9. Branches and releases

`main` is what a participant installs; nothing else is. The process exists so the tree behind a tag
has already passed CI and the lab.

| Branch | Purpose | CI |
|---|---|---|
| `main` | releases only, merged from `release/<version>` | build + tests, never publishes |
| `dev` | current development | build + tests, never publishes |
| `release/<version>` | stabilisation for one release, cut from `dev` | build + tests; the only branch a pre-release builds from |

- **No direct commits to `main`.** Work lands on `dev` and reaches `main` by merging
  `release/<version>`.
- **The version is written in four places and they must agree**: the branch name, the tag,
  `deploy/release --version` and the changelog heading. There is no version file to edit.
- **`push --force` is forbidden on `main` and `dev`.** Do not amend someone else's commit.
- **Align the documentation with the release number before the actual release.** The README status and
  planned sections in both languages, the changelog heading and any guide or reference that names the
  current release name the version being released — not the previous one — before tagging. A `p<n>`
  build may leave the previous release standing; a final release may not. `docs/RELEASE.md` §6 steps
  3 and 9 check this.
- **A final release carries no documentation its own publication falsifies.** The tree behind a
  `v<version>` tag is immutable and is what a participant reads, so before that tag sweep for claims
  that stop being true the moment it lands: "stays a pre-release until …", "the pass is
  outstanding", an asset list or install command the previous release changed, a "planned" item that
  has shipped. A `p<n>` build may leave them standing; a non-`p` one may not. `docs/RELEASE.md` §6
  steps 3–4 are the sweep — run it again after the last doc commit, not only at the branch cut.
  `0.8.0` is the example: the flag came off and the released README still called the release a
  pre-release.

Pre-releases, the counter, the final tag, the "latest" pointer, the production proof, the advisory
gate and the pre-tag checklist are in [`docs/RELEASE.md`](docs/RELEASE.md): read it before cutting a
`release/<version>`.

Commit hygiene: Conventional Commits (`feat(uv): …`, `fix(mn/probe): …`, `docs: …`), one logical
change per commit. Never commit `references/`, build output, `.dev/`, lab credentials, `*.pem`,
`*.key`, SQLite files or logs. After every push: `go run ./deploy/clean`.

## 10. Definition of done

1. `gofmt`/`goimports`/`go vet`/`golangci-lint` clean; `go test ./cmd/... ./internal/...` passes
   (`-race` for touched packages) and new logic has tests for its failure and `unknown` branches.
2. The relevant lab or Compose scenario passes, or the task names the one deferred and why.
3. Docs and `--help` reflect the change; `docs/RELEASE.md` §6 is the release-wide sweep.
4. No secret, lab address or reference copy in the diff.

## 11. Stop and ask

Ask before proceeding when a change would alter the credential derivation, the API contract or the
state machine; add a runtime dependency, a cgo requirement or a new long-running service; require
host firewall or routing changes, or anything that could affect non-proxied traffic; change what
`termit-uv uninstall` deletes; or contradict `docs/DESCRIPTION.md` — the document wins until we agree
to change it.

## 12. Anti-patterns (each is a defect from the reference implementations)

- `curl | bash` from an unpinned branch at install time. Pin versions; verify checksums.
- Interactive prompts in the install path. Flags and environment, `--yes` for unattended.
- Regenerating credentials or keys on re-run. Generate once, persist, reuse.
- `systemctl restart xray` as the answer to every change. Hot path first, restart as fallback.
- Treating "the port is listening" as "the proxy works". Probe end to end.
- One shared UUID for all clients, or a subscription token that doubles as a password. Secrets in URLs
  that end up in proxy logs, in error strings or in world-readable keys.
- Hardcoded domains, ports, paths and `Debian`-only assumptions. One config struct, validated at
  startup.
