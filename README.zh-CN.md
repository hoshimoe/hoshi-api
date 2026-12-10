<div align="center">

# Hoshi API

<p>
  <a href="README.md">English</a> ·
  <a href="README.zh-TW.md">繁體中文</a> ·
  <strong>简体中文</strong> ·
  <a href="README.ja.md">日本語</a>
</p>

<p>
  <a href="https://github.com/hoshimoe/hoshi-api/releases"><img src="https://img.shields.io/github/v/release/hoshimoe/hoshi-api?style=flat-square&color=2558b8" alt="Latest Release"></a>
  <a href="https://github.com/hoshimoe/hoshi-api/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/hoshimoe/hoshi-api/release.yml?label=Release&style=flat-square&color=b57b1e" alt="Release Workflow"></a>
  <img src="https://img.shields.io/badge/Go-Pure--Go%20Static%20Binary-0e8e78?style=flat-square" alt="Single Static Binary">
  <img src="https://img.shields.io/badge/Portal-4%20Languages%20%C2%B7%20Light%2FDark-d45b36?style=flat-square" alt="4 Languages Portal">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-525766?style=flat-square" alt="MIT License"></a>
</p>

<p>
  <strong>以 Go 单一静态可执行文件交付的模块化公开 API 平台。</strong><br>
  整合随机插画、无损音乐、多语冷知识与免费零门槛 Google 翻译反代，内置本地 <code>res</code> 零网络直出、Hub-Edge mTLS 多节点统计同步与数据驱动公开前台。
</p>

</div>

---

## 核心特性

- **编译期模块框架（[`internal/module`](internal/module/module.go)）**：所有 API 通过统一接口平权注册，无运行期动态脚本或旧式写入后台；新增模块后前台目录与交互工坊自动呈现，并支持由后端实时返回参数选项与可搜索自动补全。
- **本地 `res` 支持（[`internal/media`](internal/media/library.go)）**：统一无域名逻辑相对路径清单，来源支持 `local`、`remote`、`hybrid`（本地优先、缺文件自动回退远端）。本地文件经 Go 1.24 `os.Root` 封锁路径遍历与符号链接逃逸，提供原生 HTTP `Range`／`ETag` 续传与可选 `X-Accel-Redirect`。
- **免费零门槛翻译反代（[`modules/translate`](modules/translate/translate.go) + [`internal/outbound`](internal/outbound/pool.go)）**：支持单一本机轮换代理或多代理池（`http`／`https`／`socks5`／`socks5h`）、连接池复用、429/403/CAPTCHA 熔断自动切换与直连回退、LRU 结果缓存、字数／并发／速率防滥用，公开接口零泄露任何代理配置。
- **单可执行文件内置 Hub-Edge mTLS 1.3 同步（[`internal/cluster`](internal/cluster/coordinator.go) + [`internal/pki`](internal/pki/pki.go)）**：请求热路径纯内存增量聚合（零跨机延迟），后台通过 mTLS 1.3 幂等批次同步至 Hub，支持离线缓冲、跨节点深层历史检索与独立每日统计表（清理历史不影响今日统计与 14 日趋势）。
- **数据驱动公开前台（[`internal/web`](internal/web/web.go)）**：内嵌零框架四语（繁体／简体／英文／日文）双主题界面，完全由 `/api/v1/meta`、`/api/v1/health`、`/api/v1/stats` 与 `/api/v1/recent` 驱动。提供交互工坊实时选项与歌手自动补全、14 日趋势全区域悬停准星线、支持分页搜索与视觉画廊的全站／个人双轨调用记录，并内置 SEO 支持（`/robots.txt`、`/sitemap.xml`、`/site.webmanifest`、Open Graph 与 JSON-LD）。

## 快速开始

### 方式一：下载预编译静态可执行文件

前往 [GitHub Releases](https://github.com/hoshimoe/hoshi-api/releases) 下载对应平台压缩包，解压后复制配置文件即可启动：

```sh
cp config.example.yaml config.yaml
./hoshi-api serve -config config.yaml
```

### 方式二：从源码构建

```sh
git clone https://github.com/hoshimoe/hoshi-api.git
cd hoshi-api
cp config.example.yaml config.yaml
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o hoshi-api ./cmd/hoshi-api
./hoshi-api serve -config config.yaml
```

亦支持使用 [`hoshi-build`](https://github.com/Hoshivel/hoshi-build) 执行标准静态构建与测试：

```sh
hoshi test
hoshi build
```

## 多节点 Hub-Edge mTLS 部署

多台服务器只需部署同一份静态可执行文件并挂在负载均衡后方，即可共享统一的全站统计与调用记录。

1. **签发 CA 与节点证书**（内置 ECDSA P-256 PKI，免手写 OpenSSL 命令）：

```sh
./hoshi-api pki init-ca -out ./certs
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role hub  -name hub-main   -san dns:hub.example.com,ip:10.0.0.1
./hoshi-api pki issue -ca-dir ./certs -out ./certs -role edge -name edge-hk-01
```

2. **Hub 节点**：配置 `cluster.mode: hub`、`cluster.hub.{listen,ca_file,cert_file,key_file}` 并启动同一可执行文件。
3. **Edge 节点**：配置 `cluster.mode: edge`、`cluster.edge.{hub_url,server_name,ca_file,cert_file,key_file,spool_file}`（无需数据库），将多个节点挂在负载均衡后方即可。

## 清单转换与本地扫描工具

```sh
# 扫描本地文件夹直接生成统一 v1 清单
./hoshi-api catalog scan -dir /srv/res/image -out ./data/catalog/images.json -exts jpg,jpeg,png,webp,gif

# 由旧版 NekoApi JSON 转换为无域名逻辑清单
./hoshi-api catalog convert -kind image -in ./image_neko_data.json -out ./data/catalog/images.json
./hoshi-api catalog convert -kind music -in ./music_neko_data.json -out ./data/catalog/music.json
```

## API v1 端点总览

| 类别 | Method & Path | 说明 |
|---|---|---|
| 系统 | `GET /healthz` | 轻量负载均衡存活探针 |
| 系统 | `GET /api/v1/meta` | 服务信息、已启用模块描述器与实时参数选项清单 |
| 系统 | `GET /api/v1/health` | 模块、来源与集群同步健康摘要（脱敏） |
| 系统 | `GET /api/v1/stats` | 全局累计、今日统计与 14 日趋势 |
| 系统 | `GET /api/v1/recent` | 全站近期调用记录（支持 `module`、`category`、`q` 搜索与 `cursor` 游标分页，不含访客 IP） |
| 本地资源 | `GET /api/v1/res/{module}/{source}/{id}` | 受白名单与 `os.Root` 保护的本地媒体直出（支持 `Range` 与 `ETag`） |
| 图像 | `GET /api/v1/image/random` | 随机图像（`category`、`source`、`min_size`、`max_size`、`delivery=redirect\|stream\|json`、`count`） |
| 图像 | `GET /api/v1/image/categories` / `sources` | 分类统计与来源状态 |
| 音乐 | `GET /api/v1/music/random` | 随机音乐（`artist`、`source`、`min_size`、`max_size`、`delivery`、`count`） |
| 音乐 | `GET /api/v1/music/tracks` | 游标分页曲目检索（`artist`、`source`、`q`、`limit`、`cursor`） |
| 音乐 | `GET /api/v1/music/artists` / `sources` | 歌手统计与来源状态 |
| 冷知识 | `GET /api/v1/tidbit/random` | 随机冷知识（`lang`、`category`、`count`） |
| 冷知识 | `GET /api/v1/tidbit/items` | 游标分页检索（`lang`、`category`、`q`、`limit`、`cursor`） |
| 冷知识 | `GET /api/v1/tidbit/languages` / `categories` | 语系与分类统计 |
| 翻译 | `POST /api/v1/translate` | JSON 单段 `text` 或批量 `texts` 翻译（支持 `source=auto`） |
| 翻译 | `GET /api/v1/translate` | 快速短句翻译（`q`、`source`、`target`） |
| 翻译 | `GET /api/v1/translate/languages` | 常用语言代码清单 |

> 体积参数（`min_size` / `max_size`）不区分大小写，支持单位：`B`、`byte`/`bytes`、`KB`/`KiB`、`MB`/`MiB`、`GB`/`GiB`、`TB`/`TiB`（例如 `200kb`、`1.5mb`、`512byte`）。

## 扩展自定义 API 模块

1. 在 `modules/<your_module>/` 实现 [`module.Module`](internal/module/module.go) 接口（在 `Describe()` 返回实时 `ParamSpec` 选项即可在前台自动渲染下拉菜单或可搜索自动补全）。
2. 在 [`cmd/hoshi-api/modules.go`](cmd/hoshi-api/modules.go) 注册该模块。
3. 在 `config.yaml` 的 `modules.<your_module>` 下配置 `enabled: true` 与模块参数即可。

## 许可协议

[MIT License](LICENSE)
