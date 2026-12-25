# cert-management-center Specification

## Purpose

统一 `PubKeySHA256` 为 `sing-box 1.14+` 原生 Base64 SPKI SHA-256 格式，在状态导入与同步时落盘并支持从本地证书文件派生，同时补充活跃绑定目标查询能力。

## ADDED Requirements

### Requirement: SPKI public key pinning uses standard Base64 SHA-256
`cert.SelfSignResult.PubKeySHA256`, `cert.CertInfo.PubKeySHA256`, `state.SelfSignedCertConfig.PubKeySHA256`, and `state.ManagedCert.PubKeySHA256` SHALL store the standard Base64-encoded SHA-256 digest of the leaf certificate SPKI DER bytes (44 characters, decoding to 32 bytes).

#### Scenario: Self-sign and inspect produce valid Base64 SPKI SHA-256
- **WHEN** generating a self-signed certificate or inspecting a PEM certificate pair
- **THEN** `PubKeySHA256` SHALL decode via `base64.StdEncoding` to the 32-byte SHA-256 of `leaf.RawSubjectPublicKeyInfo`.

#### Scenario: Client Sing-box rendering derives SPKI pin fallback without emitting certificate_sha256
- **WHEN** rendering a client `sing-box` config where `state` lacks `PubKeySHA256` but provides a readable `cert_path`
- **THEN** `tls.certificate_public_key_sha256` SHALL contain the derived Base64 SPKI SHA-256 array, and `certificate_sha256` SHALL NOT appear anywhere in the rendered JSON.
