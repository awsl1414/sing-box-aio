# Design: release-installer

## 技术决策与权衡

1. **纯净 POSIX `sh` 实现与可移植性**：
   - 仅使用 POSIX `sh` 语法与基础工具（`uname`、`awk`、`tr`、`mktemp`、`chmod`、`mv`、`ln`、`rmdir`、`rm`、`printf`、`command`），不使用 `local`、`[[ ]]`、数组或 `pipefail`，保证在 Debian/Ubuntu `dash`、Alpine BusyBox `ash` 与 RHEL/CentOS/Rocky/Alma `bash` 下行为一致。
   - 顶层 `set -eu` 配合 `trap cleanup EXIT INT TERM HUP`，退出时无条件清理临时目录与暂存文件。
2. **默认下载地址与校验清单格式**：
   - 默认仓库 `awsl1414/sing-box-aio`，资产命名 `sing-box-aio-${OS}-${ARCH}`。
   - `VERSION=latest` 时默认 URL 为 `https://github.com/${REPO}/releases/latest/download/sing-box-aio-${OS}-${ARCH}`；指定版本时为 `https://github.com/${REPO}/releases/download/${VERSION}/sing-box-aio-${OS}-${ARCH}`。
   - 未显式指定 `--checksum-url` 时默认取 `${BINARY_URL}.sha256`（与仓库 `internal/core` 的 `.sha256` sidecar 约定保持一致）。
   - 校验文件解析同时兼容：单行裸 64 位十六进制 SHA256 与标准 `sha256sum` 格式（`<hex>  <name>` 或 `<hex> *<name>`，忽略 `./` 前缀与回车符），统一转小写比对；缺少有效匹配项即中止。
3. **下载与校验工具降级**：
   - 下载器优先 `curl -fsSL -o`，无 `curl` 时回退 `wget -qO`（若仅剩 `wget` 且 URL 为 `file://` 则给出明确报错）。
   - 校验工具优先 `sha256sum`，无 `sha256sum` 时回退 `shasum -a 256`；两者均缺失则硬失败，绝不跳过校验。
4. **两阶段原子落盘与失败零污染**：
   - 第一阶段先在独立临时目录（`mktemp -d`）完成二进制与校验文件下载及 SHA256 验证；验证失败或网络异常直接退出，完全不触碰 `<install-dir>`。
   - 第二阶段校验通过后才在 `<install-dir>` 同文件系统内创建暂存文件与暂存软链目录：写入并 `chmod 0755` → `mv -f` 原子覆盖 `<install-dir>/sing-box-aio` → 在暂存目录内创建相对软链 `sbaio -> sing-box-aio` 后 `mv -f` 原子替换 `<install-dir>/sbaio`。若 `<install-dir>/sbaio` 为真实目录则拒绝覆盖并报错退出。
5. **非侵入式可选 BBR 引导**：
   - 仅当 `--enable-bbr` / `SBAIO_ENABLE_BBR=1` 时原子写入 `${SBAIO_SYSCTL_DIR:-/etc/sysctl.d}/99-sing-box-aio-bbr.conf`（权限 `0644`），严禁修改 `/etc/sysctl.conf`。
   - 仅在目标目录为默认 `/etc/sysctl.d` 且 `/proc/sys/net/ipv4/tcp_congestion_control` 可写时执行 `sysctl --system`；若处于无权限或只读容器环境，输出告警并优雅保留已完成安装的二进制。
6. **离线验证策略（`scripts/install_test.sh`）**：
   - 通过 `SBAIO_OS` / `SBAIO_ARCH` / `SBAIO_SYSCTL_DIR` 注入测试环境，不篡改宿主系统。
   - 同时覆盖 `file://` 本地安装、`python3` 临时 HTTP 服务下的多行校验清单与 `wget` 路径（若本地具备 `python3` 与 `wget`）、SHA256 不匹配不覆盖旧文件、`--dry-run` 零写入与 `--enable-bbr` 文件隔离。
