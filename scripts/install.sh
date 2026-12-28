#!/bin/sh
set -eu

# 仅承担架构探测、校验下载、原子安装与可选 BBR 引导，不包含 sing-box 业务逻辑。

DEFAULT_REPO="awsl1414/sing-box-aio"
DEFAULT_VERSION="latest"
DEFAULT_INSTALL_DIR="/usr/local/bin"
DEFAULT_SYSCTL_DIR="/etc/sysctl.d"
BINARY_NAME="sing-box-aio"
SYMLINK_NAME="sbaio"
BBR_CONF_NAME="99-sing-box-aio-bbr.conf"

REPO="${SBAIO_REPO:-$DEFAULT_REPO}"
VERSION="${SBAIO_VERSION:-$DEFAULT_VERSION}"
INSTALL_DIR="${SBAIO_INSTALL_DIR:-$DEFAULT_INSTALL_DIR}"
BINARY_URL="${SBAIO_BINARY_URL:-}"
CHECKSUM_URL="${SBAIO_CHECKSUM_URL:-}"
SYSCTL_DIR="${SBAIO_SYSCTL_DIR:-$DEFAULT_SYSCTL_DIR}"
ENABLE_BBR_RAW="${SBAIO_ENABLE_BBR:-0}"
DRY_RUN_RAW="${SBAIO_DRY_RUN:-0}"

TMP_DIR=""
STAGE_BIN=""
STAGE_LINK_DIR=""
STAGE_SYSCTL=""

cleanup() {
    if [ -n "$STAGE_BIN" ] && [ -e "$STAGE_BIN" ]; then
        rm -f "$STAGE_BIN"
    fi
    if [ -n "$STAGE_LINK_DIR" ] && [ -d "$STAGE_LINK_DIR" ]; then
        rm -rf "$STAGE_LINK_DIR"
    fi
    if [ -n "$STAGE_SYSCTL" ] && [ -e "$STAGE_SYSCTL" ]; then
        rm -f "$STAGE_SYSCTL"
    fi
    if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
        rm -rf "$TMP_DIR"
    fi
}

trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

log() {
    printf '%s\n' "$*"
}

warn() {
    printf 'WARNING: %s\n' "$*" >&2
}

die() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

has_cmd() {
    command -v "$1" >/dev/null 2>&1
}

usage() {
    cat <<EOF
Usage: install.sh [options]

Minimal POSIX bootstrap installer for sing-box-aio (Linux amd64/arm64).

Options:
  --version <tag|latest>   Release version to install (default: ${DEFAULT_VERSION}, env: SBAIO_VERSION)
  --repo <owner/repo>      GitHub repository (default: ${DEFAULT_REPO}, env: SBAIO_REPO)
  --install-dir <dir>      Target install directory (default: ${DEFAULT_INSTALL_DIR}, env: SBAIO_INSTALL_DIR)
  --binary-url <url>       Override binary download URL (env: SBAIO_BINARY_URL)
  --checksum-url <url>     Override SHA256 checksum URL (env: SBAIO_CHECKSUM_URL)
  --enable-bbr             Write standalone ${DEFAULT_SYSCTL_DIR}/${BBR_CONF_NAME} (env: SBAIO_ENABLE_BBR=1)
  --dry-run                Print resolved actions without modifying filesystem (env: SBAIO_DRY_RUN=1)
  -h, --help               Show this help message and exit

Additional environment overrides:
  SBAIO_OS                 Override detected OS (must normalize to linux)
  SBAIO_ARCH               Override detected CPU arch (x86_64/amd64/aarch64/arm64)
  SBAIO_SYSCTL_DIR         Override sysctl drop-in directory (default: ${DEFAULT_SYSCTL_DIR})
EOF
}

normalize_bool() {
    raw_val="$1"
    raw_name="$2"
    lower_val="$(printf '%s' "$raw_val" | tr '[:upper:]' '[:lower:]')"
    case "$lower_val" in
        1 | true | yes | on)
            printf '1'
            ;;
        "" | 0 | false | no | off)
            printf '0'
            ;;
        *)
            die "invalid boolean value for ${raw_name}: ${raw_val}"
            ;;
    esac
}

require_value() {
    opt_name="$1"
    if [ "$#" -lt 2 ] || [ -z "$2" ]; then
        die "option ${opt_name} requires a non-empty value"
    fi
}

parse_args() {
    while [ "$#" -gt 0 ]; do
        case "$1" in
            --version)
                require_value "$1" "${2:-}"
                VERSION="$2"
                shift 2
                ;;
            --version=*)
                VERSION="${1#--version=}"
                [ -n "$VERSION" ] || die "option --version requires a non-empty value"
                shift
                ;;
            --repo)
                require_value "$1" "${2:-}"
                REPO="$2"
                shift 2
                ;;
            --repo=*)
                REPO="${1#--repo=}"
                [ -n "$REPO" ] || die "option --repo requires a non-empty value"
                shift
                ;;
            --install-dir)
                require_value "$1" "${2:-}"
                INSTALL_DIR="$2"
                shift 2
                ;;
            --install-dir=*)
                INSTALL_DIR="${1#--install-dir=}"
                [ -n "$INSTALL_DIR" ] || die "option --install-dir requires a non-empty value"
                shift
                ;;
            --binary-url)
                require_value "$1" "${2:-}"
                BINARY_URL="$2"
                shift 2
                ;;
            --binary-url=*)
                BINARY_URL="${1#--binary-url=}"
                [ -n "$BINARY_URL" ] || die "option --binary-url requires a non-empty value"
                shift
                ;;
            --checksum-url)
                require_value "$1" "${2:-}"
                CHECKSUM_URL="$2"
                shift 2
                ;;
            --checksum-url=*)
                CHECKSUM_URL="${1#--checksum-url=}"
                [ -n "$CHECKSUM_URL" ] || die "option --checksum-url requires a non-empty value"
                shift
                ;;
            --enable-bbr)
                ENABLE_BBR_RAW="1"
                shift
                ;;
            --dry-run)
                DRY_RUN_RAW="1"
                shift
                ;;
            -h | --help)
                usage
                exit 0
                ;;
            *)
                die "unknown option: $1 (use --help for usage)"
                ;;
        esac
    done
}

detect_os() {
    raw_os="${SBAIO_OS:-$(uname -s)}"
    lower_os="$(printf '%s' "$raw_os" | tr '[:upper:]' '[:lower:]')"
    case "$lower_os" in
        linux)
            printf 'linux'
            ;;
        *)
            die "unsupported OS: ${raw_os} (only Linux is supported)"
            ;;
    esac
}

detect_arch() {
    raw_arch="${SBAIO_ARCH:-$(uname -m)}"
    case "$raw_arch" in
        x86_64 | amd64)
            printf 'amd64'
            ;;
        aarch64 | arm64)
            printf 'arm64'
            ;;
        *)
            die "unsupported CPU architecture: ${raw_arch} (supported: x86_64/amd64, aarch64/arm64)"
            ;;
    esac
}

validate_inputs() {
    [ -n "$INSTALL_DIR" ] || die "install directory cannot be empty"
    while [ "$INSTALL_DIR" != "/" ]; do
        case "$INSTALL_DIR" in
            */) INSTALL_DIR="${INSTALL_DIR%/}" ;;
            *) break ;;
        esac
    done
    [ -n "$INSTALL_DIR" ] || die "install directory cannot be empty"
    [ -n "$VERSION" ] || die "version cannot be empty"
    [ -n "$SYSCTL_DIR" ] || die "sysctl directory cannot be empty"

    if [ -z "$BINARY_URL" ]; then
        case "$REPO" in
            */*/* | /* | */ | "")
                die "invalid repo format: ${REPO} (expected owner/repo)"
                ;;
            */*)
                ;;
            *)
                die "invalid repo format: ${REPO} (expected owner/repo)"
                ;;
        esac
    fi
}

resolve_urls() {
    os_val="$1"
    arch_val="$2"
    default_asset="${BINARY_NAME}-${os_val}-${arch_val}"

    if [ -z "$BINARY_URL" ]; then
        ASSET_NAME="$default_asset"
        if [ "$VERSION" = "latest" ]; then
            BINARY_URL="https://github.com/${REPO}/releases/latest/download/${ASSET_NAME}"
        else
            BINARY_URL="https://github.com/${REPO}/releases/download/${VERSION}/${ASSET_NAME}"
        fi
        checksum_base="$BINARY_URL"
    else
        url_path="${BINARY_URL%%\?*}"
        url_path="${url_path%%\#*}"
        ASSET_NAME="${url_path##*/}"
        if [ -z "$ASSET_NAME" ]; then
            ASSET_NAME="$default_asset"
        fi
        checksum_base="$url_path"
    fi

    if [ -z "$CHECKSUM_URL" ]; then
        CHECKSUM_URL="${checksum_base}.sha256"
    fi
}

download_file() {
    dl_url="$1"
    dl_dest="$2"

    if has_cmd curl; then
        curl -fsSL -o "$dl_dest" "$dl_url" || die "failed to download ${dl_url} with curl"
        return 0
    fi

    if has_cmd wget; then
        case "$dl_url" in
            file://*)
                die "wget does not support file:// URLs; install curl or use HTTP(S) URLs"
                ;;
        esac
        wget -qO "$dl_dest" "$dl_url" || die "failed to download ${dl_url} with wget"
        return 0
    fi

    die "neither curl nor wget is installed"
}

compute_sha256() {
    target_file="$1"
    if has_cmd sha256sum; then
        sha256sum "$target_file" | awk '{print tolower($1)}'
        return 0
    fi
    if has_cmd shasum; then
        shasum -a 256 "$target_file" | awk '{print tolower($1)}'
        return 0
    fi
    die "neither sha256sum nor shasum is installed; cannot verify binary checksum"
}

extract_expected_sha256() {
    cs_file="$1"
    asset="$2"
    awk -v target="$asset" '
        {
            sub(/\r$/, "")
            gsub(/^[ \t]+|[ \t]+$/, "")
            if ($0 == "" || $0 ~ /^#/) {
                next
            }
            n = split($0, parts, /[ \t]+/)
            if (n == 1 && parts[1] ~ /^[0-9a-fA-F]{64}$/) {
                bare_count++
                bare_hash = parts[1]
                next
            }
            if (n >= 2 && parts[1] ~ /^[0-9a-fA-F]{64}$/) {
                file = substr($0, length(parts[1]) + 1)
                sub(/^[ \t]+/, "", file)
                sub(/^\*/, "", file)
                sub(/^.*\//, "", file)
                if (file == target) {
                    match_hash = parts[1]
                    exit 0
                }
                entry_count++
            }
        }
        END {
            if (match_hash != "") {
                print tolower(match_hash)
            } else if (entry_count == 0 && bare_count == 1) {
                print tolower(bare_hash)
            }
        }
    ' "$cs_file"
}

verify_checksum() {
    bin_file="$1"
    cs_file="$2"
    asset="$3"

    expected_sha="$(extract_expected_sha256 "$cs_file" "$asset")"
    if [ -z "$expected_sha" ]; then
        die "no valid SHA256 checksum entry found for ${asset}"
    fi

    actual_sha="$(compute_sha256 "$bin_file")"
    if [ -z "$actual_sha" ]; then
        die "failed to compute SHA256 checksum for downloaded binary"
    fi

    if [ "$actual_sha" != "$expected_sha" ]; then
        die "SHA256 mismatch for ${asset}: expected ${expected_sha}, got ${actual_sha}"
    fi
}

parent_dir() {
    p="$1"
    while [ "$p" != "/" ]; do
        case "$p" in
            */) p="${p%/}" ;;
            *) break ;;
        esac
    done
    case "$p" in
        "/") printf '/' ;;
        */*)
            p="${p%/*}"
            if [ -n "$p" ]; then
                printf '%s' "$p"
            else
                printf '/'
            fi
            ;;
        *) printf '.' ;;
    esac
}

check_install_dir_writable() {
    probe="$INSTALL_DIR"
    if [ -L "$probe" ] && [ ! -e "$probe" ]; then
        die "install directory path is a broken symlink: ${INSTALL_DIR}"
    fi
    if [ -e "$probe" ]; then
        if [ ! -d "$probe" ]; then
            die "install directory path is not a directory: ${INSTALL_DIR}"
        fi
        if [ ! -w "$probe" ]; then
            die "install directory is not writable: ${INSTALL_DIR} (try running with sudo) — or pass --install-dir ~/.local/bin"
        fi
        return 0
    fi

    while [ ! -e "$probe" ]; do
        if [ -L "$probe" ]; then
            die "parent path for install directory is a broken symlink: ${probe}"
        fi
        parent="$(parent_dir "$probe")"
        if [ "$parent" = "$probe" ]; then
            break
        fi
        probe="$parent"
    done

    if [ ! -d "$probe" ]; then
        die "parent path for install directory is not a directory: ${probe}"
    fi
    if [ ! -w "$probe" ]; then
        die "install directory cannot be created (parent not writable: ${probe}) (try running with sudo) — or pass --install-dir ~/.local/bin"
    fi
}

install_binary_and_symlink() {
    verified_bin="$1"
    target_bin="${INSTALL_DIR}/${BINARY_NAME}"
    target_link="${INSTALL_DIR}/${SYMLINK_NAME}"

    if [ -d "$target_bin" ] && [ ! -L "$target_bin" ]; then
        die "target binary path is a directory: ${target_bin}"
    fi
    if [ -d "$target_link" ] && [ ! -L "$target_link" ]; then
        die "target symlink path is a directory: ${target_link}"
    fi

    if [ ! -d "$INSTALL_DIR" ]; then
        mkdir -p "$INSTALL_DIR" || die "failed to create install directory: ${INSTALL_DIR} (try running with sudo)"
    fi
    if [ ! -w "$INSTALL_DIR" ]; then
        die "install directory is not writable: ${INSTALL_DIR} (try running with sudo)"
    fi

    # 同文件系统内原子替换，确保校验失败或中断时不会破坏既有二进制。
    STAGE_BIN="$(mktemp "${INSTALL_DIR}/.${BINARY_NAME}.XXXXXX")" || die "failed to create staging file in ${INSTALL_DIR}"
    cp "$verified_bin" "$STAGE_BIN" || die "failed to stage binary in ${INSTALL_DIR}"
    chmod 0755 "$STAGE_BIN" || die "failed to set mode 0755 on staging binary"
    mv -f "$STAGE_BIN" "$target_bin" || die "failed to move binary into ${target_bin}"
    STAGE_BIN=""

    STAGE_LINK_DIR="$(mktemp -d "${INSTALL_DIR}/.${SYMLINK_NAME}.XXXXXX")" || die "failed to create staging directory for symlink"
    ln -s "$BINARY_NAME" "${STAGE_LINK_DIR}/${SYMLINK_NAME}" || die "failed to create staging symlink"
    mv -f "${STAGE_LINK_DIR}/${SYMLINK_NAME}" "$target_link" || die "failed to update symlink ${target_link}"
    rmdir "$STAGE_LINK_DIR" || die "failed to remove staging symlink directory"
    STAGE_LINK_DIR=""
}

configure_bbr() {
    bbr_conf="${SYSCTL_DIR}/${BBR_CONF_NAME}"

    if [ ! -d "$SYSCTL_DIR" ]; then
        if ! mkdir -p "$SYSCTL_DIR" 2>/dev/null; then
            warn "cannot create ${SYSCTL_DIR}; skipping BBR configuration"
            return 0
        fi
    fi

    if [ ! -w "$SYSCTL_DIR" ]; then
        warn "${SYSCTL_DIR} is not writable; skipping BBR configuration"
        return 0
    fi

    STAGE_SYSCTL="$(mktemp "${SYSCTL_DIR}/.${BBR_CONF_NAME}.XXXXXX")" || {
        warn "failed to create staging file in ${SYSCTL_DIR}; skipping BBR configuration"
        return 0
    }
    cat >"$STAGE_SYSCTL" <<'EOF'
# Managed by sing-box-aio install.sh
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
EOF
    chmod 0644 "$STAGE_SYSCTL" || {
        warn "failed to set mode 0644 on ${STAGE_SYSCTL}; skipping BBR configuration"
        rm -f "$STAGE_SYSCTL"
        STAGE_SYSCTL=""
        return 0
    }
    mv -f "$STAGE_SYSCTL" "$bbr_conf" || {
        warn "failed to write ${bbr_conf}; skipping BBR configuration"
        rm -f "$STAGE_SYSCTL"
        STAGE_SYSCTL=""
        return 0
    }
    STAGE_SYSCTL=""
    log "Wrote standalone BBR sysctl drop-in: ${bbr_conf}"

    if [ "$SYSCTL_DIR" != "$DEFAULT_SYSCTL_DIR" ]; then
        log "Skipping sysctl --system for custom sysctl directory: ${SYSCTL_DIR}"
        return 0
    fi

    if [ ! -w /proc/sys/net/ipv4/tcp_congestion_control ]; then
        warn "kernel sysctl appears read-only (container environment?); skipping sysctl --system"
        return 0
    fi

    if ! has_cmd sysctl; then
        warn "sysctl command not found; BBR drop-in written but not applied"
        return 0
    fi

    if ! sysctl --system >/dev/null 2>&1; then
        warn "sysctl --system failed; verify kernel BBR support in this environment"
    else
        log "Applied sysctl settings via sysctl --system"
    fi
}

print_plan() {
    os_val="$1"
    arch_val="$2"
    target_bin="${INSTALL_DIR}/${BINARY_NAME}"
    target_link="${INSTALL_DIR}/${SYMLINK_NAME}"
    bbr_conf="${SYSCTL_DIR}/${BBR_CONF_NAME}"

    log "[dry-run] OS: ${os_val}"
    log "[dry-run] Arch: ${arch_val}"
    log "[dry-run] Repo: ${REPO}"
    log "[dry-run] Version: ${VERSION}"
    log "[dry-run] Binary URL: ${BINARY_URL}"
    log "[dry-run] Checksum URL: ${CHECKSUM_URL}"
    log "[dry-run] Target binary: ${target_bin} (mode 0755)"
    log "[dry-run] Symlink: ${target_link} -> ${BINARY_NAME}"
    if [ "$ENABLE_BBR" = "1" ]; then
        log "[dry-run] BBR config: ${bbr_conf} (leave /etc/sysctl.conf untouched)"
    else
        log "[dry-run] BBR config: disabled"
    fi
}

path_contains() {
    target_dir="$1"
    (
        IFS=':'
        set -f
        for entry in ${PATH:-}; do
            [ -n "$entry" ] || continue
            while [ "$entry" != "/" ]; do
                case "$entry" in
                    */) entry="${entry%/}" ;;
                    *) break ;;
                esac
            done
            if [ "$entry" = "$target_dir" ]; then
                exit 0
            fi
        done
        exit 1
    )
}

main() {
    parse_args "$@"
    ENABLE_BBR="$(normalize_bool "$ENABLE_BBR_RAW" "SBAIO_ENABLE_BBR")"
    DRY_RUN="$(normalize_bool "$DRY_RUN_RAW" "SBAIO_DRY_RUN")"

    validate_inputs
    TARGET_OS="$(detect_os)"
    TARGET_ARCH="$(detect_arch)"
    resolve_urls "$TARGET_OS" "$TARGET_ARCH"

    if [ "$DRY_RUN" = "1" ]; then
        print_plan "$TARGET_OS" "$TARGET_ARCH"
        exit 0
    fi

    check_install_dir_writable

    TMP_DIR="$(mktemp -d)" || die "failed to create temporary directory"
    dl_bin="${TMP_DIR}/${ASSET_NAME}"
    dl_cs="${TMP_DIR}/checksum.sha256"

    log "Downloading ${BINARY_URL}"
    download_file "$BINARY_URL" "$dl_bin"

    log "Downloading ${CHECKSUM_URL}"
    download_file "$CHECKSUM_URL" "$dl_cs"

    log "Verifying SHA256 checksum for ${ASSET_NAME}"
    verify_checksum "$dl_bin" "$dl_cs" "$ASSET_NAME"

    install_binary_and_symlink "$dl_bin"
    log "Installed ${INSTALL_DIR}/${BINARY_NAME} and linked ${INSTALL_DIR}/${SYMLINK_NAME} -> ${BINARY_NAME}"

    if [ "$ENABLE_BBR" = "1" ]; then
        configure_bbr
    fi

    log ""
    log "Next steps:"
    if has_cmd id && [ "$(id -u)" -eq 0 ]; then
        log "  sbaio           # Launch interactive management panel"
        log "  sbaio init      # Initialize configuration and default protocols"
        log "  sbaio --help    # View available commands"
    else
        log "  sudo sbaio      # Launch interactive management panel"
        log "  sudo sbaio init # Initialize configuration and default protocols"
        log "  sbaio --help    # View available commands"
    fi
    if ! path_contains "$INSTALL_DIR"; then
        warn "${INSTALL_DIR} is not in your PATH; invoke ${INSTALL_DIR}/${SYMLINK_NAME} or add it to PATH"
    fi
}

main "$@"
