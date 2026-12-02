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
- 支持分区筛选、影片名搜索、分页加载、详情页、多线路与选集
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

## 参考

- 斗鱼直播流获取参考了 [@wbt5/real-url](https://github.com/wbt5/real-url)  
- 抖音弹幕参考了[@saermart/DouyinLiveWebFetcher](https://github.com/saermart/DouyinLiveWebFetcher)
- 虎牙参考了https://github.com/liuchuancong/pure_live https://github.com/ihmily/DouyinLiveRecorder
- b站弹幕参考了https://github.com/xfgryujk/blivedm
- CMS 点播接口参考了 [MacCMS10](https://github.com/magicblack/maccms10) 的 Provide 协议
