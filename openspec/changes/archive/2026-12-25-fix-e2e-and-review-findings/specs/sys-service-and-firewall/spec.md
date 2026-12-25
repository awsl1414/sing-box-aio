# sys-service-and-firewall Specification

## Purpose

补齐独立订阅服务 `sing-box-aio-sub.service` 的热重载指令与 systemd 路径安全引用。

## ADDED Requirements

### Requirement: Sub-server systemd unit supports SIGHUP reload and safe path quoting
`sys.DefaultSubServerServiceSpec` SHALL define `ExecReload` as `"/bin/kill -HUP $MAINPID"`, and default service spec builders SHALL quote systemd `ExecStart` path arguments containing whitespace or special characters.

#### Scenario: Rendered sub-server unit includes ExecReload and quotes spaced paths
- **WHEN** installing `sing-box-aio-sub` via `SystemdManager` with paths containing spaces
- **THEN** the generated `.service` file SHALL include `ExecReload=/bin/kill -HUP $MAINPID` and double-quoted path arguments in `ExecStart`.
