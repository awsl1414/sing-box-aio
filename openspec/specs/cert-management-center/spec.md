# cert-management-center Specification

## Purpose

定义 `internal/cert` 统一证书管理中心的行为契约与安全边界，覆盖内置 ECDSA P-256 自签证书生成、原生 `certificate_providers` 引用解析、本地与多源网络拉取（`local`/`http`/`webdav`/`s3` 纯 Go Signature V4）、四重校验增量同步流水线、防降级与 Hysteria-2 禁用 Ed25519 门禁、14 天到期预警及协议绑定引用保护。

## Requirements

### Requirement: Built-in ECDSA P-256 self-signed certificate generation
The `internal/cert` package SHALL generate self-signed X.509 certificates and private keys purely with Go standard library `crypto/ecdsa` using `elliptic.P256()`, defaulting to 3650 days validity and including the requested SNI as a SAN DNSName (or IP address when the SNI is an IP literal).

#### Scenario: Self-signed certificate uses P-256 and strict file permissions
- **WHEN** generating a self-signed certificate with `GenerateSelfSigned` for SNI `www.bing.com`
- **THEN** the certificate key algorithm MUST be `ECDSA-P256` (never Ed25519), the certificate file SHALL be written atomically with mode `0644`, the private key file SHALL be written atomically with mode `0600`, and both parent directories SHALL be created automatically if missing.

#### Scenario: Fingerprints return hex leaf digest and Base64 SPKI digest
- **WHEN** a self-signed certificate is generated or inspected
- **THEN** `CertSHA256` SHALL be the lowercase hex-encoded SHA-256 digest of the leaf certificate DER bytes, and `PubKeySHA256` SHALL be the standard Base64-encoded SHA-256 digest of the leaf SPKI DER bytes (44 characters, matching `certificate_public_key_sha256`).

### Requirement: Certificate parsing and compliance validation
The `internal/cert` package SHALL provide `ParseAndInspect` and `ValidateCert` to parse PEM certificate chains, verify strict key-pair matching via `tls.X509KeyPair`, extract metadata (`Subject`, `Issuer`, `DNSNames`, `NotBefore`, `NotAfter`, `KeyAlgorithm`, `CertSHA256`, `PubKeySHA256`, `DaysRemaining`), and enforce compliance rules.

#### Scenario: Mismatched certificate and private key are rejected
- **WHEN** inspecting a PEM certificate paired with a different private key
- **THEN** `ParseAndInspect` SHALL return a descriptive validation error.

#### Scenario: Expired or not-yet-valid certificate is rejected
- **WHEN** validating a certificate whose `NotAfter` is less than or equal to the current time, or whose `NotBefore` is more than 5 minutes in the future
- **THEN** `ValidateCert` SHALL return a descriptive validation error (`cert_expired` or not-yet-valid).

#### Scenario: Downgrade overwrite is blocked unless forced
- **WHEN** validating a replacement certificate whose `NotAfter` is earlier than the currently active valid certificate's `NotAfter`
- **THEN** `ValidateCert` SHALL reject the overwrite with `cert_downgrade` when `Force` is `false`, and SHALL allow it when `Force` is `true`.

#### Scenario: Ed25519 certificate is forbidden for Hysteria-2 (fail closed)
- **WHEN** validating or binding an Ed25519 certificate with `ForbidEd25519` set or for a certificate bound to `hysteria2` (or when keypair parsing fails during the Ed25519 check)
- **THEN** the operation SHALL fail closed (`cert_ed25519_forbidden` or the parse error) and MUST NOT modify existing certificate files or state bindings.

### Requirement: Pure Go S3 Signature V4 signing
The `internal/cert` package SHALL implement AWS S3 Signature V4 request signing for `GET` and `HEAD` requests using only Go standard library packages, supporting virtual-hosted and path-style addressing plus custom S3-compatible endpoints (Cloudflare R2, MinIO, AWS S3, Aliyun OSS, Backblaze B2).

#### Scenario: SigV4 authorization header matches reference vector
- **WHEN** signing a `GET` request with known credentials, region, endpoint, bucket, object key, and fixed UTC timestamp
- **THEN** `SignS3Request` SHALL set `X-Amz-Date`, `X-Amz-Content-Sha256`, and `Authorization` headers matching the official AWS SigV4 calculation.

#### Scenario: Path-style addressing works for IP and custom endpoints
- **WHEN** constructing an S3 object URL with `PathStyle: true` or an IP/localhost endpoint
- **THEN** `BuildS3ObjectURL` SHALL encode the bucket as the first path segment (`/<bucket>/<key>`) with RFC 3986 path escaping.

### Requirement: Multi-source certificate fetchers
The `internal/cert` package SHALL provide a unified `Fetcher` interface supporting `local`, `http`, `webdav`, and `s3` sources with HTTPS enforcement by default and ETag-based incremental skipping.

#### Scenario: Local import supports copy and reference modes with tag and path containment
- **WHEN** importing a local certificate via `ImportLocal` (or syncing any managed certificate)
- **THEN** the tag SHALL be trimmed and validated via `state.ValidateCertTag`, `copy` mode SHALL verify target paths stay strictly inside `<managedDir>` before atomically copying validated PEM files into `<managedDir>/<tag>/fullchain.pem` (`0644`) and `privkey.pem` (`0600`) while recording source paths for future syncs, and `reference` mode SHALL validate and reference the external paths in place without duplicating files.

#### Scenario: HTTP and WebDAV reject plaintext HTTP by default
- **WHEN** fetching from an `http://` URL without explicitly enabling `AllowInsecure`
- **THEN** the fetcher SHALL return a validation error (`cert_insecure_scheme`).

#### Scenario: HTTP supports Basic and Bearer authentication with ETag skip
- **WHEN** fetching from an HTTPS `http` or `webdav` source whose remote `ETag` matches the previously synced value and `Force` is `false`
- **THEN** the fetcher SHALL send appropriate `Authorization` and `If-None-Match` headers and return `NotModified: true` without overwriting local files.

#### Scenario: S3 fetcher performs signed HEAD check and GET download
- **WHEN** syncing from an `s3` source with matching `ETag` values and `Force` is `false`
- **THEN** the fetcher SHALL return `NotModified: true` after signed `HEAD` checks; when an `ETag` changes or `Force` is `true`, it SHALL download both objects via signed `GET` requests.

### Requirement: Unified certificate manager, incremental sync, and expiry warnings
The `internal/cert` `Manager` SHALL resolve certificate references (`self_signed`, native `provider`, `managed`), list statuses with expiry warnings (default 14 days), execute the four-stage incremental sync pipeline, and protect active bindings from accidental removal.

#### Scenario: ResolveCertRef resolves all three certificate kinds
- **WHEN** calling `ResolveCertRef` for `"self_signed"`, a configured `provider` tag, or a configured `managed` tag
- **THEN** it SHALL return a `ResolvedCert` with matching `Kind` (`self_signed`, `provider`, or `managed`) and paths/provider metadata; unknown references SHALL return a `NotFoundError`.

#### Scenario: Sync skips unchanged certificates and updates metadata on change
- **WHEN** calling `SyncOne` with unchanged `ETag` or `SHA256` and `Force: false`
- **THEN** it SHALL return `Changed: false`, `Skipped: true`, and `NeedsReload: false`; when a valid newer certificate is fetched, it SHALL atomically write `0644`/`0600` files, update `ETag`, `SHA256`, `NotAfter`, and `LastSyncAt`, clear `LastError`, and return `Changed: true` with affected `BoundTargets`.

#### Scenario: Remote or validation failure preserves existing certificate files
- **WHEN** `SyncOne` encounters a remote HTTP 500 error, malformed PEM, expired cert, downgrade cert, or Ed25519 cert bound to Hysteria-2
- **THEN** the existing certificate and key files on disk MUST remain byte-for-byte unchanged, `LastError` SHALL be updated on the managed certificate entry, and `SyncResult` SHALL report `Changed: false` with the error detail.

#### Scenario: Expiry warning flags certificates within warn_before_days window
- **WHEN** calling `ListStatus` on a certificate expiring within `sync_schedule.warn_before_days` (default `14` days)
- **THEN** `CertStatus.ExpiringSoon` SHALL be `true` and `Expired` SHALL be `false`; expired certificates SHALL set `Expired: true`.

#### Scenario: Remove protects active bindings, cleans disabled refs, and removes copy-mode files
- **WHEN** calling `Remove` on a certificate referenced by an enabled protocol (or `self_signed` bound to `sub-server`) with `force: false`
- **THEN** `Remove` SHALL return a validation error (`cert_in_use`) and keep the certificate entry intact.
- **WHEN** `Remove` succeeds (no active binding or `force: true`)
- **THEN** it SHALL clear dangling `CertRef` bindings across all protocols (including disabled ones) and remove managed `fullchain.pem`/`privkey.pem` files and empty `certs/<tag>` directory for `copy`-mode entries (never deleting external `reference`-mode files).

### Requirement: SPKI public key pinning uses standard Base64 SHA-256
`cert.SelfSignResult.PubKeySHA256`, `cert.CertInfo.PubKeySHA256`, `state.SelfSignedCertConfig.PubKeySHA256`, and `state.ManagedCert.PubKeySHA256` SHALL store the standard Base64-encoded SHA-256 digest of the leaf certificate SPKI DER bytes (44 characters, decoding to 32 bytes).

#### Scenario: Self-sign and inspect produce valid Base64 SPKI SHA-256
- **WHEN** generating a self-signed certificate or inspecting a PEM certificate pair
- **THEN** `PubKeySHA256` SHALL decode via `base64.StdEncoding` to the 32-byte SHA-256 of `leaf.RawSubjectPublicKeyInfo`.

#### Scenario: Client Sing-box rendering derives SPKI pin fallback without emitting certificate_sha256
- **WHEN** rendering a client `sing-box` config where `state` lacks `PubKeySHA256` but provides a readable `cert_path`
- **THEN** `tls.certificate_public_key_sha256` SHALL contain the derived Base64 SPKI SHA-256 array, and `certificate_sha256` SHALL NOT appear anywhere in the rendered JSON.
