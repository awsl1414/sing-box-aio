# release-installer Specification

## Purpose

定义 `sing-box-aio` 的极简非 Go 安装引导边界 `scripts/install.sh` 及其离线验证脚本 `scripts/install_test.sh`，规范 POSIX 兼容性、Linux OS 与 CPU 架构探测、参数与环境变量覆盖、SHA256 完整性校验、原子落盘与 `sbaio` 软链创建、可选独立 BBR 引导以及零业务逻辑侵入约束。

## ADDED Requirements

### Requirement: POSIX compatibility and minimal bootstrap boundary
The `scripts/install.sh` script SHALL be strictly POSIX `#!/bin/sh` with `set -eu` enabled, compatible with `ash`, `dash`, and `bash` across Debian, Ubuntu, RHEL, CentOS, Rocky, Alma, and Alpine, and MUST NOT contain `sing-box` configuration generation, text splicing, or proxy business logic.

#### Scenario: Syntax validation succeeds under POSIX shell
- **WHEN** running `sh -n scripts/install.sh`
- **THEN** the command SHALL exit with status `0` without syntax errors, and the script SHALL be executable (`+x`).

#### Scenario: Installer prints concise next steps after installation
- **WHEN** `scripts/install.sh` completes a non-dry-run installation successfully
- **THEN** it SHALL output concise next-step guidance referencing `sbaio init` and `sbaio --help`.

### Requirement: OS and CPU architecture detection with clear rejection
The `scripts/install.sh` script SHALL detect the host OS and CPU architecture (allowing explicit override via `SBAIO_OS` and `SBAIO_ARCH` for verification), accepting only Linux and normalizing `x86_64`/`amd64` to `amd64` and `aarch64`/`arm64` to `arm64`.

#### Scenario: Supported CPU architecture aliases normalize consistently
- **WHEN** running on Linux with architecture `x86_64`, `amd64`, `aarch64`, or `arm64`
- **THEN** `x86_64` and `amd64` SHALL map to `amd64`, and `aarch64` and `arm64` SHALL map to `arm64`.

#### Scenario: Unsupported OS or architecture exits with explicit error
- **WHEN** the detected or overridden OS is not Linux (for example `Darwin`) or architecture is unsupported (for example `mips64` or `i386`)
- **THEN** the script SHALL exit non-zero with a clear diagnostic message without creating or modifying any files.

### Requirement: Flags, environment overrides, and dry-run isolation
The `scripts/install.sh` script SHALL support `--version <tag|latest>`, `--repo <owner/repo>` (default `awsl1414/sing-box-aio`), `--install-dir <dir>` (default `/usr/local/bin`), `--binary-url <url>`, `--checksum-url <url>`, `--enable-bbr`, `--dry-run`, and `--help`, along with corresponding `SBAIO_*` environment variable overrides, rejecting unknown options or missing values cleanly.

#### Scenario: Dry-run prints resolved plan without filesystem mutations
- **WHEN** running `scripts/install.sh --dry-run` (with optional `--version`, `--repo`, `--install-dir`, `--enable-bbr`)
- **THEN** it SHALL print the resolved OS, architecture, URLs, target binary path, symlink path, and BBR plan and exit `0` without downloading files, creating directories, writing binaries/symlinks, or writing sysctl configuration.

### Requirement: Download compatibility and strict SHA256 verification
The `scripts/install.sh` script SHALL support both `curl` and `wget` for downloads and SHALL verify downloaded binaries using `sha256sum` or `shasum -a 256` against either a bare `.sha256` sidecar or a standard `<hash>  <filename>` checksum manifest before touching the install directory.

#### Scenario: Valid SHA256 installs binary atomically and creates sbaio symlink
- **WHEN** downloading a binary whose SHA256 matches the checksum file (via `curl` or `wget`)
- **THEN** the script SHALL stage the verified binary inside `<install-dir>`, set permissions to `0755`, atomically move it to `<install-dir>/sing-box-aio`, atomically create or update `<install-dir>/sbaio` as a relative symlink pointing to `sing-box-aio`, and leave no temporary files behind.

#### Scenario: SHA256 mismatch or missing checksum entry aborts without overwriting
- **WHEN** the computed SHA256 does not match the expected checksum or no matching entry exists for the asset
- **THEN** the script SHALL exit non-zero with an explicit error message and MUST leave any existing `<install-dir>/sing-box-aio` binary and `<install-dir>/sbaio` symlink untouched.

### Requirement: Optional non-invasive BBR sysctl guidance
When `--enable-bbr` (or `SBAIO_ENABLE_BBR=1`) is enabled, `scripts/install.sh` SHALL atomically write only the standalone file `<sysctl-dir>/99-sing-box-aio-bbr.conf` (default `/etc/sysctl.d/99-sing-box-aio-bbr.conf`) with `fq` and `bbr`, MUST NOT modify or overwrite `/etc/sysctl.conf`, and SHALL degrade with a warning in read-only or container environments.

#### Scenario: BBR configuration stays isolated from sysctl.conf
- **WHEN** running with `--enable-bbr` against a writable sysctl directory containing an existing `sysctl.conf`
- **THEN** it SHALL create `99-sing-box-aio-bbr.conf` containing `net.core.default_qdisc = fq` and `net.ipv4.tcp_congestion_control = bbr`, leave `sysctl.conf` unchanged, and only execute `sysctl --system` when operating on `/etc/sysctl.d` with writable kernel sysctl parameters.
