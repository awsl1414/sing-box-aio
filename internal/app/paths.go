package app

import "os"

const (
	// System directories & config/state paths.
	DefaultStateDir        = "/etc/sing-box-aio"
	DefaultStatePath       = "/etc/sing-box-aio/state.json"
	DefaultCertsDir        = "/etc/sing-box-aio/certs"
	DefaultSingBoxDir      = "/etc/sing-box"
	DefaultConfigPath      = "/etc/sing-box/config.json"
	DefaultWorkingDir      = "/var/lib/sing-box-aio"
	DefaultRulesetCacheDir = "/var/lib/sing-box-aio/rulesets"
	DefaultDashboardDir    = "/var/lib/sing-box-aio/dashboard"
	DefaultCacheDBPath     = "/var/lib/sing-box-aio/cache.db"
	DefaultSelfBinaryPath  = "/usr/local/bin/sing-box-aio"
	DefaultCoreBinaryPath  = "/usr/local/bin/sing-box"
	DefaultBBRSysctlPath   = "/etc/sysctl.d/99-sing-box-aio-bbr.conf"

	// Canonical file & directory permissions.
	SystemDirMode   os.FileMode = 0o755 // /etc/sing-box-aio, /var/lib/sing-box-aio, certs/
	PrivateFileMode os.FileMode = 0o600 // state.json, state.json.lock, *.key, privkey.pem, plaintext exports
	PublicCertMode  os.FileMode = 0o644 // *.pem, fullchain.pem, redacted exports
	PrivateDirMode  os.FileMode = 0o700 // standalone key-only dirs when keyDir != certDir
)
