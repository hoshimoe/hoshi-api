<div align="center">

<p>
  <img src="internal/web/assets/og-card.png" alt="Hoshi API — アート・音楽・トリビア・翻訳のためのオープン API" width="100%">
</p>

<h1>Hoshi API</h1>

<p>
  <a href="README.md">English</a> ·
  <a href="README.zh-TW.md">繁體中文</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <strong>日本語</strong>
</p>

<p>
  <a href="https://api.oha.li"><img src="https://img.shields.io/badge/Live%20Demo-api.oha.li-2558b8?style=flat-square" alt="ライブデモ"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/releases"><img src="https://img.shields.io/github/v/release/hoshimoe/hoshi-api?style=flat-square&color=3b6cb7" alt="最新リリース"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/hoshimoe/hoshi-api/release.yml?label=Release&style=flat-square&color=b57b1e" alt="リリースワークフロー"></a>
  <img src="https://img.shields.io/badge/Go-Pure--Go%20Static%20Binary-0e8e78?style=flat-square" alt="単一静的バイナリ">
  <img src="https://img.shields.io/badge/Portal-4%20Languages%20%C2%B7%20Light%2FDark-d45b36?style=flat-square" alt="4言語ポータル">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-525766?style=flat-square" alt="MIT ライセンス"></a>
</p>

<p>
  <strong>単一静的バイナリで動作する Go 製モジュラー公開 API プラットフォーム。</strong><br>
  厳選ランダム画像、ロスレス音楽、多言語トリビア、無料の Google 翻訳リレーを統合し、ローカル <code>res</code> 配信、Hub-Edge mTLS 1.3 統計同期、データ駆動の公開ポータルを内蔵しています。
</p>

</div>

---

> **公開インスタンス：** [https://api.oha.li](https://api.oha.li) · **NekoAPI の後継：** Hoshi API は依存ゼロの純 Go 静的バイナリ、厳格な YAML 設定、ローカル／ハイブリッド配信、内蔵マルチノード mTLS 統計同期により旧 NekoAPI を全面刷新します。

## 主な特徴

- **コンパイル時モジュールフレームワーク（[`internal/module`](internal/module/module.go)）**：すべての API を共通インターフェースで対等に登録。動的スクリプトや旧管理画面を排し、モジュールを追加するだけで公開カタログとプレイグラウンド（動的選択肢・補完入力対応）に自動反映されます。
- **ローカル／リモート／ハイブリッド `res` 配信（[`internal/media`](internal/media/library.go)）**：ドメイン非依存の論理カタログにより `local`・`remote`・`hybrid`（ローカル優先・欠損時リモートフォールバック）に対応。Go 1.24 の `os.Root` でパストラバーサルやシンボリックリンク脱出を防ぎ、HTTP `Range`／`ETag` 配信と `X-Accel-Redirect` を備えます。
- **無料・キー不要の翻訳リレー（[`modules/translate`](modules/translate/translate.go) + [`internal/outbound`](internal/outbound/pool.go)）**：直結、単一ローカルローテーションプロキシ、複数プロキシプール（`http`／`https`／`socks5`／`socks5h`）、コネクション再利用、429/403/CAPTCHA サーキットブレーカーと直結フォールバック、LRU キャッシュ、各種レート／文字数制限に対応し、プロキシ情報は公開 API に一切露出しません。
- **単一バイナリ内蔵 Hub-Edge mTLS 1.3 同期（[`internal/cluster`](internal/cluster/coordinator.go) + [`internal/pki`](internal/pki/pki.go)）**：リクエスト処理中はメモリ内集計のみでゼロ遅延を維持し、バックグラウンドで mTLS 1.3 冪等バッチを Hub へ同期。オフラインディスクスプール、ノード横断の履歴検索、独立した日次統計テーブルを備えます。
- **データ駆動の公開ポータル（[`internal/web`](internal/web/web.go)）**：外部フレームワーク不要の4言語（英語・繁体字・簡体字・日本語）＆ライト／ダーク／自動対応 UI をバイナリに埋め込み。動的選択肢・アーティスト検索補完付きプレイグラウンド、全領域クロスヘア付き14日間トレンド、ページネーション＆検索対応の全体／自分履歴と画像ギャラリー、コンテンツハッシュ配信、SEO エンドポイント（`/robots.txt`、`/sitemap.xml`、`/site.webmanifest`、Open Graph、JSON-LD）を標準搭載します。

## クイックスタート

### 方法 1：ビルド済み静的バイナリを使用（16 プラットフォーム）

[GitHub Releases](https://github.com/hoshimoe/hoshi-api/releases) から対象 OS／アーキテクチャのアーカイブをダウンロードします（すべてのリリースに `CGO_ENABLED=0` 静的バイナリ、`SHA256SUMS`、`THIRD_PARTY_NOTICES.txt`、GitHub ビルド来歴証明が付属します）：

```sh
# 任意：チェックサムと GitHub ビルド来歴証明を検証
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify hoshi-api_*.tar.gz --repo hoshimoe/hoshi-api

# 展開・設定して起動
tar -xzf hoshi-api_*_linux_amd64.tar.gz
cd hoshi-api_*_linux_amd64
cp config.example.yaml config.yaml
./hoshi-api serve -config config.yaml
```

### 方法 2：ソースからビルド

```sh
git clone https://github.com/hoshimoe/hoshi-api.git
cd hoshi-api
cp config.example.yaml config.yaml
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o hoshi-api ./cmd/hoshi-api
./hoshi-api serve -config config.yaml
```

[`hoshi-build`](https://github.com/Hoshivel/hoshi-build) を用いた標準テスト・静的ビルドにも対応しています：

```sh
hoshi test
hoshi build
```

## マルチノード Hub-Edge mTLS デプロイ

リバースプロキシやロードバランサー配下の各サーバーに同じ単一バイナリを配置するだけで、共有データベース不要のまま全体の統計と履歴を統合管理できます。

1. **内蔵 PKI（ECDSA P-256）で CA とノード証明書を発行**（OpenSSL 手動操作不要）：

```sh
./hoshi-api pki init-ca -out ./certs
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role hub  -name hub-main -san dns:hub.example.com,ip:127.0.0.1
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role edge -name edge-01
```

2. **Hub ノード**：`cluster.mode: hub`、`cluster.sqlite_path`、`cluster.hub.{listen,ca_file,cert_file,key_file}` を設定して起動します。
3. **Edge ノード**：`cluster.mode: edge`、`cluster.edge.{hub_url,server_name,ca_file,cert_file,key_file,spool_file}` を設定します（Edge 側にデータベースは不要）。

## リバースプロキシと旧 NekoAPI 互換設定

Nginx 配下では `server.public_url`（例：`https://api.oha.li`）と `server.trusted_proxies`（`127.0.0.1/32`、`::1/128`）の設定を推奨します。旧 NekoAPI ドメインから移行する場合は Nginx 側で互換リライトを追加できます：

```nginx
rewrite ^/(img|image)/?$ /api/v1/image/random last;
rewrite ^/music/?$       /api/v1/music/random last;
rewrite ^/tidbit/?$      /api/v1/tidbit/random last;
```

## カタログ生成・旧形式変換ツール

```sh
# ローカルフォルダをスキャンして統一 v1 カタログを生成
./hoshi-api catalog scan -dir /srv/res/image -out ./data/catalog/images.json -exts jpg,jpeg,png,webp,gif

# 旧 NekoAPI JSON をドメイン非依存の v1 カタログへ変換
./hoshi-api catalog convert -kind image -in ./image_neko_data.json -out ./data/catalog/images.json
./hoshi-api catalog convert -kind music -in ./music_neko_data.json -out ./data/catalog/music.json
```

## API v1 エンドポイント一覧

| カテゴリ | Method & Path | 説明 |
|---|---|---|
| システム | `GET /healthz` | ロードバランサー向け軽量ヘルスチェック |
| システム | `GET /api/v1/meta` | サービス情報・有効モジュール定義・動的パラメータ選択肢 |
| システム | `GET /api/v1/health` | モジュール・ソース・クラスター同期の稼働サマリー（非機密） |
| システム | `GET /api/v1/stats` | 累計・本日・過去14日間の呼び出し統計 |
| システム | `GET /api/v1/recent` | 全体呼び出し履歴（`module`・`category`・`q` 検索および `cursor` ページネーション対応、訪問者 IP 非保存） |
| ローカル資源 | `GET /api/v1/res/{module}/{source}/{id}` | カタログ検証・`os.Root` 保護付きのローカル配信（`Range`・`ETag` 対応） |
| 画像 | `GET /api/v1/image/random` | ランダム画像（`category`・`source`・`min_size`・`max_size`・`delivery=redirect\|stream\|json`・`count`） |
| 画像 | `GET /api/v1/image/categories` / `sources` | カテゴリ別件数・ソース稼働状況 |
| 音楽 | `GET /api/v1/music/random` | ランダム楽曲（`artist`・`source`・`min_size`・`max_size`・`delivery`・`count`） |
| 音楽 | `GET /api/v1/music/tracks` | カーソルページネーション楽曲検索（`artist`・`source`・`q`・`limit`・`cursor`） |
| 音楽 | `GET /api/v1/music/artists` / `sources` | アーティスト別曲数・ソース稼働状況 |
| 豆知識 | `GET /api/v1/tidbit/random` | ランダム豆知識（`lang`・`category`・`count`） |
| 豆知識 | `GET /api/v1/tidbit/items` | カーソルページネーション検索（`lang`・`category`・`q`・`limit`・`cursor`） |
| 豆知識 | `GET /api/v1/tidbit/languages` / `categories` | 対応言語・カテゴリ別件数 |
| 翻訳 | `POST /api/v1/translate` | 単文 `text` または複数 `texts` の翻訳（`source=auto` 対応） |
| 翻訳 | `GET /api/v1/translate` | クエリ形式のクイック翻訳（`q`・`source`・`target`） |
| 翻訳 | `GET /api/v1/translate/languages` | 対応言語コード一覧 |

> サイズ指定（`min_size` / `max_size`）は大文字・小文字を区別せず、`B`・`byte`/`bytes`、`KB`/`KiB`、`MB`/`MiB`、`GB`/`GiB`、`TB`/`TiB` に対応しています（例：`200kb`、`1.5mb`、`512byte`）。

## カスタムモジュールの追加

1. `modules/<your_module>/` に [`module.Module`](internal/module/module.go) を実装します（`Describe()` で動的 `ParamSpec` 選択肢を返すとプレイグラウンドのセレクト／補完入力に自動反映されます）。
2. [`cmd/hoshi-api/modules.go`](cmd/hoshi-api/modules.go) にモジュールを登録します。
3. `config.yaml` で `modules.<your_module>.enabled: true` を設定すれば有効化されます。

## ライセンス

[MIT License](LICENSE)
