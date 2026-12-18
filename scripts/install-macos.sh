#!/usr/bin/env bash
# =============================================================================
# T.A.M.K - Termux APK Manager Kit • macOS Installer
# Supports: macOS (Intel & Apple Silicon)
#
# Installs the single self-contained binary into ~/.local/bin. No
# assets are deployed and no shell rc file is edited: templates and
# the library catalog are embedded in the binary, and state lives in
# ~/.tamk. If ~/.local/bin is not on your PATH, the installer prints
# the line to add instead of editing your rc file for you.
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

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m'
BOLD='\033[1m'

log()  { echo -e "${BLUE}==>${NC} $1"; }
ok()   { echo -e "${GREEN}  ✓${NC} $1"; }
warn() { echo -e "${YELLOW}  ⚠${NC} $1"; }
err()  { echo -e "${RED}  ✗${NC} $1"; }

# The binary is the whole distribution: templates and the library
# catalog are embedded in it, so installation is copying one
# executable to a global location. Per-user state (tools, installed
# libraries, caches, keystores, optional overrides) lives in
# ~/.tamk and is created by tamk itself; installers never deploy
# assets there and never delete anything from it.

repo_root() {
    local script_dir
    script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    dirname "$script_dir"
}

detect_version() {
    local root="$1" version=""
    if command -v git &>/dev/null; then
        version=$(git -C "$root" describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || true)
    fi
    echo "${version:-1.0.0}"
}

# Build into a temp file in the destination directory and rename, so
# an interrupted install never leaves a truncated binary on the PATH
# and a running tamk is replaced atomically.
install_binary() {
    local root="$1" bin_dir="$2" version="$3"
    log "Installing T.A.M.K v${version} to $bin_dir/tamk..."
    mkdir -p "$bin_dir"
    INSTALL_TMP="$bin_dir/.tamk.tmp.$$"
    trap 'rm -f "$INSTALL_TMP"' EXIT
    if ! (cd "$root" && CGO_ENABLED=0 go build -trimpath \
        -ldflags="-s -w -X 'github.com/TheKingDevs/tamk/internal/config.Version=${version}'" \
        -o "$INSTALL_TMP" ./cmd/tamk) 2>"$LOG_DIR/tamk_build.log"; then
        err "Build failed:"
        tail -5 "$LOG_DIR/tamk_build.log"
        exit 1
    fi
    chmod 755 "$INSTALL_TMP"
    mv "$INSTALL_TMP" "$bin_dir/tamk"
    trap - EXIT
    ok "Binary installed at $bin_dir/tamk"
}

# Older installers deployed templates and the catalog into ~/.tamk.
# Those files are now user overrides and keep winning over the
# embedded assets, so a stale deployed copy would shadow every future
# binary. Warn, but never delete: they may be deliberate customizations.
warn_stale_overrides() {
    local state="${TAMK_HOME:-$HOME/.tamk}"
    if [[ -d "$state/templates" ]]; then
        warn "$state/templates exists: those files are template overrides and win over the templates embedded in the binary."
        warn "If you did not customize them, delete that directory to use the embedded templates."
    fi
    if [[ -f "$state/libs/libraries.json" ]]; then
        warn "$state/libs/libraries.json exists: it overrides the library catalog embedded in the binary."
        warn "If you did not customize it, delete that file to use the embedded catalog."
    fi
    if [[ -f "$state/bin/tamk" ]]; then
        warn "An older copy exists at $state/bin/tamk; the global binary above replaces it and the old copy can be removed."
    fi
}

check_macos() {
    if [[ "$(uname)" != "Darwin" ]]; then
        err "This script is for macOS only"
        exit 1
    fi
    ok "macOS detected ($(uname -m))"
}

check_go() {
    if ! command -v go &>/dev/null; then
        if ! command -v brew &>/dev/null; then
            warn "Homebrew not found. Installing..."
            /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
        fi
        warn "Go not found. Installing via Homebrew..."
        brew install go
    fi
    local ver
    ver=$(go version | sed -n 's/.*go\([0-9]*\.[0-9]*\).*/\1/p')
    ok "Go $ver found"
}

check_path() {
    local bin_dir="$1"
    case ":$PATH:" in
        *":$bin_dir:"*) ok "$bin_dir is on your PATH" ;;
        *)
            warn "$bin_dir is not on your PATH. Add this line to your shell rc file:"
            echo "    export PATH=\"$bin_dir:\$PATH\""
            ;;
    esac
}

main() {

    echo ""
    echo -e "${BLUE}╔══════════════════════════════════════╗${NC}"
    echo -e "${BLUE}║${NC}      ${BOLD}T.A.M.K Installer${NC}       ${BLUE}║${NC}"
    echo -e "${BLUE}║${NC}   macOS (Intel & Apple Silicon)            ${BLUE}║${NC}"
    echo -e "${BLUE}╚══════════════════════════════════════╝${NC}"
    echo ""

    check_macos
    check_go
    echo ""

    local root version bin_dir
    root="$(repo_root)"
    version="$(detect_version "$root")"
    bin_dir="$HOME/.local/bin"
    install_binary "$root" "$bin_dir" "$version"
    warn_stale_overrides
    check_path "$bin_dir"

    echo ""
    echo -e "${GREEN}╔══════════════════════════════════════╗${NC}"
    echo -e "${GREEN}║${NC}      ${BOLD}INSTALLATION COMPLETE${NC}          ${GREEN}║${NC}"
    echo -e "${GREEN}╚══════════════════════════════════════╝${NC}"
    echo ""
    echo -e "  ${BOLD}Next steps:${NC}"
    echo -e "    ${GREEN}tamk setup${NC}     Download SDK + keystore"
    echo -e "    ${GREEN}tamk create${NC}    Create a project"
    echo -e "    ${GREEN}tamk build${NC}     Build APK"
    echo ""
    echo -e "  ${CYAN}https://github.com/TheKingDevs/tamk${NC}"
    echo ""
}

main "$@"
