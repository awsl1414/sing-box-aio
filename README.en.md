<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.svg" />
    <img alt="sing-box-aio — Single-Binary Go sing-box 1.14+ Manager for Linux VPS" src="docs/assets/hero-dark.svg" width="100%" />
  </picture>

  <p>
    <a href="https://github.com/awsl1414/sing-box-aio/releases"><img alt="Release" src="https://img.shields.io/github/v/release/awsl1414/sing-box-aio?style=flat-square&amp;color=22D3EE&amp;labelColor=0F172A" /></a>
    <img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&amp;labelColor=0F172A" />
    <img alt="sing-box 1.14+" src="https://img.shields.io/badge/sing--box-1.14%2B-34D399?style=flat-square&amp;labelColor=0F172A" />
    <img alt="Platform" src="https://img.shields.io/badge/Linux-amd64%20%7C%20arm64-60A5FA?style=flat-square&amp;labelColor=0F172A" />
    <a href="LICENSE"><img alt="License: GPL-3.0" src="https://img.shields.io/badge/License-GPL--3.0-FBBF24?style=flat-square&amp;labelColor=0F172A" /></a>
  </p>

  <p>
    <a href="README.md">简体中文</a> · <strong>English</strong>
  </p>

  <p>
    A single-binary Go manager for <code>sing-box 1.14+</code> on Linux VPS: one-command setup, multi-protocol nodes, local subscriptions, and a terminal UI.
  </p>
</div>

## Features

### Deployment & System

- **One-line install**: downloads and installs `sbaio` (`sing-box-aio`) for Linux `amd64` / `arm64`; `sbaio init` then downloads and installs the latest `sing-box`
- **Zero-config setup**: auto-detects dual-stack IPs, generates self-signed certs, and enables 3 domain-free primary protocols (VLESS-Reality, Hysteria-2, AnyTLS)
- **Multi-distro auto-start**: supports Ubuntu, Debian, Alpine, CentOS, RHEL, and Fedora with systemd or OpenRC boot-start
- **Safe port conflict checks**: detects busy ports before setup without touching existing Nginx / OpenResty, offering tested free ports for confirmation
- **Minimal firewall rules**: adapts to nftables, UFW, firewalld, and iptables, opening only needed ports with zero leftovers on uninstall
- **IPv6-only ready**: detects IPv6-only hosts automatically and enables NAT64 / DNS64 compatibility

### Protocols & Ports

- **8 protocols coexisting**: 5 domain-free out of the box (VLESS-Reality, Hysteria-2, AnyTLS, TUIC-v5, ShadowTLS v3 + SS2022) + 3 domain/CDN protocols (NaiveProxy, VMess-WS TLS, VLESS-HTTPUpgrade + ECH)
- **UDP port hopping & multiplexing**: native Hysteria-2 port hopping ranges and TUIC-v5 extra ports, synced across firewall and clients
- **Flexible control**: change ports, randomize high ports, switch Reality SNI, configure multi-CDN endpoints, or rotate credentials anytime
- **Zero-downtime reloads**: validates every change via `sing-box check` before atomic reload, rolling back automatically on error

### Subscriptions & Routing

- **Self-hosted & adaptive dual-stack subscriptions**: built-in HTTP/TLS subscription server (default dual-stack listen `:<port>`) and rule-set cache with zero third-party converters; parameterless universal URLs automatically adapt to IPv4 or dual-stack IPv6 (`auto`) based on the client source IP family, with explicit `?ipv6=auto|true|false`, `?ip_mode=auto|v4|v6|both`, `?proto=<list>`, and `?format=<format>` overrides for `sing-box`, `Mihomo (Clash)`, URIs, and terminal QR codes
- **Three routing presets**: Minimal, Balanced, and Full presets covering AI services, streaming (YouTube, Netflix, Disney+), Telegram, gaming, direct rules, and optional ad-blocking
- **Dual-stack & scenario proxy groups**: stack-isolated IPv4 / IPv6 auto-testing, multi-CDN endpoint expansion, and optional Hysteria-2 Brutal; built for both low-latency links and congested networks with tight-tolerance `⚡ 自动选择`, plus on-demand `🛡️ 稳定 TCP` (anti-throttling / UDP-blocked fallback) and `🚄 高速吞吐` (high-bandwidth UDP priority, with automatic TCP fallback on Mihomo) when TCP and UDP/QUIC protocols coexist
- **Outbounds & chained relays**: built-in WARP-WireGuard registration, native Cloudflare Tunnel (no `cloudflared` binary), and custom chained outbounds (SOCKS5 / HTTP / WireGuard / VLESS / Hysteria2 / AnyTLS / SS)
- **Remote push & alerts**: push subscriptions to private GitLab repos (per-host branches, always including static IPv4-only `*-v4.*` artifacts) and Telegram Bot with certificate expiry alerts

### Certificates & Operations

- **Unified certificate center**: built-in ECDSA P-256 self-signed certs, native ACME (HTTP-01 / DNS-01), Cloudflare Origin CA, and scheduled sync from local files, HTTPS, WebDAV, or S3
- **TUI & CLI parity**: run `sudo sbaio` for a mouse/keyboard terminal dashboard (light/dark themes, `Ctrl+T`, `F1` help), with matching CLI commands and `--json` output
- **Network diagnostics**: run `sbaio doctor` without root to check BBR, kTLS, and dual-stack latency/loss
- **Core & self-update**: switch `sing-box` versions (stable / beta / pinned), stream logs, export/migrate state, cleanly uninstall, and atomically self-update `sbaio` with SHA-256 verification and automatic rollback

## Install & First Run

```bash
curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sudo sh
sudo sbaio
```

<div align="center">
  <img src="docs/assets/install-init.gif" alt="sing-box-aio install and setup recording: SHA-256 verification, port 443 conflict prompt, 6-stage live deploy logs, and QR code output" width="96%" />
</div>

> For non-root installs, run `curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sh -s -- --install-dir ~/.local/bin`, or run `sudo sbaio init` directly for headless setup.

## Interface Preview

<div align="center">
  <img src="docs/assets/demo.gif" alt="sing-box-aio terminal UI walkthrough: dark default dashboard, 8 protocols with unified port formatting, cert center, routing presets, Mihomo YAML with native emoji and full-screen QR modal, dual-card core and app version updates, context-aware grouped action menu, and help overlay" width="96%" />
</div>

<br />

<details>
<summary>Static screenshots (subscription QR code / light terminal theme)</summary>

<br />

| Subscription Preview &amp; QR Code (Dark Default) | Light Terminal Theme (`Ctrl+T` Toggle) |
| :---: | :---: |
| <img src="docs/assets/tui-subscription-qr.png" alt="sing-box-aio Mihomo YAML subscription preview with zero-MMDB DNS, native emoji, and centered QR code" width="100%" /> | <img src="docs/assets/tui-dashboard-light.png" alt="sing-box-aio light terminal theme dashboard with compact header and aligned port hopping/multiplexing" width="100%" /> |

</details>

## Supported Protocols

| Protocol | Requirement | Highlights | Compatible Clients |
| --- | --- | --- | --- |
| VLESS-Reality-Vision | No domain, default on | Port 443 priority, TLS 1.3 + h2 masquerading | sing-box / Mihomo / Shadowrocket / v2rayN |
| Hysteria-2 | No domain, default on | Loss-tolerant QUIC, UDP port hopping, optional Brutal &amp; obfs | sing-box / Mihomo / Shadowrocket / v2rayN |
| AnyTLS | No domain, default on | Length-fingerprint mitigation, idle session reuse | sing-box / Mihomo / Shadowrocket / v2rayN |
| TUIC-v5 | No domain, opt-in | Low-latency QUIC, native UDP relay, extra ports | sing-box / Mihomo / Shadowrocket / v2rayN |
| ShadowTLS v3 + SS2022 | No domain, opt-in | Borrowed TLS handshake + SS2022 replay protection | sing-box / Mihomo / Shadowrocket |
| NaiveProxy | Real domain cert | Chromium TLS stack mimicry, HTTP/2 &amp; HTTP/3 | sing-box / Mihomo (>= 1.19.36) / NaiveProxy clients |
| VMess-WS (TLS) | CDN or TLS cert | Cloudflare &amp; multi-CDN endpoint expansion | sing-box / Mihomo / Shadowrocket / v2rayN |
| VLESS-HTTPUpgrade + ECH | TLS cert | HTTPUpgrade transport, optional native ECH | sing-box 1.14+ (plain TLS on Mihomo) |

## Common Commands

```bash
sudo sbaio                         # Open the interactive terminal panel
sudo sbaio status                  # Overview of core, ports, certs, firewall, and subscriptions
sudo sbaio sub show --ipv6 auto --ip-mode auto
                                   # Render subscription locally (supports --format sbox|mihomo|base64|qr, --ipv6 auto|true|false, --ip-mode auto|v4|v6|both)
sudo sbaio route client-opt set --output-ip-mode auto --client-ipv6 auto
                                   # Set adaptive node IP output and client IPv6 mode (both support auto)
sudo sbaio proto list              # List status of all 8 protocols
sudo sbaio route preset set full   # Switch to the full routing preset
sbaio self-update --check          # Check for sing-box-aio updates (no root)
sbaio doctor                       # Check BBR / kTLS and dual-stack network quality (no root)
```

> **Adaptive dual-stack subscription notes**: Parameterless subscription URLs automatically adapt to IPv4 or dual-stack IPv6 based on the visiting device's source IP stack, with explicit `?ipv6=auto|true|false`, `?ip_mode=auto|v4|v6|both`, `?proto=<list>`, and `?format=<format>` fallbacks. Four practical guidelines apply: (1) update subscriptions over a direct connection (the subscription host is automatically bypassed from proxy and FakeIP so an existing proxy exit does not skew IP-family detection); (2) if serving via a domain, publish both A and AAAA DNS records; (3) tap Update Subscription once after switching between IPv4-only and dual-stack/IPv6 networks; (4) **Clash Verge Rev global IPv6 toggle**: turn `IPv6` off on IPv4-only devices (even if left on, IPv4-only Mihomo subscriptions include a built-in direct domestic raw-IPv6 fast-fail guard to prevent blackholes), keep it on for dual-stack devices, and no manual toggle is needed for `sing-box` clients.

Run `sbaio --help` for all subcommands or `sbaio completion <bash|zsh|fish>` for shell completion.

## Docs & Source

- [Feature Tree](docs/FEATURE_TREE.md) · [Architecture](docs/ARCHITECTURE.md) · [Roadmap](docs/ROADMAP.md) · [Specs](openspec/specs/)

<details>
<summary>Build from source &amp; run tests</summary>

```bash
go build -o bin/sing-box-aio ./cmd/sing-box-aio
go test -race ./...
make sync
make verify
```

</details>

## Acknowledgments

Built with these open-source projects and rule sets:

- Core &amp; rule sets: [SagerNet/sing-box](https://github.com/SagerNet/sing-box), [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo), [DustinWin/ruleset_geodata](https://github.com/DustinWin/ruleset_geodata), [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)
- Go libraries: [spf13/cobra](https://github.com/spf13/cobra), [Charmbracelet](https://github.com/charmbracelet) ([Bubble Tea](https://github.com/charmbracelet/bubbletea), [Bubbles](https://github.com/charmbracelet/bubbles), [Lip Gloss](https://github.com/charmbracelet/lipgloss), [Huh](https://github.com/charmbracelet/huh)), [skip2/go-qrcode](https://github.com/skip2/go-qrcode), [yaml/go-yaml](https://github.com/yaml/go-yaml)
- Demos &amp; tooling: [charmbracelet/vhs](https://github.com/charmbracelet/vhs), [dyoshikawa/rulesync](https://github.com/dyoshikawa/rulesync), [Fission-AI/OpenSpec](https://github.com/Fission-AI/OpenSpec)

## License & Disclaimer

Licensed under the [GNU General Public License v3.0 (GPL-3.0)](LICENSE). You may use, modify, and redistribute this software freely, provided any distributed derivative works remain open-source under GPL-3.0.

> [!IMPORTANT]
> `sing-box-aio` is an open-source proxy configuration and operations tool for learning, network protocol research, and lawful personal server administration. Comply with all applicable laws in your jurisdiction and your server's hosting location. This software is provided "AS IS" without warranty; users assume all operational and legal responsibility.

## Sponsor

If you find this project useful, a **Star** is always welcome. If you'd like to buy the author a coffee, you can scan the WeChat sponsor code below:

<div align="center">
  <img src="docs/assets/sponsor-wechat.jpg" alt="WeChat Sponsor QR Code" width="240" />
</div>
