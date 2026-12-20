# No shebang on purpose: Termux has no interpreter at the standard
# /bin or /usr/bin paths, so a fixed interpreter line makes direct
# execution fail there with "bad interpreter". Without one, the
# invoking shell interprets this script; the next line re-execs it
# under bash when the invoking shell is not bash already.
[ -z "${BASH_VERSION:-}" ] && exec bash "$0" "$@"
# =============================================================================
# T.A.M.K - Update Script
# Runs vet and tests, builds the binary from this checkout, and
# replaces the globally installed executable in place. Templates and
# the library catalog are embedded in the binary, so nothing is
# deployed anywhere else; per-user state and overrides in ~/.tamk are
# never touched.
# =============================================================================

set -euo pipefail

# Temporary files must not assume /tmp: Termux has no usable /tmp at
# the standard path; its temp dir is $PREFIX/tmp, with TMPDIR pointing
# there only when the environment is intact.
tamk_tmp_dir() {
    if [ -n "${TMPDIR:-}" ] && [ -d "$TMPDIR" ] && [ -w "$TMPDIR" ]; then
        echo "$TMPDIR"
    elif [ -n "${PREFIX:-}" ]; then
        mkdir -p "$PREFIX/tmp" && echo "$PREFIX/tmp"
    elif [ -n "${HOME:-}" ]; then
        mkdir -p "$HOME/.cache/tamk" && echo "$HOME/.cache/tamk"
    else
        mktemp -d
    fi
}
LOG_DIR="$(tamk_tmp_dir)"
mkdir -p "$LOG_DIR"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(dirname "$SCRIPT_DIR")"
STATE_DIR="${TAMK_HOME:-$HOME/.tamk}"

# The global install location per platform, matching the installers.
if [[ -n "${TERMUX_VERSION:-}" ]] || [[ "${PREFIX:-}" == *"/com.termux"* ]] || [[ -d "/data/data/com.termux" ]]; then
    BIN_DIR="${PREFIX:-/data/data/com.termux/files/usr}/bin"
else
    BIN_DIR="$HOME/.local/bin"
fi

VERSION="1.0.0"
if command -v git &>/dev/null; then
    DETECTED=$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || true)
    VERSION="${DETECTED:-$VERSION}"
fi

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m'
BOLD='\033[1m'

log()      { echo -e "${BLUE}==>${NC} $1"; }
ok()       { echo -e "${GREEN}  \xE2\x9C\x93${NC} $1"; }
warn()     { echo -e "${YELLOW}  \xE2\x9A\xA0${NC} $1"; }
err()      { echo -e "${RED}  \xE2\x9C\x97${NC} $1"; }
section()  { echo ""; echo -e "${BOLD}${CYAN}$1${NC}"; echo ""; }

# Fail early when the installed Go is older than go.mod requires:
# the build would fail later with a toolchain error that names
# neither the installed version nor the minimum.
check_go_version() {
    local root="$1" min ver
    min=$(sed -n 's/^go \([0-9][0-9.]*\).*/\1/p' "$root/go.mod" 2>/dev/null | head -1)
    ver=$(go version | sed -n 's/.*go\([0-9][0-9.]*\).*/\1/p')
    if [[ -z "$min" || -z "$ver" ]]; then
        return 0
    fi
    local IFS=.
    # shellcheck disable=SC2206
    local min_parts=($min) ver_parts=($ver)
    unset IFS
    local i
    for i in 0 1 2; do
        local m="${min_parts[i]:-0}" v="${ver_parts[i]:-0}"
        if (( v > m )); then
            break
        elif (( v < m )); then
            err "Go $ver is too old: tamk needs Go $min or newer (see go.mod). Update Go, then run this installer again."
            exit 1
        fi
    done
    ok "Go $ver found (needs $min+)"
}

validate_go() {
    if ! command -v go &>/dev/null; then
        err "Go is not installed"
        exit 1
    fi
    check_go_version "$REPO_ROOT"
}

run_vet() {
    log "Running go vet..."
    if (cd "$REPO_ROOT" && go vet ./...) >"$LOG_DIR/tamk_vet.log" 2>&1; then
        ok "go vet passed"
    else
        err "go vet failed:"
        cat "$LOG_DIR/tamk_vet.log"
        exit 1
    fi
}

run_tests() {
    log "Running go tests..."
    if (cd "$REPO_ROOT" && go test ./... -count=1) >"$LOG_DIR/tamk_test.log" 2>&1; then
        ok "All tests passed"
    else
        err "Tests failed:"
        cat "$LOG_DIR/tamk_test.log"
        exit 1
    fi
}

# Build into a temp file in the destination directory and rename, so
# the installed binary is replaced atomically and an interrupted
# update never leaves a truncated executable on the PATH.
install_binary() {
    log "Building and installing T.A.M.K v${VERSION} to $BIN_DIR/tamk..."
    mkdir -p "$BIN_DIR"
    INSTALL_TMP="$BIN_DIR/.tamk.tmp.$$"
    trap 'rm -f "$INSTALL_TMP"' EXIT
    if ! (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -trimpath \
        -ldflags="-s -w -X 'github.com/TheKingDevs/tamk/internal/config.Version=${VERSION}' -X 'github.com/TheKingDevs/tamk/internal/config.Commit=$(git -C "$REPO_ROOT" log --format=%h -1 2>/dev/null || echo unknown)' -X 'github.com/TheKingDevs/tamk/internal/config.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ)'" \
        -o "$INSTALL_TMP" ./cmd/tamk) >"$LOG_DIR/tamk_build.log" 2>&1; then
        err "Build failed:"
        cat "$LOG_DIR/tamk_build.log"
        exit 1
    fi
    chmod 755 "$INSTALL_TMP"
    mv "$INSTALL_TMP" "$BIN_DIR/tamk"
    trap - EXIT
    ok "Binary installed at $BIN_DIR/tamk"
}

# Older installers deployed templates and the catalog into the state
# directory. Those files are now user overrides and keep winning over
# the embedded assets; warn, but never delete them.
warn_stale_overrides() {
    if [[ -d "$STATE_DIR/templates" ]]; then
        warn "$STATE_DIR/templates exists: those files are template overrides and win over the embedded templates."
        warn "If you did not customize them, delete that directory to use the embedded templates."
    fi
    if [[ -f "$STATE_DIR/libs/libraries.json" ]]; then
        warn "$STATE_DIR/libs/libraries.json overrides the embedded library catalog."
        warn "If you did not customize it, delete that file to use the embedded catalog."
    fi
}

verify_install() {
    log "Verifying installation..."
    if [[ ! -x "$BIN_DIR/tamk" ]]; then
        err "Binary not found or not executable at $BIN_DIR/tamk"
        exit 1
    fi
    "$BIN_DIR/tamk" version
    ok "Binary version check passed"
}

main() {
    echo ""
    echo -e "${BLUE}╔══════════════════════════════════════╗${NC}"
    echo -e "${BLUE}║${NC}      ${BOLD}T.A.M.K Update v${VERSION}${NC}         ${BLUE}║${NC}"
    echo -e "${BLUE}║${NC}   Test → Build → Install binary      ${BLUE}║${NC}"
    echo -e "${BLUE}╚══════════════════════════════════════╝${NC}"

    section "[1/3] Validating environment"
    validate_go

    section "[2/3] Running quality checks"
    run_vet
    run_tests

    section "[3/3] Installing binary"
    install_binary
    warn_stale_overrides
    verify_install

    echo ""
    echo -e "${GREEN}╔══════════════════════════════════════╗${NC}"
    echo -e "${GREEN}║${NC}      ${BOLD}UPDATE COMPLETE${NC}                  ${GREEN}║${NC}"
    echo -e "${GREEN}╚══════════════════════════════════════╝${NC}"
    echo ""
    echo -e "  ${BOLD}Summary:${NC}"
    echo -e "    Binary:  ${CYAN}$BIN_DIR/tamk${NC}"
    echo -e "    Version: ${CYAN}$VERSION${NC}"
    echo -e "    State:   ${CYAN}$STATE_DIR${NC} (untouched)"
    echo ""
}

main "$@"
