<div align="center">

<p>
  <img src="internal/web/assets/og-card.png" alt="Hoshi API — Open interfaces for art, sound, trivia, and language" width="100%">
</p>

<h1>Hoshi API</h1>

<p>
  <strong>English</strong> ·
  <a href="README.zh-TW.md">繁體中文</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a>
</p>

<p>
  <a href="https://api.oha.li"><img src="https://img.shields.io/badge/Live%20Demo-api.oha.li-2558b8?style=flat-square" alt="Live Demo"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/releases"><img src="https://img.shields.io/github/v/release/hoshimoe/hoshi-api?style=flat-square&color=3b6cb7" alt="Latest Release"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/hoshimoe/hoshi-api/release.yml?label=Release&style=flat-square&color=b57b1e" alt="Release Workflow"></a>
  <img src="https://img.shields.io/badge/Go-Pure--Go%20Static%20Binary-0e8e78?style=flat-square" alt="Single Static Binary">
  <img src="https://img.shields.io/badge/Portal-4%20Languages%20%C2%B7%20Light%2FDark-d45b36?style=flat-square" alt="4 Languages Portal">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-525766?style=flat-square" alt="MIT License"></a>
</p>

<p>
  <strong>A modular, single-binary open API platform written in Go.</strong><br>
  Curated random artwork, lossless music catalog, multilingual trivia, and a free zero-key Google Translate relay — with local <code>res</code> delivery, built-in Hub-Edge mTLS 1.3 stats sync, and an embedded data-driven web portal.
</p>

</div>

---

> **Live Instance:** [https://api.oha.li](https://api.oha.li) · **Successor to NekoAPI:** Hoshi API replaces legacy NekoAPI with a zero-dependency pure-Go static binary, strict YAML configuration, local/hybrid disk delivery, and built-in multi-node mTLS statistics synchronization.

## Key Features

- **Compile-Time Module Framework ([`internal/module`](internal/module/module.go))**: Every API registers cleanly through a unified Go interface with zero runtime scripts or legacy admin write backends. Adding a module automatically exposes it in the public catalog and interactive Playground with live parameter options and searchable comboboxes.
- **Local, Remote & Hybrid `res` Delivery ([`internal/media`](internal/media/library.go))**: Source-independent logical catalogs support `local`, `remote`, and `hybrid` (local-first with automatic remote fallback). Local files are strictly confined with Go 1.24 `os.Root` against traversal and symlink escape, with native HTTP `Range` / `ETag` streaming and optional `X-Accel-Redirect`.
- **Free Zero-Key Translate Relay ([`modules/translate`](modules/translate/translate.go) + [`internal/outbound`](internal/outbound/pool.go))**: Supports direct egress, single local rotating proxies, or multi-proxy pools (`http`, `https`, `socks5`, `socks5h`), connection reuse, semantic 429/403/CAPTCHA circuit breaking with direct fallback, LRU result caching, and rate/concurrency/length guards — with zero proxy details ever exposed publicly.
- **Built-In Hub-Edge mTLS 1.3 Sync ([`internal/cluster`](internal/cluster/coordinator.go) + [`internal/pki`](internal/pki/pki.go))**: Hot request paths aggregate counts purely in memory (zero cross-node latency) and push idempotent batches over mTLS 1.3 to the Hub with offline disk spooling, cross-node paginated history queries, and independent daily trend tables.
- **Data-Driven Public Portal ([`internal/web`](internal/web/web.go))**: Embedded zero-framework 4-language (English, Traditional Chinese, Simplified Chinese, Japanese) light/dark/auto UI driven by `/api/v1/meta`, `/api/v1/health`, `/api/v1/stats`, and `/api/v1/recent`. Includes live Playground dropdowns & searchable artist autocomplete, 14-day interactive trend crosshair, paginated/searchable global call history with visual image gallery, browser-local personal history, content-hash asset versioning, and built-in SEO (`/robots.txt`, `/sitemap.xml`, `/site.webmanifest`, Open Graph & JSON-LD).

## Quick Start

### Option 1: Pre-built Static Binary (16 Platforms)

Download the archive for your OS/architecture from [GitHub Releases](https://github.com/hoshimoe/hoshi-api/releases) (every release ships `CGO_ENABLED=0` static binaries, `SHA256SUMS`, `THIRD_PARTY_NOTICES.txt`, and GitHub build provenance attestations):

```sh
# Optional: verify checksum & GitHub build provenance
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify hoshi-api_*.tar.gz --repo hoshimoe/hoshi-api

# Extract, configure, and start
tar -xzf hoshi-api_*_linux_amd64.tar.gz
cd hoshi-api_*_linux_amd64
cp config.example.yaml config.yaml
./hoshi-api serve -config config.yaml
```

### Option 2: Build from Source

```sh
git clone https://github.com/hoshimoe/hoshi-api.git
cd hoshi-api
cp config.example.yaml config.yaml
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o hoshi-api ./cmd/hoshi-api
./hoshi-api serve -config config.yaml
```

You can also test and build static release artifacts with [`hoshi-build`](https://github.com/Hoshivel/hoshi-build):

```sh
hoshi test
hoshi build
```

## Multi-Node Hub-Edge mTLS Deployment

Run identical single-binary instances across regions or behind any reverse proxy / load balancer while sharing unified global statistics and call history — without exposing SQLite or opening a shared SQL database across nodes.

1. **Issue CA and node certificates** using the built-in ECDSA P-256 PKI (no OpenSSL scripting needed):

```sh
./hoshi-api pki init-ca -out ./certs
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role hub  -name hub-main   -san dns:hub.example.com,ip:127.0.0.1
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role edge -name edge-01
```

2. **Hub node**: Configure `cluster.mode: hub`, `cluster.sqlite_path`, and `cluster.hub.{listen,ca_file,cert_file,key_file}`, then run `./hoshi-api serve`.
3. **Edge nodes**: Configure `cluster.mode: edge` and `cluster.edge.{hub_url,server_name,ca_file,cert_file,key_file,spool_file}` (no database needed on edge nodes).

## Reverse Proxy & Legacy NekoAPI Compatibility

Set `server.public_url` (e.g. `https://api.oha.li`) and `server.trusted_proxies` (`127.0.0.1/32`, `::1/128`) behind Nginx. If migrating an existing NekoAPI domain, you can preserve legacy endpoints seamlessly in Nginx:

```nginx
rewrite ^/(img|image)/?$ /api/v1/image/random last;
rewrite ^/music/?$       /api/v1/music/random last;
rewrite ^/tidbit/?$      /api/v1/tidbit/random last;
```

## Catalog Scanning & Legacy Conversion

```sh
# Scan a local res directory directly into a unified v1 logical catalog
./hoshi-api catalog scan -dir /srv/res/image -out ./data/catalog/images.json -exts jpg,jpeg,png,webp,gif

# Convert legacy NekoAPI JSON catalogs into domain-free v1 catalogs
./hoshi-api catalog convert -kind image -in ./image_neko_data.json -out ./data/catalog/images.json
./hoshi-api catalog convert -kind music -in ./music_neko_data.json -out ./data/catalog/music.json
```

## API v1 Overview

| Category | Method & Path | Description |
|---|---|---|
| System | `GET /healthz` | Lightweight load-balancer liveness probe |
| System | `GET /api/v1/meta` | Service metadata, active module descriptors & live parameter options |
| System | `GET /api/v1/health` | Sanitized module, source & cluster sync health summary |
| System | `GET /api/v1/stats` | Global totals, today's counts & 14-day per-module trend |
| System | `GET /api/v1/recent` | Paginated, searchable global call history (`module`, `category`, `q`, `limit`, `cursor`; never stores visitor IPs) |
| Local Res | `GET /api/v1/res/{module}/{source}/{id}` | Catalog-verified `os.Root` static media delivery with `Range` & `ETag` |
| Image | `GET /api/v1/image/random` | Random artwork (`category`, `source`, `min_size`, `max_size`, `delivery=redirect\|stream\|json`, `count`) |
| Image | `GET /api/v1/image/categories` / `sources` | Category counts & source health |
| Music | `GET /api/v1/music/random` | Random track (`artist`, `source`, `min_size`, `max_size`, `delivery`, `count`) |
| Music | `GET /api/v1/music/tracks` | Cursor-paginated track search (`artist`, `source`, `q`, `limit`, `cursor`) |
| Music | `GET /api/v1/music/artists` / `sources` | Artist track counts & source health |
| Tidbit | `GET /api/v1/tidbit/random` | Random trivia (`lang`, `category`, `count`) |
| Tidbit | `GET /api/v1/tidbit/items` | Cursor-paginated trivia search (`lang`, `category`, `q`, `limit`, `cursor`) |
| Tidbit | `GET /api/v1/tidbit/languages` / `categories` | Available languages & category counts |
| Translate | `POST /api/v1/translate` | Single `text` or batch `texts` translation (`source=auto`, `target`) |
| Translate | `GET /api/v1/translate` | Quick query translation (`q`, `source`, `target`) |
| Translate | `GET /api/v1/translate/languages` | Supported language codes & native labels |

> Size parameters (`min_size` / `max_size`) accept case-insensitive units: `B`, `byte`/`bytes`, `KB`/`KiB`, `MB`/`MiB`, `GB`/`GiB`, `TB`/`TiB` (e.g. `200kb`, `1.5mb`, `512byte`).

## Extending with Custom Modules

1. Implement [`module.Module`](internal/module/module.go) under `modules/<your_module>/` (returning live `ParamSpec` options in `Describe()` automatically renders selects or searchable comboboxes in the Playground).
2. Register the module in [`cmd/hoshi-api/modules.go`](cmd/hoshi-api/modules.go).
3. Enable `modules.<your_module>.enabled: true` in `config.yaml`.

## License

[MIT License](LICENSE)
