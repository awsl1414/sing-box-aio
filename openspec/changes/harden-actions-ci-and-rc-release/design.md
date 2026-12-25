## 设计说明

### 1. Linux CI `doctor` 测试隔离
- `sys.InspectKernelNetwork` 已接受 `rootDir` 并通过 `normalizeRootDir` 拼接 `proc/sys/...`，但在 `service.Deps` 层缺少对应的目录注入字段，导致 CLI 测试通过 `service.NewService` 装配 `cliDoctorFakeRunner` 时仍会先读取宿主机真实的 `/proc/sys/...`。
- 在 `service.Deps` 新增 `SysRootDir string`（零值保持生产行为 `/`），在 `Service.Doctor` 中仅当 `opts.RootDir == ""` 时回填 `s.deps.SysRootDir`。
- 在 `TestDoctorCLIJSONAndHuman` 使用 `t.TempDir()` 构造隔离的 `proc/sys/kernel/osrelease`、`proc/sys/net/ipv4/tcp_congestion_control`、`proc/sys/net/core/default_qdisc` 与 `proc/sys/net/ipv4/tcp_available_congestion_control`，彻底消除对宿主机 Linux `/proc` 的隐式依赖；在 `TestDoctorReadOnlyReusesRunner` 增加对 `SysRootDir` 透传路径的断言。

### 2. 真实 `sing-box check` 零弃用集成测试
- `internal/render/singbox_live_test.go` 解析目标内核路径的规则：
  - 若环境变量 `SING_BOX_BIN` 非空：严格校验文件存在、非目录、具备可执行权限且可执行 `sing-box version`；任意一步失败立即 `t.Fatalf`。
  - 若 `SING_BOX_BIN` 为空：调用 `exec.LookPath("sing-box")`，找到则执行，未找到则 `t.Skip("SING_BOX_BIN not set and sing-box not found in PATH")`。
- 为满足真实 `sing-box check` 对磁盘文件的读取要求：
  - 使用 `cert.GenerateSelfSigned` 在 `t.TempDir()` 生成真实的 ECDSA P-256 自签证书与私钥。
  - 服务端全 8 协议矩阵中，使用目标 `sing-box` 二进制执行 `generate ech-keypair ech.example.com` 生成合法 PEM 格式 ECH 私钥并写入 `t.TempDir()` 作为 `ECHKeyPath`。
  - WARP 与外接 WireGuard endpoint 使用确定性的合法 32 字节 Base64 密钥，并为外接 WireGuard endpoint 设置 `detour: "ext-socks"` 验证 endpoint 链式跳转。
- 校验函数将 `sing-box check -c <tmp>` 的 `CombinedOutput()` 统一检查：退出码必须为 `0`，且合并输出不含 `deprecated`（不区分大小写）、`FATAL`、`ERROR`。
- 客户端矩阵显式关闭 `naive` 出站，避免官方无 CGO Linux 二进制缺少 `cronet` 动态库造成的误报。

### 3. CI 与 Release 流水线加固
- **固定版本与摘要校验**：CI 与 Release 中下载官方 `sing-box v1.14.11`（`sing-box-1.14.11-linux-amd64.tar.gz`）和 `actionlint v1.7.12`（`actionlint_1.7.12_linux_amd64.tar.gz`）均固定版本号并校验官方 SHA256，防止供应链篡改与浮标漂移。
- **缓存策略**：使用 `actions/cache@v4` 按版本与摘要缓存 `sing-box` 解压目录，避免重复下载拖慢 CI。
- **产物与幂等发布**：
  - `release.yml` 在执行 `gh release create` / `gh release upload` 前，先用 `scripts/install.sh` 通过 `file://` URL 安装刚刚编译的 `dist/sing-box-aio-linux-amd64` 到 `/tmp/sbaio-smoke`，再校验 `/tmp/sbaio-smoke/sbaio version --json` 输出包含 `${RELEASE_TAG}`。
  - 判断 `${RELEASE_TAG}` 是否包含 `-`（覆盖 `v*-rc.*`、`v*-alpha.*`、`v*-beta.*`）自动切换 `IS_PRERELEASE=true/false`；首次创建传入 `--prerelease` 与 `--generate-notes`，已存在时使用 `gh release upload --clobber` 与 `gh release edit --prerelease="${IS_PRERELEASE}"` 实现幂等重跑。
  - `dist/install.sh` 直接复制自 `scripts/install.sh`，与二进制和校验文件一并上传。
- **最小权限**：`ci.yml` 全程 `contents: read`；`release.yml` 仅 `release` 作业授予 `contents: write`。

### 4. Dependabot 配置
- 在 `.github/dependabot.yml` 为 `gomod`、`npm`（覆盖 `package.json` / `pnpm-lock.yaml`）、`github-actions` 均配置 `weekly` 计划、`directory: "/"` 与 `open-pull-requests-limit: 5`。
