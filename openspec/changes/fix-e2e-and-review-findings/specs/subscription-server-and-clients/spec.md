# subscription-server-and-clients Specification

## Purpose

修正客户端 `sing-box` 的 Hysteria-2 `server_ports` 分隔符与 ECH 配置透传、Mihomo gecko 混淆参数透传，以及 `subserver` 规则集文件名校验一致性。

## ADDED Requirements

### Requirement: Client Hysteria-2 port hopping uses colon syntax in sing-box JSON
The `sing-box` client renderer SHALL normalize Hysteria-2 `server_ports` ranges to colon-separated format (e.g. `"20000:30000"`), while preserving hyphen-separated format in share URIs (`mport=`) and Mihomo YAML (`ports`).

#### Scenario: Both colon and hyphen inputs normalize to colon in sing-box JSON
- **WHEN** `hysteria2.hop_ports` contains `"20000:30000"` or `"20000-30000"`
- **THEN** the rendered `sing-box` client JSON SHALL emit `"server_ports": ["20000:30000"]`.

### Requirement: Subserver rule filename matching aligns with routing ruleset tags
The `subserver` `/rules/<token>/<file>` handler SHALL accept valid uppercase, lowercase, digit, underscore, hyphen, and single-dot tags ending in `.srs` or `.mrs`, while continuing to reject `..`, `%2e`, backslashes, and directory traversal with HTTP 404.

#### Scenario: Uppercase and dotted tags are accepted while traversal is rejected
- **WHEN** requesting `/rules/<token>/CN.srs` or `/rules/<token>/foo.bar.srs` present in cache dir
- **THEN** the handler SHALL return HTTP 200; requests containing `..` or `%2e` SHALL continue to return HTTP 404.
