# No shebang on purpose: Termux has no interpreter at the standard
# /bin or /usr/bin paths, so a fixed interpreter line makes direct
# execution fail there with "bad interpreter". Without one, the
# invoking shell interprets this script; the next line re-execs it
# under bash when the invoking shell is not bash already.
[ -z "${BASH_VERSION:-}" ] && exec bash "$0" "$@"
# =============================================================================
# T.A.M.K - Toolkit for Android Management and Compilation • Legacy Installer
# This script redirects to the platform-specific installer.
# =============================================================================

# Same version derivation as the platform installers: git describe
# of this checkout, with the version in code as the fallback.
VERSION="1.0.0"
SETUP_ROOT="$(cd "$(dirname "$0")" 2>/dev/null && pwd)"
if [[ -n "$SETUP_ROOT" ]] && command -v git &>/dev/null; then
    DETECTED=$(git -C "$SETUP_ROOT" describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || true)
    VERSION="${DETECTED:-$VERSION}"
fi

RED='\033[0;31m'
GREEN='\033[0;32m'
BLUE='\033[0;34m'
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

tamk_installer_banner "Toolkit for Android Management and Compilation" "Installer · v${VERSION}"

# Detect platform
detect_platform() {
    case "$(uname -s)" in
        Linux*)
            if [[ -n "${TERMUX_VERSION:-}" ]] || [[ -d "/data/data/com.termux" ]] || [[ "${PREFIX:-}" == *"/com.termux"* ]]; then
                echo "termux"
            elif [[ -f /etc/os-release ]]; then
                . /etc/os-release
                case "$ID" in
                    debian|ubuntu|linuxmint|pop) echo "debian" ;;
                    arch|manjaro|endeavouros) echo "arch" ;;
                    fedora|rhel|centos) echo "fedora" ;;
                    alpine) echo "alpine" ;;
                    *) echo "linux" ;;
                esac
            else
                echo "linux"
            fi
            ;;
        Darwin*)
            echo "macos"
            ;;
        MINGW*|MSYS*|CYGWIN*)
            echo "windows"
            ;;
        *)
            echo "unknown"
            ;;
    esac
}

PLATFORM=$(detect_platform)

case "$PLATFORM" in
    termux)
        echo -e "${GREEN}Detected: Termux (Android)${NC}"
        echo "Running Termux installer..."
        echo ""
        TAMK_INSTALLER_BANNER_SHOWN=1 exec bash "$(dirname "$0")/scripts/install-termux.sh" "$@"
        ;;
    debian|arch|fedora|alpine|linux)
        echo -e "${GREEN}Detected: Linux ($PLATFORM)${NC}"
        echo "Running Linux installer..."
        echo ""
        TAMK_INSTALLER_BANNER_SHOWN=1 exec bash "$(dirname "$0")/scripts/install-linux.sh" "$@"
        ;;
    macos)
        echo -e "${GREEN}Detected: macOS${NC}"
        echo "Running macOS installer..."
        echo ""
        TAMK_INSTALLER_BANNER_SHOWN=1 exec bash "$(dirname "$0")/scripts/install-macos.sh" "$@"
        ;;
    windows)
        echo -e "${GREEN}Detected: Windows${NC}"
        echo "Please run install-windows.bat instead"
        echo ""
        echo -e "  ${BOLD}cmd.exe /c scripts\\install-windows.bat${NC}"
        exit 0
        ;;
    *)
        echo -e "${RED}Unknown platform: $(uname -s)${NC}"
        echo "Please use the appropriate installer from scripts/"
        exit 1
        ;;
esac
