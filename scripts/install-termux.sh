# No shebang on purpose: Termux has no interpreter at the standard
# /bin or /usr/bin paths, so a fixed interpreter line makes direct
# execution fail there with "bad interpreter". Without one, the
# invoking shell interprets this script; the next line re-execs it
# under bash when the invoking shell is not bash already.
[ -z "${BASH_VERSION:-}" ] && exec bash "$0" "$@"
# =============================================================================
# T.A.M.K - Toolkit for Android Management and Compilation • Installer
# Supports: Termux (Android)
#
# Installs the single self-contained binary into $PREFIX/bin, the one
# directory on Termux's default PATH. No assets are deployed and no
# shell rc file is edited: templates and the library catalog are
# embedded in the binary, and state lives in ~/.tamk.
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

# No escape codes into pipes, logs, NO_COLOR or dumb terminals.
if [ ! -t 1 ] || [ -n "${NO_COLOR:-}" ] || [ "${TERM:-}" = "dumb" ]; then
    RED='' GREEN='' YELLOW='' BLUE='' CYAN='' NC='' BOLD=''
fi

# --- Installer logo -------------------------------------------------------
# Art source: assets/logo.ascii in the repository (Android head +
# antennas + wordmark). Installers run standalone, outside the
# repo, so the art is embedded here between the heredoc markers; a
# test extracts it, strips the "|" robot-boundary marker and fails
# if it drifts from the asset file. Do not edit the art here alone.
tamk_print_installer_art() {
    local pad="$1" green="$2" blue="$3" nc="$4" line robot_part rest
    while IFS= read -r line; do
        robot_part="${line%%|*}"
        rest="${line#*|}"
        if [ "$rest" = "$line" ]; then rest=""; fi
        printf '%*s%s%s%s%s%s\n' "$pad" '' "$green" "$robot_part" "$nc" "$blue$rest$nc"
    done
}

tamk_installer_banner() {
    # setup-install.sh already showed the logo before handing off to
    # this platform installer; show it once per install flow. Running
    # this script directly still shows the art.
    if [ "${TAMK_INSTALLER_BANNER_SHOWN:-}" = "1" ]; then
        return 0
    fi
    local caption1="$1" caption2="${2:-}"
    local width="${COLUMNS:-}"
    if [ -z "$width" ]; then
        width=$(tput cols 2>/dev/null || echo 80)
    fi
    case "$width" in (*[!0-9]*|'') width=80 ;; esac
    local green='' blue='' gray='' nc=''
    if [ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-}" != "dumb" ]; then
        if [ "${COLORTERM:-}" = "truecolor" ] || [ "${COLORTERM:-}" = "24bit" ]; then
            green=$(printf '\033[38;2;61;220;132m')
            blue=$(printf '\033[1;38;2;56;189;248m')
            gray=$(printf '\033[38;2;139;148;158m')
        else
            green=$(printf '\033[92m')
            blue=$(printf '\033[1;96m')
            gray=$(printf '\033[90m')
        fi
        nc=$(printf '\033[0m')
    fi
    local pad=0
    echo ""
    if [ "$width" -ge 58 ]; then
        pad=$(( (width - 58) / 2 ))
        tamk_print_installer_art "$pad" "$green" "$blue" "$nc" <<'TAMK_INSTALLER_ART_FULL'
    ▀█▄            ▄█▀  |
      ▀█▄        ▄█▀    |    ██████   ███   ██   ██ ██   ██
        ▀█▄    ▄█▀      |      ██    ██ ██  ███ ███ ██  ██
      ▄▄▄████████▄▄▄    |      ██   ██   ██ ██ █ ██ ██ ██
    ▄████████████████▄  |      ██   ███████ ██   ██ ████
   ████████████████████ |      ██   ██   ██ ██   ██ ██ ██
   ████  ████████  ████ |      ██   ██   ██ ██   ██ ██  ██
   ████████████████████ |      ██   ██   ██ ██   ██ ██  ██
   ▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀ |
TAMK_INSTALLER_ART_FULL
    elif [ "$width" -ge 37 ]; then
        pad=$(( (width - 37) / 2 ))
        tamk_print_installer_art "$pad" "$green" "$blue" "$nc" <<'TAMK_INSTALLER_ART_COMPACT'
 ▀█▄    ▄█▀ |
   ▀█▄ ▄█▀  |
   ▄████▄   |  █████  ███  █   █ █   █
 ▄████████▄ |    █   █   █ ██ ██ █  █
████████████|    █   █████ █ █ █ ██
███  ██  ███|    █   █   █ █   █ █  █
████████████|    █   █   █ █   █ █   █
▀▀▀▀▀▀▀▀▀▀▀▀|
TAMK_INSTALLER_ART_COMPACT
    else
        printf 'TAMK\n'
    fi
    echo ""
    printf '%*s%s%s%s\n' "$pad" '' "$gray" "$caption1" "$nc"
    if [ -n "$caption2" ]; then
        printf '%*s%s%s%s\n' "$pad" '' "$gray" "$caption2" "$nc"
    fi
    echo ""
}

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

check_termux() {
    if [[ -z "${TERMUX_VERSION:-}" ]] && [[ ! -d "/data/data/com.termux" ]] && [[ "${PREFIX:-}" != *"/com.termux"* ]]; then
        err "This script is for Termux only"
        echo "  Use install-linux.sh for other Linux distros"
        exit 1
    fi
    ok "Termux detected"
}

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

check_go() {
    if ! command -v go &>/dev/null; then
        warn "Go not found. Installing..."
        pkg install -y golang
    fi
    check_go_version "$1"
}

main() {

    tamk_installer_banner "Toolkit for Android Management and Compilation" "Installer · Termux (Android)"

    check_termux
    check_go "$(repo_root)"
    echo ""

    local root version prefix
    root="$(repo_root)"
    version="$(detect_version "$root")"
    prefix="${PREFIX:-/data/data/com.termux/files/usr}"
    install_binary "$root" "$prefix/bin" "$version"
    warn_stale_overrides

    echo ""
    echo -e "${GREEN}${BOLD}✓ INSTALLATION COMPLETE${NC}"
    echo ""
    echo -e "  ${BOLD}Next steps:${NC}"
    echo -e "    ${GREEN}tamk setup${NC}     Build tools + debug keystore"
    echo -e "    ${GREEN}tamk create${NC}    Create a project"
    echo -e "    ${GREEN}tamk build${NC}     Build APK"
    echo ""
    echo -e "  ${CYAN}https://github.com/TheKingDevs/tamk${NC}"
    echo ""
}

main "$@"
