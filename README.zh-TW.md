<div align="center">

<p>
  <img src="internal/web/assets/og-card.png" alt="Hoshi API — 光影、旋律、冷知識與即時翻譯的公開介面" width="100%">
</p>

<h1>Hoshi API</h1>

<p>
  <a href="README.md">English</a> ·
  <strong>繁體中文</strong> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a>
</p>

<p>
  <a href="https://api.oha.li"><img src="https://img.shields.io/badge/線上實例-api.oha.li-2558b8?style=flat-square" alt="線上實例"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/releases"><img src="https://img.shields.io/github/v/release/hoshimoe/hoshi-api?style=flat-square&color=3b6cb7" alt="最新版本"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/hoshimoe/hoshi-api/release.yml?label=Release&style=flat-square&color=b57b1e" alt="發佈流程"></a>
  <img src="https://img.shields.io/badge/Go-Pure--Go%20Static%20Binary-0e8e78?style=flat-square" alt="單一靜態執行檔">
  <img src="https://img.shields.io/badge/Portal-4%20Languages%20%C2%B7%20Light%2FDark-d45b36?style=flat-square" alt="四語雙主題前臺">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-525766?style=flat-square" alt="MIT 授權"></a>
</p>

<p>
  <strong>以 Go 單一靜態執行檔交付的模組化公開 API 平臺。</strong><br>
  整合隨機插畫、無損音樂、多語冷知識與免費零門檻 Google 翻譯反代，內建本地 <code>res</code> 零網路直出、Hub-Edge mTLS 1.3 多節點統計同步與資料驅動公開前臺。
</p>

</div>

---

> **線上實例：** [https://api.oha.li](https://api.oha.li) · **NekoAPI 繼任者：** Hoshi API 以零依賴純 Go 靜態執行檔、嚴格 YAML 設定、本地／混合磁碟直出與內建多節點 mTLS 統計同步，全面取代舊版 NekoAPI。

## 核心特性

- **編譯期模組框架（[`internal/module`](internal/module/module.go)）**：所有 API 透過統一介面平權註冊，無執行期動態腳本或舊式寫入後台；新增模組後前臺目錄與互動工坊自動呈現，並支援由後端即時回傳參數選項與可搜尋自動補全。
- **本地／遠端／混合 `res` 支援（[`internal/media`](internal/media/library.go)）**：統一無網域邏輯相對路徑清單，來源支援 `local`、`remote`、`hybrid`（本地優先、缺檔自動退遠端）。本地檔案經 Go 1.24 `os.Root` 封鎖遍歷與符號連結逃逸，並提供原生 HTTP `Range`／`ETag` 續傳與選配 `X-Accel-Redirect`。
- **免費零門檻翻譯反代（[`modules/translate`](modules/translate/translate.go) + [`internal/outbound`](internal/outbound/pool.go)）**：支援直連、單一本機輪換代理或多代理池（`http`／`https`／`socks5`／`socks5h`）、連線池複用、429/403/CAPTCHA 熔斷自動切換與直連回退、LRU 結果快取、字數／併發／速率防濫用，公開介面零洩漏任何代理設定。
- **單執行檔內建 Hub-Edge mTLS 1.3 同步（[`internal/cluster`](internal/cluster/coordinator.go) + [`internal/pki`](internal/pki/pki.go)）**：請求熱路徑純記憶體增量聚合（零跨機延遲），背景透過 mTLS 1.3 冪等批次同步至 Hub，支援離線磁碟緩衝、跨節點深層歷史檢索與獨立每日統計表（清理歷史不影響今日統計與 14 日趨勢）。
- **資料驅動公開前臺（[`internal/web`](internal/web/web.go)）**：內嵌零框架四語（繁體／簡體／英文／日文）日／夜／跟隨系統介面，完全由 `/api/v1/meta`、`/api/v1/health`、`/api/v1/stats` 與 `/api/v1/recent` 驅動。提供互動工坊即時選項與歌手自動補全、14 日趨勢全區域懸停準星線、支援分頁搜尋與視覺畫廊的全站／個人雙軌調用紀錄、內容雜湊快取版本化與完整 SEO（`/robots.txt`、`/sitemap.xml`、`/site.webmanifest`、Open Graph 與 JSON-LD）。

## 快速開始

### 方式一：下載預編譯靜態執行檔（16 種平臺）

前往 [GitHub Releases](https://github.com/hoshimoe/hoshi-api/releases) 下載對應作業系統與架構之壓縮檔（每次發佈皆包含 `CGO_ENABLED=0` 靜態執行檔、`SHA256SUMS`、`THIRD_PARTY_NOTICES.txt` 與 GitHub 建置溯源證明）：

```sh
# 選用：驗證雜湊與 GitHub 建置溯源證明
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify hoshi-api_*.tar.gz --repo hoshimoe/hoshi-api

# 解壓、複製設定檔並啟動
tar -xzf hoshi-api_*_linux_amd64.tar.gz
cd hoshi-api_*_linux_amd64
cp config.example.yaml config.yaml
./hoshi-api serve -config config.yaml
```

### 方式二：從原始碼建置

```sh
git clone https://github.com/hoshimoe/hoshi-api.git
cd hoshi-api
cp config.example.yaml config.yaml
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o hoshi-api ./cmd/hoshi-api
./hoshi-api serve -config config.yaml
```

亦支援使用 [`hoshi-build`](https://github.com/Hoshivel/hoshi-build) 執行標準靜態建置與測試：

```sh
hoshi test
hoshi build
```

## 多節點 Hub-Edge mTLS 部署

多臺伺服器只需部署同一支靜態執行檔並掛於反向代理／負載均衡後方，即可共用統一的全站統計與調用紀錄，無須跨節點共用 MySQL／MariaDB。

1. **簽發 CA 與節點憑證**（內建 ECDSA P-256 PKI，免手寫 OpenSSL 指令）：

```sh
./hoshi-api pki init-ca -out ./certs
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role hub  -name hub-main -san dns:hub.example.com,ip:127.0.0.1
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role edge -name edge-01
```

2. **Hub 節點**：設定 `cluster.mode: hub`、`cluster.sqlite_path` 與 `cluster.hub.{listen,ca_file,cert_file,key_file}` 並啟動同一支執行檔。
3. **Edge 節點**：設定 `cluster.mode: edge` 與 `cluster.edge.{hub_url,server_name,ca_file,cert_file,key_file,spool_file}`（無需資料庫）。

## 反向代理與舊版 NekoAPI 相容

在 Nginx 後方建議設定 `server.public_url`（如 `https://api.oha.li`）與 `server.trusted_proxies`（`127.0.0.1/32`、`::1/128`）。若由既有 NekoAPI 網域無縫升級，可於 Nginx 保留舊版端點別名：

```nginx
rewrite ^/(img|image)/?$ /api/v1/image/random last;
rewrite ^/music/?$       /api/v1/music/random last;
rewrite ^/tidbit/?$      /api/v1/tidbit/random last;
```

## 清單轉換與本地掃描工具

```sh
# 掃描本地資料夾直接生成統一 v1 清單
./hoshi-api catalog scan -dir /srv/res/image -out ./data/catalog/images.json -exts jpg,jpeg,png,webp,gif

# 由舊版 NekoAPI JSON 轉換為無網域邏輯清單
./hoshi-api catalog convert -kind image -in ./image_neko_data.json -out ./data/catalog/images.json
./hoshi-api catalog convert -kind music -in ./music_neko_data.json -out ./data/catalog/music.json
```

## API v1 端點總覽

| 類別 | Method & Path | 說明 |
|---|---|---|
| 系統 | `GET /healthz` | 輕量負載均衡存活探針 |
| 系統 | `GET /api/v1/meta` | 服務資訊、已啟用模組描述器與即時參數選項清單 |
| 系統 | `GET /api/v1/health` | 模組、來源與叢集同步健康摘要（脫敏） |
| 系統 | `GET /api/v1/stats` | 全域累計、今日統計與 14 日趨勢 |
| 系統 | `GET /api/v1/recent` | 全站近期調用紀錄（支援 `module`、`category`、`q` 搜尋與 `cursor` 游標分頁，不含訪客 IP） |
| 本地資源 | `GET /api/v1/res/{module}/{source}/{id}` | 受白名單與 `os.Root` 保護的本地媒體直出（支援 `Range` 與 `ETag`） |
| 圖像 | `GET /api/v1/image/random` | 隨機圖像（`category`、`source`、`min_size`、`max_size`、`delivery=redirect\|stream\|json`、`count`） |
| 圖像 | `GET /api/v1/image/categories` / `sources` | 分類統計與來源狀態 |
| 音樂 | `GET /api/v1/music/random` | 隨機音樂（`artist`、`source`、`min_size`、`max_size`、`delivery`、`count`） |
| 音樂 | `GET /api/v1/music/tracks` | 游標分頁曲目檢索（`artist`、`source`、`q`、`limit`、`cursor`） |
| 音樂 | `GET /api/v1/music/artists` / `sources` | 歌手統計與來源狀態 |
| 冷知識 | `GET /api/v1/tidbit/random` | 隨機冷知識（`lang`、`category`、`count`） |
| 冷知識 | `GET /api/v1/tidbit/items` | 游標分頁檢索（`lang`、`category`、`q`、`limit`、`cursor`） |
| 冷知識 | `GET /api/v1/tidbit/languages` / `categories` | 語系與分類統計 |
| 翻譯 | `POST /api/v1/translate` | JSON 單段 `text` 或批次 `texts` 翻譯（支援 `source=auto`） |
| 翻譯 | `GET /api/v1/translate` | 快速短句翻譯（`q`、`source`、`target`） |
| 翻譯 | `GET /api/v1/translate/languages` | 常用語言代碼清單 |

> 體積參數（`min_size` / `max_size`）不區分大小寫，支援單位：`B`、`byte`/`bytes`、`KB`/`KiB`、`MB`/`MiB`、`GB`/`GiB`、`TB`/`TiB`（例如 `200kb`、`1.5mb`、`512byte`）。

## 擴充自訂 API 模組

1. 在 `modules/<your_module>/` 實作 [`module.Module`](internal/module/module.go) 介面（於 `Describe()` 回傳即時 `ParamSpec` 選項即可在前臺自動呈現下拉選單或可搜尋自動補全）。
2. 於 [`cmd/hoshi-api/modules.go`](cmd/hoshi-api/modules.go) 註冊該模組。
3. 在 `config.yaml` 的 `modules.<your_module>` 下設定 `enabled: true` 與模組參數即可。

## 授權

[MIT License](LICENSE)
