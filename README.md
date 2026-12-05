<div align="center">
  <img src="images/icon.png" alt="DTV" width="128">
  <h1>DTV</h1>
  <p>基于 Wails v3 的跨平台直播与 CMS 点播桌面客户端，支持斗鱼、虎牙、抖音、bilibili 及 MacCMS 点播</p>
</div>

<p align="center">
  <a href="https://apps.microsoft.com/detail/9mt8kdt169xf?referrer=appbadge&mode=direct">
    <img src="https://get.microsoft.com/images/en-us%20dark.svg" width="200" alt="Download DTV from Microsoft Store">
  </a>
</p>

## 说明

> 安卓版本：[`dtv_mobile`](https://github.com/chen-zeong/dtv_mobile)

1. 本项目基于 Wails v3 开发，体积小，占用率低，实测可以在双核、4GB内存的电脑上流畅运行
2. 平台接口可能有访问频率限制，过于频繁的请求会触发验证码校验，建议合理使用搜索功能
3. 本项目仅供学习编程目的使用，未进行任何逆向工程
4. 直播内容版权归各直播平台及主播所有；CMS 点播内容由用户配置的第三方站点提供，版权归原权利方所有，请自行遵守所在地法律法规

### 支持平台

| 平台       | 直播流 | 弹幕  | 搜索   |
| -------- | --- | --- | ---- |
| 斗鱼       | ✅   | ✅   | ✅    |
| 虎牙       | ✅   | ✅   | ✅    |
| bilibili | ✅   | ✅   | ✅    |
| 抖音       | ✅   | ✅   | 仅房间号 |

### CMS 点播

在左侧 Tab 栏的「订阅」与「斗鱼」之间新增了 **CMS** 入口，通过 MacCMS v10 的 Provide 接口读取影片数据。

- 默认站点：`https://lzzyapi.com/api.php/provide/vod/`
- 可在「站点设置」中改成任意兼容 MacCMS v10 Provide 协议的地址
- 支持 MoonTV/LunaTV 风格的 `api_site` 多站点 JSON 配置：站点切换、全源并行搜索、`source + id` 去重、`cache_time` 缓存与 `custom_category` 自定义分类入口；兼容旧的单站点 `baseURL` 配置
- 如果站点使用自签名证书导致 `x509: certificate signed by unknown authority`：单站点模式勾选「跳过 TLS 证书校验」，或多站点 JSON 中为该站点设置 `"insecure": true`；该选项只作用于显式声明的 CMS 站点，不影响直播接口与图片代理
- 支持分区筛选、影片名搜索、分页加载、详情页、多线路与选集；详情按 ID 获取失败时会用标题搜索兜底，并从简介里提取 m3u8 线路
- 点播使用独立播放器，支持播放/暂停、音量、画中画与快速换集
- **开始 CMS 点播时会自动退出直播后台播放**（关闭播放器与弹幕订阅），避免直播声音继续在后台播放；关闭点播后不会自动续播旧直播，需要重新进入直播间

## 功能

- 📺 平台支持：支持斗鱼、虎牙、bilibili、抖音直播
- 🎬 CMS 点播：支持 MacCMS v10 Provide 站点的分区、搜索、详情选集与多线路播放
- 💬 弹幕显示：实时显示直播间弹幕，只显示聊天弹幕，不显示礼物等其他类型弹幕
- 🧭 后台播放：在平台预览/订阅页继续播放当前直播，切换直播间时无缝换流；进入 CMS 点播时自动退出直播后台
- ⭐ 主播收藏：支持收藏喜欢的主播，支持收藏列表手动拖拽排序
- 🔁 数据同步：支持局域网一键同步或者json文件手动同步，可以与桌面端或者移动端同步数据
- 📋 支持平台：Mac(Intel+Arm)，Windows(Win7需要自行安装Webview2)，Linux(包括Ubuntu和各类发行版)
- 🌓 主题切换：支持明暗主题切换
- 🧹 图片缓存：图片代理返回 `no-store`，并按磁盘预算自动清理旧缓存

## 软件截图



<div align="center">
  <p>日间模式</p>
  <img src="images/iShot_light.webp" alt="win-日间模式" style="width: 100%; max-width: 800px; display: block; margin-left: auto; margin-right: auto;">
</div>

<br>

<div align="center">
  <p>夜间模式</p>
  <img src="images/iShot_dark.webp" alt="mac-夜间模式" style="width: 100%; max-width: 800px; display: block; margin-left: auto; margin-right: auto;">
</div>

<br>

<div align="center">
  <p>日间模式 - 播放器页面</p>
  <img src="images/iShot_light2.webp" alt="日间模式播放器页面" style="width: 100%; max-width: 800px; display: block; margin-left: auto; margin-right: auto;">
</div>

<br>

## 安装方式

可以在 [release](https://github.com/cnnmua/DTV/releases) 目录下载对应系统的安装包, 也可以通过源码编译安装

## 编译

```bash
# 前置：Go 1.26+、Node 20+、pnpm，以及 Wails v3 CLI
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0

# 如果系统还没有 pnpm，可用 corepack 启用
corepack enable pnpm

# 克隆项目
git clone https://github.com/cnnmua/DTV.git
cd DTV

# 安装依赖
cd frontend && pnpm install && cd ..

# 开发调试
wails3 dev

# 打包构建（仓库 Taskfile 会生成绑定、构建前端并产出 bin/dtv.exe）
wails3 task build
wails3 task package

# macOS：arm64 / Intel 两个版本
wails3 task darwin:package ARCH=arm64
wails3 task darwin:create:dmg
wails3 task darwin:package ARCH=amd64
wails3 task darwin:create:dmg

# Windows：先构建 exe，再用 WiX v3 打包 MSI
wails3 task build SIGN_ENABLED=false
wails3 task windows:msi WIX_BIN="C:\path\to\wix314"
```

## Android TV 版（实验性，Android 6.0 / API 23+）

TV 版不是 Wails 桌面端的简单缩放，而是复用同一套 Go 平台逻辑，换成适合电视遥控器的 10-foot UI：

- `internal/tvbridge`：把四平台分区、列表、搜索、取流、弹幕和 CMS 点播封装成本机 JSON/WS API；不依赖 Wails，可交叉编译。
- `tvbind`：gomobile 绑定入口，App 内直接启动 Go 服务（无后台电脑、无二次设备）。
- `tv-web`：独立的 Vite + TypeScript TV 前端，方向键焦点导航、Enter 确认、返回键逐层退出，xgplayer 负责 FLV/HLS 播放。
- `android-tv`：Kotlin WebView 壳，`minSdk 23 / targetSdk 34`，负责把遥控器按键转发给网页、注入 `window.DtvTV`、首次启动释放前端资源。

### 本地调试（不需要 Android）

```bash
cd tv-web
corepack pnpm install
corepack pnpm approve-builds --all --yes   # pnpm 12 需要允许 esbuild 构建脚本
corepack pnpm build
cd ..
go run ./cmd/tvbridge-dev -assets tv-web/dist -port 8787
# 浏览器打开 http://127.0.0.1:8787/
```

### 打包 APK

前置：Go 1.26+、Node 20+、JDK 17、Android SDK Platform 34 / Build Tools、gomobile（含 Android NDK）。

```bash
# 1. 构建 TV 前端
cd tv-web && corepack pnpm install && corepack pnpm approve-builds --all --yes && corepack pnpm build && cd ..

# 2. 生成 Go AAR（Java 包名固定为 com.dtv.tv.tvbind）
go install golang.org/x/mobile/cmd/gomobile@latest
go get -tool golang.org/x/mobile/cmd/gobind   # Go 1.24+ 需要把 gobind 记录为工具依赖
gomobile init
# 把 JDK 的 bin 目录加入 PATH（gomobile 需要 javac），只打 ARM/ARM64 以缩短构建时间
gomobile bind -target=android/arm64,android/arm -androidapi=23 -javapkg com.dtv.tv \
  -o android-tv/app/libs/dtvbridge.aar ./tvbind

# 3. 构建 APK
cd android-tv
./gradlew assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

Gradle 的 `preBuild` 会自动把 `tv-web/dist` 复制到 `app/src/main/assets/tv-web`；没有 AAR 时也能编译壳，但运行时需要在 `app/libs/` 放入 AAR 才能启动 Go 服务。

### TV 版 CMS 多站点配置

TV 端点播兼容 MoonTV/LunaTV 风格的 `api_site` 配置。DTV **不内置任何资源站列表**，只读取你自己提供的 MacCMS v10 Provide 地址。

`cms.json` 位置：桌面端为用户配置目录下的 `DTV/cms.json`；Android 端为 App 私有 `files/DTV/cms.json`。

```json
{
  "cache_time": 7200,
  "activeSite": "my-site",
  "api_site": {
    "my-site": {
      "name": "我的资源站",
      "api": "https://example.com/api.php/provide/vod/",
      "detail": "https://example.com"
    },
    "backup": {
      "name": "备用站",
      "api": "https://backup.example.com/api.php/provide/vod/"
    }
  },
  "custom_category": [
    { "type": "movie", "query": "华语", "name": "华语电影" }
  ]
}
```

- `api` 是 MacCMS Provide 根地址；`detail` 可选，仅用于部分站点的网页详情兜底和图片 Referer。
- `cache_time` 是接口缓存秒数（默认 7200），TV 端对分类、列表、详情和全源搜索都做有界内存缓存。
- `disabled: true` 可临时停用某个站点；重复 API 地址会按第一次出现的 key 自动去重。
- 旧的单站点 `{"baseURL": "..."}` 格式仍然可用；通过电视上的「站点」入口修改地址会切回单站点模式。

也可以直接向本机桥接服务 POST 同样结构（桌面调试时很有用）：

```bash
curl -X POST http://127.0.0.1:8787/api/cms/config \
  -H 'Content-Type: application/json' \
  -d '{"api_site":{"my-site":{"name":"我的资源站","api":"https://example.com/api.php/provide/vod/"}}}'
```

新增接口：

- `GET /api/cms/search?keyword=...&page=1` — 并行搜索所有启用站点，按 `source` + `id` 去重，返回来源名称。
- `GET /api/cms/detail?vodId=...&source=...&title=...` — 优先按 ID 取详情；失败时用标题搜索做精确兜底，并从简介中提取 m3u8 线路。
- `GET /api/cms/config` — 返回当前站点、站点列表、缓存时间和当前 API 地址。

### 已知限制

- Android 6 自带 WebView 过旧，建议先更新 Android System WebView；FLV/HLS 依赖 WebView 的 MSE 能力。
- 弹幕目前是网页层轻量滚动，不是桌面端的 GPU Canvas 弹幕引擎。
- 登录 Cookie 与桌面端不互通；TV 版优先做「点开就能看」的观看体验。
- Go 服务只监听 `127.0.0.1`，不暴露到局域网。

## 参考

- 斗鱼直播流获取参考了 [@wbt5/real-url](https://github.com/wbt5/real-url)  
- 抖音弹幕参考了[@saermart/DouyinLiveWebFetcher](https://github.com/saermart/DouyinLiveWebFetcher)
- 虎牙参考了https://github.com/liuchuancong/pure_live https://github.com/ihmily/DouyinLiveRecorder
- b站弹幕参考了https://github.com/xfgryujk/blivedm
- CMS 点播接口参考了 [MacCMS10](https://github.com/magicblack/maccms10) 的 Provide 协议
- TV 版 CMS 的多站点配置格式、并行搜索与缓存思路参考了 [MoonTechLab/LunaTV](https://github.com/MoonTechLab/LunaTV/) 和 [DaLongZhuaZi/moontv-config](https://github.com/DaLongZhuaZi/moontv-config)；DTV 未复制其代码或源列表。
