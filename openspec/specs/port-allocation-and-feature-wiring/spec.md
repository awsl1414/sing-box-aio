# port-allocation-and-feature-wiring Specification

## Purpose

定义 `sing-box-aio` 在实时 TCP/UDP 端口占用探测、随机空闲端口分配、CDN 标准端口提示，以及公网归属地、纯 IPv6 NAT64、自定义外部 WireGuard 出口和 GitLab Raw 订阅直链/二维码全量接入 Service、CLI 与 TUI 时的行为契约，保证零弃用配置并维持 CLI 与 TUI 100% 功能对等。

## Requirements

### Requirement: Real-time TCP and UDP port conflict detection
The `Service` layer SHALL validate protocol port availability against both other enabled services in `state.json` (on matching TCP/UDP transport namespaces) and live host sockets via an injectable `Deps.PortAvailable(network, port)` hook defaulting to `net.Listen("tcp", ...)` and `net.ListenPacket("udp", ...)`.

#### Scenario: Port occupied by host process is rejected
- **WHEN** `PortSet`, `ProtoEnable`, `SubServerSetPort`, or `CoreAPIEnable` targets a port already bound on the required transport (TCP, UDP, or both) by an external host process (or overlapping `Hysteria2.HopPorts` / `TUICv5.ExtraPorts`) and `force` is false
- **THEN** the operation SHALL fail with `ValidationError("port_in_use", ...)` without mutating `state.json` or running `Apply`.

#### Scenario: Currently active protocol keeps its own port without false conflict
- **WHEN** an already-enabled protocol calls `PortSet` with its own current port and no other enabled service in `state.json` shares that transport/port
- **THEN** host occupancy detection SHALL exempt that protocol's current port and allow the operation to proceed.

#### Scenario: Force flag skips host occupancy check only
- **WHEN** `port set --force` or `proto enable --force` is invoked for a port occupied on the host but not used by another enabled service in `state.json`
- **THEN** the host occupancy check SHALL be skipped and the change SHALL proceed.
- **WHEN** the target port conflicts with another enabled protocol or enabled `sub-server` in `state.json` on the same transport
- **THEN** the operation SHALL still fail with `ValidationError("port_in_use", ...)`.

### Requirement: Random free port allocation and CDN port guidance
The `Service` layer SHALL provide `AllocateRandomPort(ctx, proto, preferCDN)` and `PortSetRandom(ctx, proto, preferCDN)` selecting a free port unused by `state.json` and the host, and SHALL emit non-blocking CDN port warnings when appropriate.

#### Scenario: Standard random free port allocation
- **WHEN** `AllocateRandomPort` or `PortSetRandom` is called with `preferCDN=false`
- **THEN** it SHALL pick a free port from the safe high range `10000..60000` for all required transports of the protocol.

#### Scenario: CDN-preferred random free port allocation
- **WHEN** `AllocateRandomPort` or `PortSetRandom` is called with `preferCDN=true`
- **THEN** it SHALL prefer free ports from the Cloudflare standard TLS pool (`443, 2053, 2083, 2087, 2096, 8443`) or non-TLS pool (`80, 8080, 8880, 2052, 2082, 2086, 2095` for non-TLS `vmess_ws`), falling back to `10000..60000` only if all CDN standard ports are unavailable.

#### Scenario: Non-blocking warning for non-standard CDN ports
- **WHEN** `vmess_ws` (with `cdn_host` or `cdn_addresses` configured) or `vless_httpupgrade_ech` is assigned a port outside the matching Cloudflare standard port pool
- **THEN** the operation SHALL succeed and include a clear warning listing the recommended standard ports in `ApplyResult.Warnings` / `PortSetResult.Warnings`.

#### Scenario: CLI and TUI expose random port allocation
- **WHEN** the user runs `sbaio port set <proto> --random [--cdn-port] [--force]` or `sbaio proto enable <name> --random-port [--cdn-port] [--force]`
- **THEN** CLI SHALL allocate and apply a free port automatically and support `--json`.
- **WHEN** the user presses `R` on a selected protocol in the TUI Protocols view
- **THEN** TUI SHALL invoke `PortSetRandom` and display the assigned port and any CDN warning.

### Requirement: Public geo and IPv6-only NAT64 wired across Service, CLI, and TUI
The system SHALL detect and persist public geolocation/ASN during `Init`, configure NAT64 automatically for IPv6-only hosts, expose geo/NAT64 status in `Status`, and support runtime NAT64 updates via `Service.SetNAT64`, CLI, and TUI.

#### Scenario: Init persists geo info and auto-enables NAT64 for IPv6-only hosts
- **WHEN** `Service.Init` runs
- **THEN** it SHALL call `HostProber` with `DetectGeo: true` and persist `GeoCountry`, `GeoRegion`, `GeoASN`, and `GeoOrg` on `state.Server`.
- **WHEN** the host is detected as IPv6-only (`ipv4 == "" && ipv6 != ""`) and `DisableNAT64` is false
- **THEN** `Init` SHALL set `state.Server.NAT64Enabled = true` and `state.Server.NAT64DNS` to `InitOptions.NAT64DNS` or `sys.DefaultNAT64DNS`.

#### Scenario: Status and runtime SetNAT64 control
- **WHEN** `Service.Status` or `sbaio status [--json]` runs
- **THEN** the output SHALL include `geo_country`, `geo_region`, `geo_asn`, `geo_org`, `nat64_enabled`, and `nat64_dns`.
- **WHEN** `Service.SetNAT64` or `sbaio route nat64 set --enable|--disable [--dns <addr>]` runs
- **THEN** it SHALL validate and atomically apply the NAT64 configuration.

#### Scenario: TUI dashboard and routing parity for geo and NAT64
- **WHEN** the user views the Dashboard or Routing Profile sub-tab in TUI
- **THEN** Dashboard SHALL display geolocation and NAT64 status, and Routing SHALL allow toggling NAT64 and editing the DNS64 address with hotkey `N`.

### Requirement: External WireGuard endpoint full CLI and TUI wiring
The CLI and TUI SHALL expose all parameters required to configure custom external `wireguard` outbounds rendered to `sing-box 1.14+` top-level `endpoints`.

#### Scenario: CLI adds validated external WireGuard outbound
- **WHEN** the user runs `sbaio route outbound add --tag <tag> --type wireguard --server <host> --port <port> --private-key <key> --peer-public-key <pubkey> --local-address <cidr[,cidr]> [--preshared-key <psk>] [--mtu <mtu>] [--reserved <a,b,c>]`
- **THEN** CLI SHALL assemble `state.ExternalOutbound.Options` and apply it via `Service.RouteOutboundAdd` so it renders under top-level `endpoints`.

#### Scenario: TUI outbound form supports WireGuard
- **WHEN** the user opens the external outbound form in the TUI Routing view
- **THEN** the type selector SHALL include `wireguard` alongside `socks` and `http` and provide fields for `private_key`, `peer_public_key`, `local_address`, optional `preshared_key`, `mtu`, and `reserved`.

### Requirement: GitLab push Raw direct links and terminal QR codes
The `Service`, CLI, and TUI SHALL return GitLab REST API v4 Raw direct links after push with explicit opt-in token embedding and optional terminal QR codes via `SubGitLabPush(ctx, GitLabPushOptions{...})`, and `DefaultSubscriptionRenderer.RenderBundle` SHALL always include static IPv4-only artifacts (`sing-box-v4.json`, `mihomo-v4.yaml`, `sub-v4.txt`, and `links-v4.txt` when non-empty).

#### Scenario: Default push omits plaintext token from Raw URLs
- **WHEN** `SubGitLabPush` is called with `WithToken=false` or `sbaio sub gitlab push` runs without `--with-token`
- **THEN** each returned link URL SHALL be generated by `notify.BuildGitLabRawURL(cfg, path, false)` and SHALL NOT contain the plaintext GitLab token.

#### Scenario: Opt-in token and QR code output
- **WHEN** `SubGitLabPush` is called with `WithToken=true` and `ShowQR=true` (or `sbaio sub gitlab push --with-token --qr [--json]`)
- **THEN** each returned link URL SHALL include the escaped `private_token` query parameter and `QR` SHALL contain the output of `render.RenderQRCode(url)`.

#### Scenario: TUI displays GitLab direct links with token and QR toggles
- **WHEN** a GitLab push completes in the TUI Subscription view
- **THEN** the view SHALL show the Raw direct links and provide hotkeys `v` (toggle explicit token visibility) and `Q` (toggle terminal QR code display).
