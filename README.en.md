<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.svg" />
    <img alt="sing-box-aio — Single-Binary Go Multi-Protocol Proxy & Routing Suite" src="docs/assets/hero-dark.svg" width="100%" />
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
    A <strong>single-binary Go</strong> CLI &amp; TUI manager for <code>sing-box 1.14+</code> on Linux VPS,<br />
    combining VLESS-Reality / Hysteria2 / AnyTLS / TUIC-v5 / NaiveProxy, self-hosted Mihomo &amp; sing-box subscriptions, and dual-side routing.
  </p>
</div>

---

## One-Line Install to Ready-to-Use

```bash
curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sudo sh
sudo sbaio
```

<div align="center">
  <img src="docs/assets/install-init.gif" alt="One-line install to rapid initialization: SHA-256 verified install, transparent port conflict resolution, live multi-step deployment, and instant QR delivery" width="96%" />
  <br />
  <sub>Recorded on Ubuntu Linux x86_64: SHA-256 verified install → transparent port 443 conflict prompt (never silently overwrites or stops existing web services) → live multi-step progress → instant QR code delivery</sub>
</div>

> The installer detects Linux `amd64` / `arm64`, verifies SHA-256 checksums, installs `/usr/local/bin/sing-box-aio`, and symlinks `sbaio`. For non-root installation, append `-- --install-dir ~/.local/bin`. You can also initialize headlessly via `sudo sbaio init`.

---

## Key Highlights

- **Modern Zero-Deprecation Configs**: Generates native `sing-box >= 1.14` configurations exclusively. Every mutation passes `sing-box check` before atomic replacement, with automatic rollback on failure.
- **Out-of-the-Box & Transparent**: Enables 3 domain-free primary protocols by default (`VLESS-Reality`, `Hysteria-2`, `AnyTLS`). Pre-flight port checks surface conflicts clearly and require explicit user choice—no silent port overrides.
- **Protocol Readiness Tiers**: Supports 8 modern inbound protocols (5 ready out of the box without a domain + 3 requiring explicit TLS certificates/CDN) with pre-flight checks and client compatibility guidance.
- **Fully Local Subscriptions**: Built-in HTTP/TLS subscription server and self-hosted `.srs` rule-set mirror, rendering `sing-box`, `Mihomo` (zero-MMDB DNS), universal URI, Base64, and centered terminal QR codes locally with zero third-party converters.
- **Real-World Weak-Network Tuning**: Read-only network diagnostics (`doctor`), dual-stack isolated auto-testing, multi-CDN preferred endpoints, optional Hysteria-2 Brutal, and cycle-checked chained external outbounds.
- **CLI & TUI Dual First-Class Citizens**: 100% feature parity across Cobra CLI and Bubble Tea v2 TUI, featuring adaptive dark/light themes, full mouse support, OSC 52 clipboard copy, state-preserving `F1` help, and friendly `sudo` guidance.

### Supported Protocols & Clients

| Inbound Protocol | Readiness Tier | Key Capabilities | Compatible Clients |
| --- | --- | --- | --- |
| **VLESS-Reality-Vision** | Domain-Free · Default On | Port 443 priority, TLS 1.3 + h2 masquerading, zero cert overhead | sing-box / Mihomo / Shadowrocket / v2rayN |
| **Hysteria-2** | Domain-Free · Default On | High-loss QUIC, UDP port hopping, optional Brutal & obfs | sing-box / Mihomo / Shadowrocket / v2rayN |
| **AnyTLS** | Domain-Free · Default On | Mitigates TLS-in-TLS fingerprinting, idle session reuse | sing-box / Mihomo / Shadowrocket / v2rayN |
| **TUIC-v5** | Domain-Free · 1-Click | Low-latency QUIC, native UDP relay, extra multiplexed ports | sing-box / Mihomo / Shadowrocket / v2rayN |
| **ShadowTLS v3 + SS2022** | Domain-Free · 1-Click | TLS handshake camouflaging + Shadowsocks 2022 replay protection | sing-box / Mihomo / Shadowrocket |
| **NaiveProxy** | Real Domain Cert Required | Chromium-grade TLS stack mimicry, HTTP/2 & HTTP/3 | sing-box / NaiveProxy clients |
| **VMess-WS (TLS)** | CDN or TLS Cert Required | Cloudflare & multi-CDN preferred endpoint expansion | sing-box / Mihomo / Shadowrocket / v2rayN |
| **VLESS-HTTPUpgrade + ECH** | TLS Cert Required | Lightweight HTTPUpgrade transport, optional native ECH | sing-box 1.14+ (standard TLS on Mihomo) |

> Also includes built-in **Cloudflare Tunnel (native `cloudflared` inbound)**, **WARP-WireGuard outbound**, cycle-checked chained external outbounds, and a multi-source certificate center (ACME / Cloudflare Origin CA / Local / HTTPS / WebDAV / S3).

---

## Interactive TUI Preview

<div align="center">
  <img src="docs/assets/demo.gif" alt="sing-box-aio TUI tour: dashboard, 8 protocols, certificate center, routing presets, side-by-side subscription QR & config preview, and F1 help" width="96%" />
  <br />
  <sub>Full TUI tour: 6 views · 8 protocols with readiness tiers & port hopping · routing presets · side-by-side QR code & Sing-box / Mihomo preview · F1 state-preserving help</sub>
</div>

<br />

<details>
<summary><strong>Expand High-Res Static Screenshots (Side-by-Side QR &amp; Light Theme Support)</strong></summary>

<br />

| Local Subscription &amp; Side-by-Side QR (Dark Primary) | Adaptive Light Terminal Theme (`Ctrl+T` Toggle) |
| :---: | :---: |
| <img src="docs/assets/tui-subscription-qr.png" alt="Local subscription preview and centered QR code" width="100%" /> | <img src="docs/assets/tui-dashboard-light.png" alt="Adaptive light terminal theme dashboard" width="100%" /> |

</details>

---

## Frequently Used CLI Commands

```bash
sbaio doctor                       # Read-only kernel capability & dual-stack P90 network check (no root required)
sudo sbaio status                  # Overview of core, protocol ports, certificates, firewall, and subscription status
sudo sbaio proto list              # List all 8 inbound protocols with status and readiness checks
sudo sbaio route preset set full   # Switch client routing preset to full fine-grained groups
sudo sbaio sub show                # Print locally rendered subscription links and connection URIs
```

> Every subcommand supports machine-readable `--json` output and `--yes` non-interactive confirmation. Run `sbaio --help` or `sbaio completion <bash|zsh|fish>` for full usage.

## Documentation

| Document | Scope |
| --- | --- |
| [docs/FEATURE_TREE.md](docs/FEATURE_TREE.md) | Product feature tree, protocol readiness tiers, client group conventions, and boundaries (Chinese) |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | System architecture, module layout, `state.json` schema, and CLI/TUI contracts (Chinese) |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Completed milestones, UX refinements, and roadmap (Chinese) |
| [openspec/specs/](openspec/specs/) | Archived system-level living specifications (Chinese) |

## Local Development & Verification

This project manages multi-agent configurations via `rulesync` and spec-driven iterations via OpenSpec 2.x. Only edit `.rulesync/` and `rulesync.jsonc` (never hand-edit generated directories).

```bash
make sync               # Sync multi-agent directories and refresh OpenSpec skills
make verify             # Run all checks in parallel (rulesync + openspec + go vet/test)
go test -race ./...     # Run Go unit tests with race detector
```

> Run `make help` for all engineering commands.

## Acknowledgments

`sing-box-aio` is built on the shoulders of many outstanding open-source projects and communities. Special thanks to:

- **Core Proxy Engine & Rule-Set Ecosystem**
  - [SagerNet/sing-box](https://github.com/SagerNet/sing-box) — The universal proxy platform powering the core engine
  - [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — Mihomo / Clash.Meta client routing and configuration ecosystem
  - [DustinWin/ruleset_geodata](https://github.com/DustinWin/ruleset_geodata) — Default curated `.srs` / `.mrs` routing rule sets
  - [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) — Built-in fine-grained `.srs` / `.mrs` routing rule sets
- **Go Dependencies & Terminal UI**
  - [spf13/cobra](https://github.com/spf13/cobra) — CLI command tree and shell completion framework
  - [Charmbracelet](https://github.com/charmbracelet) ([Bubble Tea](https://github.com/charmbracelet/bubbletea), [Bubbles](https://github.com/charmbracelet/bubbles), [Lip Gloss](https://github.com/charmbracelet/lipgloss), [Huh](https://github.com/charmbracelet/huh)) — Modern terminal UI architecture, styling, and interactive forms
  - [skip2/go-qrcode](https://github.com/skip2/go-qrcode) — Pure Go QR code encoder for terminal rendering
  - [go-yaml/yaml](https://github.com/go-yaml/yaml) — YAML encoding and decoding for Mihomo subscriptions
- **Engineering & Documentation Tooling**
  - [charmbracelet/vhs](https://github.com/charmbracelet/vhs) — Reproducible terminal demo recording and screenshots
  - [dyoshikawa/rulesync](https://github.com/dyoshikawa/rulesync) &amp; [Fission-AI/OpenSpec](https://github.com/Fission-AI/OpenSpec) — Multi-agent config synchronization and spec-driven workflow

## License

Released under the [GNU General Public License v3.0 (GPL-3.0)](LICENSE). You may freely use, modify, and redistribute this software, provided that any distributed derivative works remain open-source under GPL-3.0 (closed-source redistribution of modified versions is not permitted).

## Disclaimer

> [!IMPORTANT]
> - `sing-box-aio` is an open-source configuration and operations management tool built on Go and `sing-box`, intended strictly for educational purposes, network protocol research, and lawful personal server administration.
> - Users must comply with all applicable laws and regulations of their local jurisdiction as well as the jurisdiction where their servers are hosted. Any unlawful or unauthorized use is strictly prohibited.
> - This software is provided "AS IS", without warranty of any kind. The authors and contributors assume no liability for any direct or indirect damages, service disruptions, or legal consequences arising from the use or modification of this project.

## Support & Sponsor

If you enjoy using `sing-box-aio`, a **Star** is always appreciated. If you'd like to buy the author a coffee, you can also support ongoing maintenance via WeChat Sponsor:

<div align="center">
  <img src="docs/assets/sponsor-wechat.jpg" alt="WeChat Sponsor QR Code — Support sing-box-aio development" width="260" />
  <br />
  <sub>Scan with WeChat to sponsor · Thank you for supporting open source</sub>
</div>
