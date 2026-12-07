#!/bin/sh
# Termit node bootstrap.
#
# Installs one node on a Debian host: fetch the release archive for this architecture, verify it against
# the release's SHA256SUMS, unpack it, install the binary, then let `termit-uv init` converge the host and
# `termit-uv enroll` register it. Run from an unpacked archive, it installs from the tree it sits in and
# downloads nothing.
#
# Nothing here is interactive and nothing is piped from a branch: without --version the release is the
# newest published one, the checksum is checked before the binary is installed, and a mismatch aborts
# before anything is written.
#
#   uv.sh --wizard
#   uv.sh --version v0.4.1 --domain node1.example.net --email you@example.com \
#         --mn https://mn.example.com --invite ABCD-EFGH-IJKL
#
# Re-running it is the upgrade path: the binary is replaced and `termit-uv init` converges, which never
# regenerates the node's identity, its Xray path or its certificate.
set -eu

PROGRAM=termit-uv
INSTALL_DIR=/usr/bin
CONFIG=/etc/termit/uv/config.yaml

# The release directory. A mirror, a file:// URL or a local path all work; the checksum is what
# matters, not where the bytes came from.
BASE_URL=${TERMIT_RELEASE_BASE:-https://github.com/shogun-kub/termit/releases/download}

VERSION=
LATEST=0
VERSION_SET=0
DOMAIN=
EMAIL=
MN_URL=
INVITE=
ACME_CA=
WARP=all
WARP_SET=0
NO_ENROLL=0
WIZARD=0
DRY_RUN=0
CHECKSUM_FILE=
EXPECTED_SHA256=

say() { printf '%s\n' "$*"; }
die() {
	printf 'uv.sh: %s\n' "$*" >&2
	exit 1
}

# latest_tag prints the tag the `releases/latest` redirect points at, with whichever downloader the host
# has. GNU wget stops at the first redirect and calls that an error, so only its headers are read and its
# exit status is ignored; an empty answer is the caller's to report.
latest_tag() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSLI -o /dev/null -w '%{url_effective}' "$LATEST_URL" 2>/dev/null
	elif command -v wget >/dev/null 2>&1; then
		wget -qS --max-redirect=0 -O /dev/null "$LATEST_URL" 2>&1 |
			sed -n 's/^[[:space:]]*Location: //p' | tail -n 1
	else
		return 1
	fi
}

usage() {
	cat <<'EOF'
Usage: uv.sh --version VERSION [--domain NAME] [options]

Install or upgrade one Termit node. Must run as root on Debian 13, amd64 or arm64.

Required on a first install:
  --domain NAME            the node's public name; its A/AAAA record must already point here
  --mn URL                 management server URL, e.g. https://mn.example.com
  --invite CODE            invite code from `termit-mn invite create`

  With --wizard the last three are questions instead of flags.

Options:
  --version VERSION        release to install, e.g. v0.4.1 or v0.4.1p1
                           (default: the newest published release)
  --email ADDRESS          ACME account contact
  --acme-ca URL            ACME directory; default is Let's Encrypt production
  --acme-skip-tls-verify   do not verify the ACME endpoint (lab only)
  --warp MODE              all (default), selected or off
  --warp-selected LIST     domains that use WARP in selected mode
  --no-warp                opt out of WARP and exit directly
  --no-enroll              install only; run `termit-uv enroll` yourself
  --wizard                 install, then ask every question instead of taking the flags above
  --dry-run                report what `termit-uv init` would change, touch nothing
  --base-url URL|PATH      release directory (default: the GitHub releases page)
  --checksum-file PATH     local SHA256SUMS for the archive, when the mirror does not serve one
  --sha256 HEX             expected digest of the binary, for a private build
  --install-dir DIR        where the binary goes (default: /usr/bin)
  --config PATH            configuration path (default: /etc/termit/uv/config.yaml)
  -h, --help               this text

A release is one archive per architecture. Unpack it and run `./uv.sh` from the directory it made, and
nothing is downloaded; run the script on its own and it fetches the archive, checks it against the
release's SHA256SUMS, and installs the binary from it.

The invite code is a secret: it is passed on the command line, so it appears in `ps` for the duration
of the run. Revoke it afterwards if that matters to you (`termit-mn invite revoke`).
EOF
}

need() {
	[ $# -ge 2 ] || die "$1 needs a value"
}

while [ $# -gt 0 ]; do
	case $1 in
	--version)
		need "$@"
		VERSION=$2
		VERSION_SET=1
		shift 2
		;;
	--domain)
		need "$@"
		DOMAIN=$2
		shift 2
		;;
	--email)
		need "$@"
		EMAIL=$2
		shift 2
		;;
	--mn)
		need "$@"
		MN_URL=$2
		shift 2
		;;
	--invite)
		need "$@"
		INVITE=$2
		shift 2
		;;
	--acme-ca)
		need "$@"
		ACME_CA=$2
		shift 2
		;;
	--acme-skip-tls-verify)
		ACME_SKIP=1
		shift
		;;
	--warp)
		need "$@"
		WARP=$2
		WARP_SET=1
		shift 2
		;;
	--warp-selected)
		need "$@"
		WARP_SELECTED=$2
		shift 2
		;;
	--no-warp)
		WARP=off
		WARP_SET=1
		shift
		;;
	--no-enroll)
		NO_ENROLL=1
		shift
		;;
	--wizard)
		WIZARD=1
		shift
		;;
	--dry-run)
		DRY_RUN=1
		shift
		;;
	--base-url)
		need "$@"
		BASE_URL=$2
		shift 2
		;;
	--checksum-file)
		need "$@"
		CHECKSUM_FILE=$2
		shift 2
		;;
	--sha256)
		need "$@"
		EXPECTED_SHA256=$2
		shift 2
		;;
	--install-dir)
		need "$@"
		INSTALL_DIR=$2
		shift 2
		;;
	--config)
		need "$@"
		CONFIG=$2
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		die "unknown argument $1 (see --help)"
		;;
	esac
done

[ "$(id -u)" = 0 ] || die "run this as root"
[ "$(uname -s)" = Linux ] || die "this installs a Linux node; the current system is $(uname -s)"

case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) die "unsupported architecture $(uname -m); Termit ships linux/amd64 and linux/arm64" ;;
esac

# A local path is a file:// URL: the same checksum, and no downloader at all, for a mirror on a USB stick.
case "$BASE_URL" in
/*) BASE_URL="file://$BASE_URL" ;;
esac

# Without --version the release is the newest published one. `releases/latest` is a redirect to its tag,
# so following it answers the question in one request, with no API token and no rate limit — and it
# never returns a pre-release, which is what a participant should install. A mirror or a local directory
# has no such redirect, and there the version has to be named.
if [ "$VERSION_SET" = 0 ]; then
	case "$BASE_URL" in
	*/) BASE_URL=${BASE_URL%/} ;;
	esac
	# The base is the *download* directory; the redirect that names the newest release lives one level up.
	case "$BASE_URL" in
	*/download) LATEST_URL="${BASE_URL%/download}/latest" ;;
	*) LATEST_URL="$BASE_URL/latest" ;;
	esac
	case "$BASE_URL" in
	file://*) die "the newest release cannot be looked up in $BASE_URL; pass --version" ;;
	esac
	tag=$(latest_tag) ||
		die "cannot look up the newest release at $LATEST_URL (needs curl or wget); pass --version"
	[ -n "$tag" ] || die "cannot look up the newest release at $LATEST_URL; pass --version"
	tag=${tag##*/}
	case "$tag" in
	v[0-9]*.[0-9]*.[0-9]*) VERSION=$tag LATEST=1 ;;
	*) die "$LATEST_URL did not point at a release tag (got '$tag'); pass --version" ;;
	esac
fi

case "$VERSION" in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) die "--version wants a tag such as v0.4.1 or v0.4.1p1, not '$VERSION'" ;;
esac

ASSET="${PROGRAM}_${VERSION}_linux_${ARCH}"
ARCHIVE="termit_${VERSION}_linux_${ARCH}.tar.gz"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT INT TERM
SELF_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

fetch() { # fetch URL DEST; non-zero on failure, so the caller can say what was being fetched
	# A local mirror is a file:// URL, and cp is the only reader that always works: GNU wget has no
	# file:// support at all, so a host without curl could not install from one it was told to use.
	case "$1" in
	file://*)
		cp "${1#file://}" "$2"
		return $?
		;;
	esac
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1" || return 1
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" || return 1
	else
		die "neither curl nor wget is installed"
	fi
}

verify() { # verify FILE WANT; the digest is checked before anything is installed
	command -v sha256sum >/dev/null 2>&1 || die "sha256sum is not available"
	actual=$(sha256sum "$1" | awk '{ print $1 }')
	[ "$actual" = "$2" ] || die "checksum mismatch for $(basename "$1"): expected $2, got $actual"
}

sumOf() { # sumOf NAME SUMS; one file's digest out of a SHA256SUMS file
	awk -v want="$1" '
		{ name = $2; sub(/^\*/, "", name); if (name == want) { print $1; exit } }
	' "$2"
}

if [ "$LATEST" = 1 ]; then
	say "release:  $VERSION ($ARCH, the newest published one; pin one with --version)"
else
	say "release:  $VERSION ($ARCH)"
fi

# The archives are the only place a binary is published. An operator who unpacked the release already has
# the tree; everybody else downloads the one archive that matches the architecture and checks it against
# the release's SHA256SUMS before a byte of it is used.
if [ -f "$SELF_DIR/$ASSET" ]; then
	TREE=$SELF_DIR
	say "source:   $SELF_DIR (unpacked archive, nothing is downloaded)"
else
	outer=$CHECKSUM_FILE
	if [ -z "$outer" ]; then
		outer="$WORK/release-SHA256SUMS"
		fetch "$BASE_URL/$VERSION/SHA256SUMS" "$outer" ||
			die "the release has no SHA256SUMS; refusing to install an unverified archive"
	fi
	want=$(sumOf "$ARCHIVE" "$outer")
	[ -n "$want" ] || die "$ARCHIVE is not listed in $(basename "$outer"); refusing to install it"
	say "fetching: $BASE_URL/$VERSION/$ARCHIVE"
	fetch "$BASE_URL/$VERSION/$ARCHIVE" "$WORK/$ARCHIVE" ||
		die "cannot download $BASE_URL/$VERSION/$ARCHIVE"
	verify "$WORK/$ARCHIVE" "$want"
	# Its own directory: the archive's names land there, and nothing already on the host is touched.
	mkdir "$WORK/tree"
	tar -xzf "$WORK/$ARCHIVE" -C "$WORK/tree" || die "cannot unpack $ARCHIVE"
	TREE=$WORK/tree
	[ -f "$TREE/$ASSET" ] || die "$ARCHIVE holds no $ASSET"
fi

# The expected digest comes from --sha256 or the sums that travel with the binary. There is no third: an
# unverified binary is not installed.
if [ -n "$EXPECTED_SHA256" ]; then
	expected=$EXPECTED_SHA256
	say "checksum: from --sha256"
else
	sums=$TREE/SHA256SUMS
	[ -f "$sums" ] || die "the release carries no SHA256SUMS; refusing to install an unverified binary"
	expected=$(sumOf "$ASSET" "$sums")
	[ -n "$expected" ] || die "$ASSET is not listed in the checksum file; refusing to install it"
	say "checksum: from the release's SHA256SUMS"
fi
verify "$TREE/$ASSET" "$expected"
say "verified: $expected"
chmod 0755 "$TREE/$ASSET"

if [ "$DRY_RUN" = 1 ]; then
	# The binary is verified but not installed: it runs from the unpacked tree so the host is
	# untouched even when the download itself is suspect.
	say "dry run: nothing is installed and nothing is changed"
	PROGRAM_BIN="$TREE/$ASSET"
else
	install -m 0755 "$TREE/$ASSET" "$INSTALL_DIR/$PROGRAM"
	say "installed: $INSTALL_DIR/$PROGRAM"
	PROGRAM_BIN="$INSTALL_DIR/$PROGRAM"
fi

# `termit-uv init` is the convergence: on a first run it installs everything, on a re-run it changes only
# what drifted and never regenerates the identity, the path or the certificate.
if [ "$WIZARD" = 1 ]; then
	if [ "$DRY_RUN" = 1 ]; then
		say "dry run: the wizard would run next"
		exit 0
	fi
	# The wizard asks what the flags above would have said, and hands the terminal to itself.
	exec "$PROGRAM_BIN" wizard --config "$CONFIG"
fi

set -- init --config "$CONFIG"
if [ -n "$DOMAIN" ]; then
	set -- "$@" --domain "$DOMAIN"
fi
if [ -n "$MN_URL" ]; then
	# The URL belongs in the configuration, not only in the enroll call: the agent reads mn.url on every
	# cycle, and a node that enrolled with the flag alone cannot sync.
	set -- "$@" --mn "$MN_URL"
fi
if [ -n "$EMAIL" ]; then
	set -- "$@" --email "$EMAIL"
fi
if [ -n "${ACME_CA:-}" ]; then
	set -- "$@" --acme-ca "$ACME_CA"
fi
if [ "${ACME_SKIP:-0}" = 1 ]; then
	set -- "$@" --acme-skip-tls-verify
fi
if [ "$WARP_SET" = 1 ]; then
	if [ "$WARP" = selected ]; then
		[ -n "${WARP_SELECTED:-}" ] || die "--warp selected needs --warp-selected"
		set -- "$@" --warp selected --warp-selected "$WARP_SELECTED"
	else
		set -- "$@" --warp "$WARP"
	fi
fi
if [ "$DRY_RUN" = 1 ]; then
	set -- "$@" --dry-run
fi

say "running: $PROGRAM $*"
"$PROGRAM_BIN" "$@"

if [ "$DRY_RUN" = 1 ]; then
	exit 0
fi
if [ "$NO_ENROLL" = 1 ]; then
	say "not enrolling: run \`$PROGRAM enroll --mn URL --invite CODE\` when you are ready"
	exit 0
fi
if [ -z "$MN_URL" ]; then
	say "no --mn given: the node is installed and stands alone"
	exit 0
fi
[ -n "$INVITE" ] || die "--invite is required to enroll; pass --no-enroll to skip enrollment"

say "enrolling with $MN_URL"
"$PROGRAM_BIN" enroll --mn "$MN_URL" --invite "$INVITE"
say "done: $PROGRAM status"
