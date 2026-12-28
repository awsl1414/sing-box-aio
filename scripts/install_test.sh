#!/bin/sh
set -eu

SCRIPT_DIR="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"
INSTALL_SH="${SCRIPT_DIR}/install.sh"

FAIL_COUNT=0
PASS_COUNT=0
TEST_ROOT="$(mktemp -d)"
HTTP_PID=""

cleanup() {
    if [ -n "$HTTP_PID" ]; then
        kill "$HTTP_PID" >/dev/null 2>&1 || true
        wait "$HTTP_PID" >/dev/null 2>&1 || true
    fi
    rm -rf "$TEST_ROOT"
}

trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

pass() {
    PASS_COUNT=$((PASS_COUNT + 1))
    printf 'PASS: %s\n' "$1"
}

fail() {
    FAIL_COUNT=$((FAIL_COUNT + 1))
    printf 'FAIL: %s\n' "$1" >&2
}

sha256_of() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print tolower($1)}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print tolower($1)}'
    else
        printf 'missing sha256sum and shasum\n' >&2
        exit 1
    fi
}

file_mode() {
    if stat -c '%a' "$1" >/dev/null 2>&1; then
        stat -c '%a' "$1"
    else
        stat -f '%Lp' "$1"
    fi
}

assert_contains() {
    haystack="$1"
    needle="$2"
    label="$3"
    case "$haystack" in
        *"$needle"*)
            return 0
            ;;
        *)
            fail "${label}: expected output to contain '${needle}', got: ${haystack}"
            return 1
            ;;
    esac
}

assert_no_temp_files() {
    dir="$1"
    label="$2"
    leftovers="$(find "$dir" -maxdepth 1 -name '.*' -print)"
    if [ -n "$leftovers" ]; then
        fail "${label}: unexpected leftover temp files: ${leftovers}"
        return 1
    fi
    return 0
}

# 1. POSIX 语法与可执行权限检查
if [ -x "$INSTALL_SH" ] && sh -n "$INSTALL_SH"; then
    pass "install.sh is executable and passes sh -n"
else
    fail "install.sh must be executable and pass sh -n"
fi

if command -v dash >/dev/null 2>&1; then
    if dash -n "$INSTALL_SH"; then
        pass "install.sh passes dash -n"
    else
        fail "install.sh failed dash -n"
    fi
fi

# 准备测试产物
MOCK_DIR="${TEST_ROOT}/mock"
mkdir -p "$MOCK_DIR"
MOCK_BIN_AMD64="${MOCK_DIR}/sing-box-aio-linux-amd64"
MOCK_BIN_ARM64="${MOCK_DIR}/sing-box-aio-linux-arm64"

cat >"$MOCK_BIN_AMD64" <<'EOF'
#!/bin/sh
printf 'mock-sing-box-aio-amd64\n'
EOF
cat >"$MOCK_BIN_ARM64" <<'EOF'
#!/bin/sh
printf 'mock-sing-box-aio-arm64\n'
EOF

SHA_AMD64="$(sha256_of "$MOCK_BIN_AMD64")"
SHA_ARM64="$(sha256_of "$MOCK_BIN_ARM64")"

printf '%s\n' "$SHA_AMD64" >"${MOCK_BIN_AMD64}.sha256"
printf '%s\n' "$SHA_ARM64" >"${MOCK_BIN_ARM64}.sha256"
printf '0000000000000000000000000000000000000000000000000000000000000000\n' >"${MOCK_DIR}/bad.sha256"
cat >"${MOCK_DIR}/checksums.txt" <<EOF
${SHA_AMD64}  sing-box-aio-linux-amd64
${SHA_ARM64} *./sing-box-aio-linux-arm64
EOF
cat >"${MOCK_DIR}/checksums-missing.txt" <<EOF
${SHA_ARM64}  other-binary
EOF

# 2. 架构映射与 OS 拦截测试（dry-run 模式）
check_arch_map() {
    input_arch="$1"
    expected_arch="$2"
    out="$(SBAIO_OS=Linux SBAIO_ARCH="$input_arch" sh "$INSTALL_SH" --dry-run --version v1.2.3 --repo example/sbaio --install-dir "${TEST_ROOT}/nonexistent")" || {
        fail "arch mapping ${input_arch} exited non-zero"
        return 1
    }
    assert_contains "$out" "Arch: ${expected_arch}" "arch ${input_arch}" || return 1
    assert_contains "$out" "Binary URL: https://github.com/example/sbaio/releases/download/v1.2.3/sing-box-aio-linux-${expected_arch}" "url ${input_arch}" || return 1
    assert_contains "$out" "Checksum URL: https://github.com/example/sbaio/releases/download/v1.2.3/sing-box-aio-linux-${expected_arch}.sha256" "checksum url ${input_arch}" || return 1
    pass "arch mapping ${input_arch} -> ${expected_arch}"
}

check_arch_map "x86_64" "amd64"
check_arch_map "amd64" "amd64"
check_arch_map "aarch64" "arm64"
check_arch_map "arm64" "arm64"

if SBAIO_OS=Linux SBAIO_ARCH=mips64 sh "$INSTALL_SH" --dry-run >/dev/null 2>&1; then
    fail "unsupported arch mips64 should fail"
else
    pass "unsupported arch mips64 rejected"
fi

if SBAIO_OS=Darwin SBAIO_ARCH=arm64 sh "$INSTALL_SH" --dry-run >/dev/null 2>&1; then
    fail "unsupported OS Darwin should fail"
else
    pass "unsupported OS Darwin rejected"
fi

# 3. --dry-run 零写入校验（含 --enable-bbr）
DRY_INSTALL_DIR="${TEST_ROOT}/dry-bin"
DRY_SYSCTL_DIR="${TEST_ROOT}/dry-sysctl"
dry_out="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 SBAIO_SYSCTL_DIR="$DRY_SYSCTL_DIR" sh "$INSTALL_SH" --dry-run --install-dir "$DRY_INSTALL_DIR" --enable-bbr)"
if [ ! -e "$DRY_INSTALL_DIR" ] && [ ! -e "$DRY_SYSCTL_DIR" ]; then
    assert_contains "$dry_out" "https://github.com/awsl1414/sing-box-aio/releases/latest/download/sing-box-aio-linux-amd64" "dry-run default repo/latest"
    assert_contains "$dry_out" "BBR config: ${DRY_SYSCTL_DIR}/99-sing-box-aio-bbr.conf" "dry-run bbr plan"
    pass "--dry-run performs zero writes"
else
    fail "--dry-run created files or directories unexpectedly"
fi

# 4. 有效 SHA256 本地 file:// 安装与 sbaio 软链创建
if command -v curl >/dev/null 2>&1; then
    INSTALL_OK="${TEST_ROOT}/bin-ok"
    out_ok="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "$INSTALL_OK" \
        --binary-url "file://${MOCK_BIN_AMD64}" \
        --checksum-url "file://${MOCK_BIN_AMD64}.sha256")"
    mode="$(file_mode "${INSTALL_OK}/sing-box-aio")"
    link_target="$(readlink "${INSTALL_OK}/sbaio")"
    run_out="$("${INSTALL_OK}/sbaio")"
    if [ "$mode" = "755" ] && [ "$link_target" = "sing-box-aio" ] && [ "$run_out" = "mock-sing-box-aio-amd64" ]; then
        if [ "$(id -u)" -eq 0 ]; then
            assert_contains "$out_ok" "sbaio init" "next steps init"
        else
            assert_contains "$out_ok" "sudo sbaio" "next steps sudo panel"
            assert_contains "$out_ok" "sudo sbaio init" "next steps sudo init"
        fi
        assert_contains "$out_ok" "sbaio --help" "next steps help"
        assert_no_temp_files "$INSTALL_OK" "install ok"
        pass "valid SHA256 file:// install creates 0755 binary and relative sbaio symlink"
    else
        fail "install ok check failed (mode=${mode}, link=${link_target}, out=${run_out})"
    fi

    # 5. SHA256 不匹配拦截且不覆盖既有二进制
    INSTALL_BAD="${TEST_ROOT}/bin-bad"
    mkdir -p "$INSTALL_BAD"
    printf 'existing-binary\n' >"${INSTALL_BAD}/sing-box-aio"
    chmod 0755 "${INSTALL_BAD}/sing-box-aio"
    ln -s sing-box-aio "${INSTALL_BAD}/sbaio"

    if SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "$INSTALL_BAD" \
        --binary-url "file://${MOCK_BIN_AMD64}" \
        --checksum-url "file://${MOCK_DIR}/bad.sha256" >/dev/null 2>&1; then
        fail "SHA256 mismatch should fail"
    else
        existing="$(cat "${INSTALL_BAD}/sing-box-aio")"
        if [ "$existing" = "existing-binary" ]; then
            assert_no_temp_files "$INSTALL_BAD" "install bad"
            pass "SHA256 mismatch aborts without overwriting existing binary"
        else
            fail "SHA256 mismatch modified existing binary: ${existing}"
        fi
    fi

    # 6. 多行校验清单缺少目标条目时拦截且不覆盖既有二进制
    if SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "$INSTALL_BAD" \
        --binary-url "file://${MOCK_BIN_AMD64}" \
        --checksum-url "file://${MOCK_DIR}/checksums-missing.txt" >/dev/null 2>&1; then
        fail "missing checksum entry should fail"
    else
        existing="$(cat "${INSTALL_BAD}/sing-box-aio")"
        if [ "$existing" = "existing-binary" ]; then
            pass "missing checksum entry aborts without overwriting existing binary"
        else
            fail "missing checksum entry modified existing binary: ${existing}"
        fi
    fi

    # 7. --enable-bbr 独立配置文件隔离（不修改 sysctl.conf）
    SYSCTL_TEST="${TEST_ROOT}/sysctl.d"
    mkdir -p "$SYSCTL_TEST"
    printf 'keep-me = 1\n' >"${SYSCTL_TEST}/sysctl.conf"
    SBAIO_OS=Linux SBAIO_ARCH=aarch64 SBAIO_SYSCTL_DIR="$SYSCTL_TEST" sh "$INSTALL_SH" \
        --install-dir "$INSTALL_OK" \
        --binary-url "file://${MOCK_BIN_ARM64}" \
        --checksum-url "file://${MOCK_BIN_ARM64}.sha256" \
        --enable-bbr >/dev/null
    updated_out="$("${INSTALL_OK}/sbaio")"
    bbr_content="$(cat "${SYSCTL_TEST}/99-sing-box-aio-bbr.conf")"
    sentinel_content="$(cat "${SYSCTL_TEST}/sysctl.conf")"
    if [ "$updated_out" = "mock-sing-box-aio-arm64" ] && [ "$sentinel_content" = "keep-me = 1" ]; then
        assert_contains "$bbr_content" "net.core.default_qdisc = fq" "bbr qdisc"
        assert_contains "$bbr_content" "net.ipv4.tcp_congestion_control = bbr" "bbr cc"
        pass "atomic upgrade and isolated --enable-bbr drop-in leave sysctl.conf untouched"
    else
        fail "atomic upgrade or BBR isolation failed (out=${updated_out}, sentinel=${sentinel_content})"
    fi
else
    fail "curl is required for file:// offline tests"
fi

# 8. 本地 HTTP 服务测试多行 checksums.txt 与 wget 回退
if command -v python3 >/dev/null 2>&1 && command -v wget >/dev/null 2>&1; then
    PORT_FILE="${TEST_ROOT}/http.port"
    python3 - "$MOCK_DIR" "$PORT_FILE" <<'PY' >/dev/null 2>&1 &
import functools
import http.server
import sys

directory, port_file = sys.argv[1], sys.argv[2]
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=directory)
httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
with open(port_file, "w", encoding="utf-8") as f:
    f.write(str(httpd.server_address[1]))
httpd.serve_forever()
PY
    HTTP_PID="$!"
    tries=0
    while [ ! -s "$PORT_FILE" ] && [ "$tries" -lt 30 ]; do
        tries=$((tries + 1))
        sleep 0.1
    done
    if [ -s "$PORT_FILE" ]; then
        PORT="$(cat "$PORT_FILE")"
        WGET_BIN_DIR="${TEST_ROOT}/wget-only-path"
        mkdir -p "$WGET_BIN_DIR"
        for tool in wget sha256sum shasum awk tr mktemp cp chmod mv ln mkdir rmdir rm uname cat; do
            tool_path="$(command -v "$tool" || true)"
            if [ -n "$tool_path" ]; then
                ln -sf "$tool_path" "${WGET_BIN_DIR}/${tool}"
            fi
        done
        INSTALL_WGET="${TEST_ROOT}/bin-wget"
        PATH="$WGET_BIN_DIR" SBAIO_OS=Linux SBAIO_ARCH=arm64 /bin/sh "$INSTALL_SH" \
            --install-dir "$INSTALL_WGET" \
            --binary-url "http://127.0.0.1:${PORT}/sing-box-aio-linux-arm64" \
            --checksum-url "http://127.0.0.1:${PORT}/checksums.txt" >/dev/null
        wget_out="$("${INSTALL_WGET}/sbaio")"
        if [ "$wget_out" = "mock-sing-box-aio-arm64" ]; then
            assert_no_temp_files "$INSTALL_WGET" "wget install"
            pass "wget fallback and multi-line checksum manifest install succeed"
        else
            fail "wget install binary output mismatch: ${wget_out}"
        fi
    else
        fail "failed to start local python3 HTTP server for wget test"
    fi
fi

# 9. 未知参数与缺参错误处理
if sh "$INSTALL_SH" --unknown-flag >/dev/null 2>&1; then
    fail "unknown option should fail"
else
    pass "unknown option rejected"
fi

if sh "$INSTALL_SH" --version >/dev/null 2>&1; then
    fail "missing --version value should fail"
else
    pass "missing option value rejected"
fi

# 10. 不可写 INSTALL_DIR 前置拦截（零下载）与 --dry-run 放行
RO_DIR="${TEST_ROOT}/readonly-bin"
mkdir -p "$RO_DIR"
chmod 0555 "$RO_DIR"

SPY_BIN_DIR="${TEST_ROOT}/spy-dl"
SPY_LOG="${TEST_ROOT}/spy-dl.log"
mkdir -p "$SPY_BIN_DIR"
cat >"${SPY_BIN_DIR}/curl" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >>"${SPY_LOG}"
exit 99
EOF
chmod 0755 "${SPY_BIN_DIR}/curl"
for tool in sh uname tr dirname id mktemp awk; do
    tool_path="$(command -v "$tool" || true)"
    if [ -n "$tool_path" ]; then
        ln -sf "$tool_path" "${SPY_BIN_DIR}/${tool}"
    fi
done

if dry_ro_out="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" --dry-run --install-dir "$RO_DIR" 2>&1)"; then
    assert_contains "$dry_ro_out" "Target binary: ${RO_DIR}/sing-box-aio" "dry-run unwritable plan"
    pass "--dry-run succeeds on unwritable install directory"
else
    fail "--dry-run failed on unwritable install directory: ${dry_ro_out}"
fi

if [ "$(id -u)" -eq 0 ]; then
    printf 'SKIP: unwritable INSTALL_DIR test skipped when running as root\n'
else
    if ro_err="$(PATH="$SPY_BIN_DIR" SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "$RO_DIR" \
        --binary-url "http://127.0.0.1:1/never-downloaded" 2>&1)"; then
        fail "unwritable INSTALL_DIR should fail before downloading"
    elif [ -e "$SPY_LOG" ]; then
        fail "unwritable INSTALL_DIR invoked download before failing: $(cat "$SPY_LOG")"
    else
        assert_contains "$ro_err" "(try running with sudo)" "unwritable error sudo hint"
        assert_contains "$ro_err" "--install-dir ~/.local/bin" "unwritable error local bin hint"
        pass "unwritable INSTALL_DIR aborts before downloading (0 downloads)"
    fi

    RO_CHILD="${RO_DIR}/nested/sub/bin"
    if ro_child_err="$(PATH="$SPY_BIN_DIR" SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "$RO_CHILD" \
        --binary-url "http://127.0.0.1:1/never-downloaded" 2>&1)"; then
        fail "non-existent INSTALL_DIR under unwritable ancestor should fail before downloading"
    elif [ -e "$SPY_LOG" ]; then
        fail "non-existent INSTALL_DIR under unwritable ancestor invoked download before failing"
    else
        assert_contains "$ro_child_err" "(try running with sudo)" "unwritable ancestor sudo hint"
        assert_contains "$ro_child_err" "--install-dir ~/.local/bin" "unwritable ancestor local bin hint"
        pass "non-existent INSTALL_DIR under unwritable ancestor aborts before downloading (0 downloads)"
    fi
fi
chmod 0755 "$RO_DIR"

# 11. INSTALL_DIR 末尾斜杠归一化与 PATH 末尾斜杠匹配
TRAILING_DIR="${TEST_ROOT}/trailing-bin"
trailing_out="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" --dry-run --install-dir "${TRAILING_DIR}///")"
assert_contains "$trailing_out" "Target binary: ${TRAILING_DIR}/sing-box-aio" "trailing slash normalize"
assert_contains "$trailing_out" "Symlink: ${TRAILING_DIR}/sbaio -> sing-box-aio" "trailing slash symlink"
case "$trailing_out" in
    *"${TRAILING_DIR}///"*)
        fail "trailing slash should be stripped from INSTALL_DIR"
        ;;
    *)
        pass "INSTALL_DIR trailing slashes are stripped cleanly"
        ;;
esac

if command -v curl >/dev/null 2>&1; then
    PATH_TRAILING_DIR="${TEST_ROOT}/path-trailing-bin"
    path_trail_out="$(PATH="${PATH_TRAILING_DIR}/:${PATH}" SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
        --install-dir "${PATH_TRAILING_DIR}/" \
        --binary-url "file://${MOCK_BIN_AMD64}" \
        --checksum-url "file://${MOCK_BIN_AMD64}.sha256" 2>&1)"
    case "$path_trail_out" in
        *"is not in your PATH"*)
            fail "trailing slash in PATH or INSTALL_DIR should not emit PATH warning: ${path_trail_out}"
            ;;
        *)
            pass "path_contains handles trailing slashes in INSTALL_DIR and PATH"
            ;;
    esac
fi

# 12. 悬空符号链接预检拦截（零下载）
DANGLING_LINK="${TEST_ROOT}/dangling-bin"
ln -s "${TEST_ROOT}/does-not-exist" "$DANGLING_LINK"
rm -f "$SPY_LOG"
if dangling_err="$(PATH="$SPY_BIN_DIR" SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
    --install-dir "$DANGLING_LINK" \
    --binary-url "http://127.0.0.1:1/never-downloaded" 2>&1)"; then
    fail "broken symlink INSTALL_DIR should fail before downloading"
elif [ -e "$SPY_LOG" ]; then
    fail "broken symlink INSTALL_DIR invoked download before failing"
else
    assert_contains "$dangling_err" "broken symlink" "broken symlink error message"
    pass "broken symlink INSTALL_DIR aborts before downloading (0 downloads)"
fi

DANGLING_CHILD="${DANGLING_LINK}/nested"
rm -f "$SPY_LOG"
if dangling_child_err="$(PATH="$SPY_BIN_DIR" SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
    --install-dir "$DANGLING_CHILD" \
    --binary-url "http://127.0.0.1:1/never-downloaded" 2>&1)"; then
    fail "child under broken symlink should fail before downloading"
elif [ -e "$SPY_LOG" ]; then
    fail "child under broken symlink invoked download before failing"
else
    assert_contains "$dangling_child_err" "broken symlink" "broken parent symlink error message"
    pass "path under broken symlink aborts before downloading (0 downloads)"
fi

# 13. --binary-url 含查询串或片段时默认 --checksum-url 推导
query_out="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
    --dry-run \
    --install-dir "${TEST_ROOT}/query-bin" \
    --binary-url "https://example.com/releases/sing-box-aio-linux-amd64?token=abc&v=1")"
assert_contains "$query_out" "Checksum URL: https://example.com/releases/sing-box-aio-linux-amd64.sha256" "checksum url strips query"
case "$query_out" in
    *"?token=abc&v=1.sha256"*)
        fail "checksum URL appended .sha256 after query string"
        ;;
    *)
        pass "default checksum URL strips query string before appending .sha256"
        ;;
esac

frag_out="$(SBAIO_OS=Linux SBAIO_ARCH=x86_64 sh "$INSTALL_SH" \
    --dry-run \
    --install-dir "${TEST_ROOT}/frag-bin" \
    --binary-url "https://example.com/releases/sing-box-aio-linux-amd64#section")"
assert_contains "$frag_out" "Checksum URL: https://example.com/releases/sing-box-aio-linux-amd64.sha256" "checksum url strips fragment"
case "$frag_out" in
    *"#section.sha256"*)
        fail "checksum URL appended .sha256 after fragment"
        ;;
    *)
        pass "default checksum URL strips fragment before appending .sha256"
        ;;
esac

printf '\nSummary: %d passed, %d failed\n' "$PASS_COUNT" "$FAIL_COUNT"
[ "$FAIL_COUNT" -eq 0 ]
