# Changelog

All notable changes to this project will be documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [v2.2.3] — 2026-12-30

### Changed
- **Signal Slate UI Redesign** (`web/public/`):
  - Replaced `Plus Jakarta Sans` + `JetBrains Mono` with **`IBM Plex Sans`** + **`IBM Plex Mono`**, added `tabular-nums` for metrics/axes/counters, and raised functional/body text to a `>= 0.72rem` / `0.78rem` legibility floor.
  - Migrated to neutral-tinted OKLCH slate surface tokens with a single **Signal Teal** accent (`oklch(74% 0.125 182)`) and dark button ink (`oklch(14% 0.012 250)`) for WCAG AA contrast everywhere, including input placeholders.
  - Removed radial background blobs, all `backdrop-filter` glassmorphism, `background-clip: text` gradient headings, colored `box-shadow` glows, decorative pulsing dots, `border-left: 4px` toast side-tabs, and hardcoded neon inline colors.
  - Converted 9 floating KPI cards into a unified hairline-divided compact summary strip, flattened header pills into an inline telemetry bar, converted pill tabs into underline navigation, flattened nested modal/inspector containers, and fixed skipped `<h4>` → `<h3>` headings in Setup Guides.
  - Cleaned up `favicon.svg` to flat geometric slate + teal bars without SVG glow filters.
  - Verified **0 anti-patterns, 0 advisories** with live headless `impeccable detect` against the running Go binary.

## [v2.2.2] — 2026-12-30

### Security
- **Go toolchain CVEs**: Upgraded `go.mod` and `Dockerfile` builder from Go `1.26.1` to `1.26.12` (mitigates CVE-2026-97040, CVE-2026-111943, CVE-2026-56865, CVE-2026-56853, CVE-2026-32282, CVE-2026-32289, and Go 1.26.9 HTTP/2 DoS fixes).
- **Container base image**: Upgraded `Dockerfile` runtime stage from EOL `alpine:3.20` to `alpine:3.25` with `apk upgrade --no-cache` and reproducible `go mod download` layer caching.
- **Proxmox secret masking**: Masked `TokenSecret` (preserving `HasSecret`) in `ClusterRegistry.GetNodes` and `Syncer.GetClusterNodes` so `GET /api/cluster/nodes` never exposes plaintext secrets.
- **CORS & Nginx directive injection**: Fixed reflected `$http_origin` + `Access-Control-Allow-Credentials: true` in `internal/middleware` and added strict validation for `StripPrefix`, `IPWhitelist`, `RateLimit`, `CORSOrigins`, and `internal/upstream` tokens.
- **API & client hardening**:
  - Constant-time comparison for `X-Cluster-Token` and optional `API_AUTH_TOKEN` middleware (exempting `/api/status` and `/api/cluster/report`).
  - Configurable `CORS_ALLOWED_ORIGINS` env var (exact allowlist, `*`, or `none`/`same-origin`).
  - Request body limits (`http.MaxBytesReader`) on POST JSON routes and `10 MiB` response read caps on NPM, Proxmox, LXD, and Docker clients.
  - Added `Referrer-Policy` and `Permissions-Policy` response headers and `url.Parse` scheme/host validation in Proxmox client.
- **Dashboard XSS hardening**: Escaped `l.path`, `forward_scheme`, `forward_host`, and `domain` in `web/public/js/app.js`, replaced inline `onclick` string interpolation with DOM listeners, and escaped selectors with `CSS.escape`.
- **Repository hygiene**: Untracked stale prebuilt `npm-autodiscovery` binary from git index (already ignored in `.gitignore`).

### Fixed / Compatibility
- **Nginx Proxy Manager v2.17.1 compatibility**:
  - Added `requires_2fa` and `challenge_token` handling to `TokenResponse` and `Authenticate` with actionable error messaging.
  - Added `429 Too Many Requests` `Retry-After` backoff cooldown and `GET /api/tokens` token refresh prior to `POST /api/tokens` fallback.
  - Added `trust_forwarded_proto` (NPM v2.14.0+) across `ProxyHost`, `ProxyHostRequest`, label parsing, and `isUpdateRequired`.
  - Added `forward_path`/`access_list_id` on `ProxyHostLocation` and `certificate_id` on `Stream`/`StreamRequest`.
  - Added `NormalizeCertificateID` conforming to NPM v2.17.1 JSON Schema (integer `>= 0` or `"new"`).

### Added
- **CI pipeline**: Added `.github/workflows/ci.yml` with `go test -race ./...`, `go vet ./...`, build check, `govulncheck`, and Docker build verification.

## [v2.2.1] — 2026-10-25

### Changed
- Baseline production release with analytics, diagnostics, cluster fleet APIs, collapsible request inspector, inline SVG icons, and real client IP extraction.
