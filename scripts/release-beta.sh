#!/bin/sh
# Build the experimental Gecko beta release artifacts.
#
# This script only builds. It never creates a tag or a
# release: publishing is a separate, explicit step the owner
# approves, and the exact command is printed at the end.
#
# Why local and not CI: the beta is built with the Gecko
# toolchain, which is not published for CI runners to fetch,
# so the artifacts are built where the toolchain is installed
# and uploaded with the GitHub CLI. The official Go release
# keeps its tag-driven workflows on the main line; nothing
# here touches them.
#
# Usage: scripts/release-beta.sh [version] [--allow-dirty]
#   version       prerelease version to stamp, without the
#                 leading "v" (default: the version in
#                 gecko/gecko.json, e.g. 2.0.0-beta). A
#                 stable version is refused: this script
#                 only ever builds the experimental line.
#   --allow-dirty build from a dirty tree, stamping the
#                 commit with a -dirty suffix. Proof builds
#                 only; release artifacts come from a clean,
#                 committed tree.
#
# Environment:
#   GECKO_BIN / GPM_BIN   toolchain binaries (default: found
#                         on PATH, then in the standard
#                         install prefixes)
#   OUT_DIR               artifact directory (default:
#                         dist-beta/<version> at the repo root)
#   TAMK_BETA_STRIP=1     build with `gecko build -strip`.
#                         Off by default: measured on
#                         2026-12-22 it shrinks the linux
#                         binary by about 15% but panic
#                         traces and debuggers lose symbol
#                         names, and an experimental beta
#                         needs those diagnostics more than
#                         the bytes. Opt in explicitly only.
set -eu

cd "$(dirname "$0")/.."
ROOT=$(pwd)

VERSION=""
ALLOW_DIRTY=0
for arg in "$@"; do
  case "$arg" in
    --allow-dirty) ALLOW_DIRTY=1 ;;
    -*) echo "release-beta: unknown option $arg" >&2; exit 2 ;;
    *) VERSION=$arg ;;
  esac
done
if [ -z "$VERSION" ]; then
  VERSION=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' gecko/gecko.json | head -1)
fi
VERSION=${VERSION#v}
case "$VERSION" in
  *-* ) ;;
  *) echo "release-beta: $VERSION is not a prerelease version; refusing to stamp a stable release from the beta line" >&2; exit 2 ;;
esac
if ! printf '%s' "$VERSION" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+-[0-9A-Za-z.-]+$'; then
  echo "release-beta: invalid version $VERSION (expected MAJOR.MINOR.PATCH-prerelease)" >&2
  exit 2
fi

find_tool() {
  # $1 = env override value, $2 = binary name
  if [ -n "$1" ]; then printf '%s' "$1"; return; fi
  if command -v "$2" >/dev/null 2>&1; then command -v "$2"; return; fi
  for dir in "${PREFIX:-}/bin" "$HOME/.local/bin" "$HOME/workspace/gecko/bin"; do
    if [ -n "$dir" ] && [ -x "$dir/$2" ]; then printf '%s' "$dir/$2"; return; fi
  done
  echo "release-beta: $2 not found; install the Gecko toolchain or set GECKO_BIN/GPM_BIN" >&2
  exit 1
}
GECKO=$(find_tool "${GECKO_BIN:-}" gecko)
GPM=$(find_tool "${GPM_BIN:-}" gpm)

# Record which toolchain builds the artifacts, and warn (never
# block) when it clearly predates the beta's floor. The floor
# is Gecko master 6c45553 or newer (network-confined
# gpm/driver, checksum-database transparency verification and
# the crypto/tls cross-signature fix), evaluated against the
# full beta suite on 2026-12-30; see
# documentation/GECKO_MIGRATION.md. The binary only reports
# v1.0.0, so the probe below can only catch toolchains older
# than the `cache` command — the builder still has to point
# GECKO_BIN/GPM_BIN at a distribution built from the floor
# commit or newer.
echo "release-beta: toolchain $("$GECKO" version 2>/dev/null || echo unknown) at $GECKO"
if ! "$GECKO" cache --help >/dev/null 2>&1; then
  echo "release-beta: warning: this Gecko has no 'cache' command;" >&2
  echo "release-beta: it predates the evaluated floor, Gecko" >&2
  echo "release-beta: master 6c45553. Artifacts may differ." >&2
fi
STRIP_FLAG=""
if [ "${TAMK_BETA_STRIP:-}" = 1 ]; then
  STRIP_FLAG="-strip"
  echo "release-beta: TAMK_BETA_STRIP=1, building stripped artifacts"
fi

COMMIT=$(git rev-parse --short HEAD)
if [ -n "$(git status --porcelain)" ]; then
  if [ "$ALLOW_DIRTY" != 1 ]; then
    echo "release-beta: working tree is dirty; commit first, or pass --allow-dirty for a proof build" >&2
    exit 1
  fi
  COMMIT="$COMMIT-dirty"
fi
DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
OUT_DIR=${OUT_DIR:-"$ROOT/dist-beta/$VERSION"}
mkdir -p "$OUT_DIR"

# The linker stages the Windows artifact (the embedded tool
# set makes it ~140 MB) through the temp directory, which is
# a small tmpfs on some machines and fails the link with "no
# space left on device". Build through a temp directory next
# to the artifacts instead, and remove it afterwards.
BUILD_TMP="$OUT_DIR/.build-tmp"
mkdir -p "$BUILD_TMP"
trap 'rm -rf "$BUILD_TMP"' EXIT INT TERM
TMPDIR=$BUILD_TMP
export TMPDIR

# The version stamp: the linker's -X flag carried in GKFLAGS,
# the Gecko equivalent of the official line's -ldflags -X.
# The quoted form is required; a repeated -ldflags keeps only
# the last one.
export GKFLAGS="-ldflags=\"-X=tamk/config.Version=$VERSION -X=tamk/config.Commit=$COMMIT -X=tamk/config.Date=$DATE\""

echo "release-beta: version $VERSION, commit $COMMIT, built $DATE"
(cd gecko && "$GPM" install)

# Same asset names as the official release, so `tamk update`
# picks the exact platform file and SHA256SUMS.txt.
for target in linux/amd64 linux/arm64 android/arm64 darwin/arm64 windows/amd64; do
  os=${target%/*}
  arch=${target#*/}
  suffix=""
  [ "$os" = windows ] && suffix=".exe"
  out="$OUT_DIR/tamk-$os-$arch$suffix"
  echo "release-beta: building $target"
  (cd gecko && "$GECKO" build $STRIP_FLAG -os "$os" -arch "$arch" -o "$out" .)
done

# Prove the stamp landed before anything is checksummed: the
# linux binary must report the exact version, commit and the
# experimental notice. A stamp that silently did not apply
# must never reach a release.
case "$(uname -s)/$(uname -m)" in
  Linux/x86_64)
    report=$("$OUT_DIR/tamk-linux-amd64" version)
    printf '%s\n' "$report"
    printf '%s' "$report" | grep -q "v$VERSION (experimental)" || {
      echo "release-beta: built binary does not report v$VERSION (experimental); stamp did not land" >&2; exit 1; }
    printf '%s' "$report" | grep -q "Commit: $COMMIT" || {
      echo "release-beta: built binary does not report commit $COMMIT; stamp did not land" >&2; exit 1; }
    ;;
  *)
    echo "release-beta: not on linux/amd64, stamp proof skipped on this machine" >&2
    ;;
esac

# Release notes from the honest template in documentation/,
# with this build's version, commit and date filled in.
sed -e "s/{{VERSION}}/$VERSION/g" -e "s/{{COMMIT}}/$COMMIT/g" -e "s/{{DATE}}/$DATE/g" \
  documentation/BETA_RELEASE_NOTES.md > "$OUT_DIR/RELEASE_NOTES.md"

(cd "$OUT_DIR" && sha256sum tamk-* > SHA256SUMS.txt && sha256sum -c SHA256SUMS.txt)

echo
echo "release-beta: artifacts in $OUT_DIR"
ls -l "$OUT_DIR"
echo
echo "Nothing was published. To publish this exact build as a"
echo "prerelease (owner approval required), run:"
echo
echo "  gh release create v$VERSION --prerelease --target $COMMIT \\"
echo "    --title \"tamk v$VERSION (experimental Gecko beta)\" \\"
echo "    --notes-file $OUT_DIR/RELEASE_NOTES.md \\"
echo "    $OUT_DIR/tamk-linux-amd64 $OUT_DIR/tamk-linux-arm64 \\"
echo "    $OUT_DIR/tamk-android-arm64 $OUT_DIR/tamk-darwin-arm64 \\"
echo "    $OUT_DIR/tamk-windows-amd64.exe $OUT_DIR/SHA256SUMS.txt"
