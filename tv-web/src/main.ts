import "./styles.css";
import Player from "xgplayer";
import "xgplayer/dist/index.min.css";
import * as api from "./api";
import type { Platform, StreamInfo, StreamVariant } from "./api";
import { createDanmakuEngine } from "./danmaku";
import { firstFocus, moveFocus } from "./nav";

const app = document.querySelector<HTMLDivElement>("#app")!;
const platforms: Platform[] = ["douyu", "huya", "douyin", "bilibili"];

let disposers: (() => void)[] = [];
let renderToken = 0;
let player: any = null;
let playerMode = false;
let overlay: HTMLElement | null = null;
let categorySelection: Record<string, string> = {};
let currentPlatform: Platform = "douyu";
let videoEventHandler: ((type: string) => void) | null = null;

function setNativeVideoClass(active: boolean): void {
  document.documentElement.classList.toggle("native-video", active);
  document.body.classList.toggle("native-video", active);
}

function nativeVideoAvailable(): boolean {
  return typeof window.DtvTV?.playVideo === "function";
}

function shouldUseNativeVideo(url: string, _format?: string): boolean {
  if (!nativeVideoAvailable() || !url) return false;
  return /^(https?:\/\/|\/)/i.test(url);
}

function installVideoListener(handler: (type: string) => void): void {
  videoEventHandler = handler;
  window.DtvTVVideoListener = (type: string) => {
    if (videoEventHandler === handler) handler(type);
  };
}

function uninstallVideoListener(handler: (type: string) => void): void {
  if (videoEventHandler !== handler) return;
  videoEventHandler = null;
  window.DtvTVVideoListener = undefined;
}

function h<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  className?: string,
  text?: string,
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function focusable<T extends HTMLElement>(node: T): T {
  node.setAttribute("data-focusable", "1");
  node.tabIndex = 0;
  return node;
}

function onDispose(fn: () => void): void {
  disposers.push(fn);
}

// TV WebView 多为软解：默认选码率最低的线路，避免高码率原画严重掉帧。
// 用户仍可用画质 chip 手动切到更高码率。
function variantBitrate(variant: StreamVariant): number {
  const label = variant.label || "";
  const match = label.match(/(\d+(?:\.\d+)?)\s*([kKmM])/);
  if (match) return Number(match[1]) * (match[2].toLowerCase() === "m" ? 1000 : 1);
  if (/标清|流畅|低清|sd/i.test(label)) return 500;
  if (/高清|hd/i.test(label)) return 4000;
  if (/原画|超清|蓝光|source|4k/i.test(label)) return 12000;
  return Number.POSITIVE_INFINITY;
}

function preferredVariant(variants: StreamVariant[]): StreamVariant | undefined {
  if (variants.length === 0) return undefined;
  return variants.reduce((best, item) =>
    variantBitrate(item) < variantBitrate(best) ? item : best,
  );
}

// 播放界面 10 秒无按键后隐藏浮层，露出完整画面；任何按键都会立刻恢复。
function keepPlayerUiAwake(screen: HTMLElement): void {
  let timer: number | null = null;
  const wake = (): void => {
    screen.classList.remove("ui-hidden");
    if (timer !== null) window.clearTimeout(timer);
    timer = window.setTimeout(() => screen.classList.add("ui-hidden"), 10000);
  };
  document.addEventListener("keydown", wake, true);
  onDispose(() => {
    document.removeEventListener("keydown", wake, true);
    if (timer !== null) window.clearTimeout(timer);
  });
  wake();
}

// Element.replaceChildren() is not available on older TV WebViews.
function setChildren(target: Element, ...nodes: (Node | string)[]): void {
  while (target.firstChild) target.removeChild(target.firstChild);
  for (const node of nodes) {
    target.appendChild(typeof node === "string" ? document.createTextNode(node) : node);
  }
}

function disposeView(): void {
  disposers.forEach((fn) => {
    try {
      fn();
    } catch {
      /* ignore cleanup errors */
    }
  });
  disposers = [];
  if (player) {
    try {
      player.destroy();
    } catch {
      /* ignore */
    }
    player = null;
  }
  if (nativeVideoAvailable()) window.DtvTV?.stopVideo?.();
  setNativeVideoClass(false);
  videoEventHandler = null;
  window.DtvTVVideoListener = undefined;
  playerMode = false;
  overlay = null;
}

function navigate(hash: string): void {
  if (location.hash === hash) render();
  else location.hash = hash;
}

function goBack(): void {
  if (overlay) {
    overlay.remove();
    overlay = null;
    firstFocus();
    return;
  }
  if (location.hash && location.hash !== "#/home") {
    navigate("#/home");
    return;
  }
  window.DtvTV?.exit?.();
}

function routeParams(): { name: string; params: URLSearchParams } {
  const raw = location.hash.replace(/^#\/?/, "");
  const [name, query = ""] = raw.split("?");
  return { name: name || "home", params: new URLSearchParams(query) };
}

function render(): void {
  disposeView();
  const { name, params } = routeParams();
  const token = ++renderToken;
  window.DtvTV?.notifyRoute?.(name);

  if (name === "player") {
    renderPlayer(
      (params.get("platform") as Platform) || "douyu",
      params.get("room") || "",
      token,
    );
  } else if (name === "vod") {
    renderVod(params.get("url") || "", params.get("title") || "点播");
  } else if (name === "cms") {
    renderCms(token);
  } else if (name === "cms-detail") {
    renderCmsDetail(
      params.get("id") || "",
      params.get("source") || "",
      params.get("title") || "",
      token,
    );
  } else {
    renderHome((params.get("platform") as Platform) || currentPlatform, token);
  }
}

function topbar(active: string, rightLabel: string, onRight: () => void): HTMLElement {
  const bar = h("header", "topbar");
  const brand = h("div", "brand");
  brand.append(h("span", "brand-mark", "D"), h("span", "", "DTV TV"));
  bar.append(brand);

  const tabs = h("nav", "tabs");
  for (const platform of platforms) {
    const tab = focusable(h("button", "tab", api.PLATFORM_LABEL[platform]));
    tab.dataset.active = String(platform === active);
    tab.onclick = () => {
      currentPlatform = platform;
      navigate(`#/home?platform=${platform}`);
    };
    tabs.append(tab);
  }
  const cms = focusable(h("button", "tab", "点播"));
  cms.dataset.active = String(active === "cms");
  cms.onclick = () => navigate("#/cms");
  tabs.append(cms);
  bar.append(tabs);

  const right = focusable(h("button", "icon-button", rightLabel));
  right.onclick = onRight;
  bar.append(right);
  return bar;
}

function cardBadge(text: string): HTMLElement {
  return h("span", "card-badge", text);
}

function cardCover(raw: string, fallbackTitle: string, badge?: string): HTMLElement {
  const cover = h("div", "card-cover");
  cover.append(h("div", "cover-fallback", fallbackTitle || "暂无封面"));
  if (raw) {
    const img = h("img");
    img.src = api.imageUrl(raw);
    img.referrerPolicy = "no-referrer";
    img.onerror = () => img.remove();
    cover.append(img);
  }
  if (badge) cover.append(cardBadge(badge));
  return cover;
}

function streamerCard(room: api.Streamer, onClick: () => void): HTMLElement {
  const card = focusable(h("button", "card"));
  const cover = cardCover(
    room.cover,
    room.title || room.nickname,
    room.categoryName || api.PLATFORM_LABEL[room.platform],
  );
  const body = h("div", "card-body");
  body.append(h("div", "card-title", room.title || room.nickname));
  const sub = h("div", "card-sub");
  sub.append(h("span", "", room.nickname), h("span", "", api.formatViewers(room.viewers)));
  body.append(sub);
  card.append(cover, body);
  card.onclick = onClick;
  return card;
}

function renderHome(platform: Platform, token: number): void {
  const screen = h("div", "screen");
  screen.append(
    topbar(platform, "搜索", () => showSearch(platform)),
    h("h1", "section-title", `${api.PLATFORM_LABEL[platform]} · 直播`),
  );
  const categoryRow = h("div", "chip-row");
  const grid = h("div", "grid");
  screen.append(categoryRow, grid);
  setChildren(app, screen);

  let page = 1;
  const load = async (): Promise<void> => {
    const [groups, list] = await Promise.all([
      api.categoryGroups(platform),
      api.liveList(platform, categorySelection[platform] || "", page),
    ]);
    if (token !== renderToken) return;
    setChildren(categoryRow);
    const all = focusable(h("button", "chip", "全部"));
    all.dataset.active = String(!categorySelection[platform]);
    all.onclick = () => {
      delete categorySelection[platform];
      page = 1;
      void load();
    };
    categoryRow.append(all);
    for (const group of groups) {
      for (const category of group.categories) {
        const chip = focusable(h("button", "chip", category.name));
        chip.dataset.active = String(categorySelection[platform] === category.id);
        chip.onclick = () => {
          categorySelection[platform] = category.id;
          page = 1;
          void load();
        };
        categoryRow.append(chip);
      }
    }

    setChildren(grid,
      ...list.items.map((room) =>
        streamerCard(room, () =>
          navigate(`#/player?platform=${platform}&room=${encodeURIComponent(room.id)}`),
        ),
      ),
    );
    if (list.items.length === 0) grid.append(h("div", "empty", "没有找到直播间"));
    firstFocus();
  };

  void load().catch((error: unknown) => {
    if (token !== renderToken) return;
    setChildren(grid,h("div", "error-box", errorMessage(error)));
  });
}

function showTextInput(
  title: string,
  initial: string,
  onSubmit: (value: string) => void,
): void {
  const root = h("div", "overlay");
  const panel = h("div", "overlay-panel");
  const input = focusable(h("input", "search-input"));
  input.value = initial;
  const actions = h("div", "row");
  const confirm = focusable(h("button", "chip", "确认"));
  confirm.onclick = () => {
    root.remove();
    overlay = null;
    onSubmit(input.value.trim());
  };
  const cancel = focusable(h("button", "chip", "取消"));
  cancel.onclick = () => {
    root.remove();
    overlay = null;
    firstFocus();
  };
  actions.append(confirm, cancel);
  panel.append(h("div", "section-title", title), input, actions);
  root.append(panel);
  document.body.append(root);
  overlay = root;
  input.focus();
  const keyHandler = (event: KeyboardEvent): void => {
    if (event.key === "Enter" && document.activeElement === input) {
      event.preventDefault();
      confirm.click();
    }
  };
  document.addEventListener("keydown", keyHandler, true);
  onDispose(() => document.removeEventListener("keydown", keyHandler, true));
}

function showSearch(platform: Platform): void {
  const root = h("div", "overlay");
  const panel = h("div", "overlay-panel");
  const input = focusable(h("input", "search-input"));
  input.placeholder = platform === "douyin" ? "输入直播间号" : "输入主播名或房间号";
  input.type = "text";
  const results = h("div", "search-results");
  const hint = h("div", "hint", "输入后按确认搜索，Esc 返回");
  panel.append(input, results, hint);
  root.append(panel);
  document.body.append(root);
  overlay = root;
  input.focus();

  const run = async (): Promise<void> => {
    setChildren(results,h("div", "empty", "搜索中…"));
    try {
      const hits = await api.search(platform, input.value);
      setChildren(results);
      if (hits.length === 0) {
        results.append(h("div", "empty", "没有结果"));
        return;
      }
      for (const hit of hits) {
        const row = focusable(h("button", "search-result"));
        row.append(h("span", "", `${hit.nickname} · ${hit.title || hit.id}`));
        row.onclick = () => {
          root.remove();
          overlay = null;
          navigate(`#/player?platform=${platform}&room=${encodeURIComponent(hit.id)}`);
        };
        results.append(row);
      }
      firstFocus();
    } catch (error) {
      setChildren(results,h("div", "error-box", errorMessage(error)));
    }
  };
  const keyHandler = (event: KeyboardEvent): void => {
    if (event.key === "Enter" && document.activeElement === input) {
      event.preventDefault();
      void run();
    }
  };
  document.addEventListener("keydown", keyHandler, true);
  onDispose(() => document.removeEventListener("keydown", keyHandler, true));
  root.onclick = (event) => {
    if (event.target === root) {
      root.remove();
      overlay = null;
      firstFocus();
    }
  };
}

function showCmsSearch(): void {
  const root = h("div", "overlay");
  const panel = h("div", "overlay-panel");
  const input = focusable(h("input", "search-input"));
  input.placeholder = "影片名（全源搜索）";
  const results = h("div", "search-results");
  const hint = h("div", "hint", "输入后按确认搜索，Esc 返回");
  panel.append(input, results, hint);
  root.append(panel);
  document.body.append(root);
  overlay = root;
  input.focus();

  const run = async (): Promise<void> => {
    setChildren(results, h("div", "empty", "搜索中…"));
    try {
      const page = await api.cmsSearch(input.value, 1);
      setChildren(results);
      if (page.items.length === 0) {
        results.append(h("div", "empty", "没有结果"));
        return;
      }
      for (const vod of page.items) {
        const row = focusable(h("button", "search-result"));
        row.append(
          h("span", "", `${vod.name} · ${vod.sourceName || vod.source || "CMS"}`),
        );
        row.onclick = () => {
          root.remove();
          overlay = null;
          navigate(
            `#/cms-detail?id=${encodeURIComponent(vod.id)}&source=${encodeURIComponent(vod.source || "")}&title=${encodeURIComponent(vod.name)}`,
          );
        };
        results.append(row);
      }
      firstFocus();
    } catch (error) {
      setChildren(results, h("div", "error-box", errorMessage(error)));
    }
  };
  const keyHandler = (event: KeyboardEvent): void => {
    if (event.key === "Enter" && document.activeElement === input) {
      event.preventDefault();
      void run();
    }
  };
  document.addEventListener("keydown", keyHandler, true);
  onDispose(() => document.removeEventListener("keydown", keyHandler, true));
  root.onclick = (event) => {
    if (event.target === root) {
      root.remove();
      overlay = null;
      firstFocus();
    }
  };
}

function renderPlayer(platform: Platform, roomId: string, token: number): void {
  const screen = h("div", "player-screen");
  const stage = h("div", "player-stage");
  const videoHost = h("div");
  videoHost.style.width = "100%";
  videoHost.style.height = "100%";
  const danmakuLayer = h("div", "danmaku-layer");
  const top = h("div", "player-top");
  const title = h("div", "glass player-info", "加载中…");
  const back = focusable(h("button", "glass", "返回"));
  back.onclick = goBack;
  top.append(back, title);
  const loading = h("div", "loading", "正在连接直播…");
  stage.append(videoHost, danmakuLayer, top, loading);

  const bottom = h("div", "player-bottom");
  const status = h("span", "status", "快捷键：空格播放/暂停 · 方向键切换 · 返回键退出");
  bottom.append(status);
  screen.append(stage, bottom);
  setChildren(app, screen);
  playerMode = true;
  keepPlayerUiAwake(screen);

  let info: StreamInfo | null = null;
  let currentVariantId: string | null = null;
  let danmakuVisible = true;
  let danmakuToggle: HTMLButtonElement | null = null;
  const danmakuEngine = createDanmakuEngine(danmakuLayer);
  onDispose(() => danmakuEngine.destroy());
  let watchdog: number | null = null;
  let noticeTimer: number | null = null;
  let lastProgress = -1;
  let stallChecks = 0;
  let qualityChips: HTMLDivElement | null = null;
  let nativeMode = false;
  let nativePaused = false;

  const switchToLowerVariant = (): void => {
    if (!info) return;
    const ordered = [...info.variants].sort(
      (a, b) => variantBitrate(a) - variantBitrate(b),
    );
    const index = ordered.findIndex((variant) => variant.id === currentVariantId);
    const lower = index > 0 ? ordered[index - 1] : undefined;
    if (!lower) return;
    status.textContent = `电视解码能力不足，已自动切换到 ${lower.label}`;
    if (noticeTimer !== null) window.clearTimeout(noticeTimer);
    noticeTimer = window.setTimeout(() => {
      status.textContent = "空格播放/暂停 · 方向键切换 · 返回键退出";
    }, 6000);
    stallChecks = 0;
    lastProgress = -1;
    void playVariant(lower);
  };

  const videoHandler = (type: string): void => {
    if (token !== renderToken || !nativeMode) return;
    switch (type) {
      case "loading":
      case "buffering":
        loading.style.display = "grid";
        loading.className = "loading";
        loading.textContent = "正在缓冲…";
        break;
      case "playing":
        nativePaused = false;
        loading.style.display = "none";
        stallChecks = 0;
        lastProgress = -1;
        break;
      case "error":
        showError("播放失败，请换一个清晰度或线路");
        break;
      case "stalled":
        switchToLowerVariant();
        break;
      default:
        break;
    }
  };
  installVideoListener(videoHandler);
  onDispose(() => {
    if (nativeMode) window.DtvTV?.stopVideo?.();
    setNativeVideoClass(false);
    uninstallVideoListener(videoHandler);
  });

  const syncQualityChips = (): void => {
    qualityChips?.querySelectorAll<HTMLElement>("[data-variant-id]").forEach((node) => {
      node.dataset.active = String(node.dataset.variantId === currentVariantId);
    });
  };

  const showError = (message: string): void => {
    loading.className = "error-box";
    loading.textContent = message;
  };

  const addDanmaku = (content: string, color?: string): void => {
    if (!danmakuVisible) return;
    danmakuEngine.push(content, color);
  };

  const startDanmaku = (): void => {
    try {
      const socket = api.danmakuSocket(platform, roomId);
      onDispose(() => socket.close());
      socket.onmessage = (event: MessageEvent<string>) => {
        try {
          const payload = JSON.parse(event.data) as { message?: api.DanmakuMessage };
          const message = payload.message;
          if (message && message.kind === "chat") addDanmaku(message.content, message.color);
        } catch {
          /* ignore malformed frames */
        }
      };
    } catch {
      /* danmaku is optional */
    }
  };

  const playVariant = async (variant: StreamVariant): Promise<void> => {
    if (token !== renderToken) return;
    currentVariantId = variant.id;
    syncQualityChips();
    loading.style.display = "grid";
    loading.className = "loading";
    loading.textContent = "正在加载视频…";
    if (shouldUseNativeVideo(variant.url, variant.format)) {
      nativeMode = true;
      nativePaused = false;
      setNativeVideoClass(true);
      window.DtvTV?.playVideo?.(variant.url, variant.format, platform);
      return;
    }
    if (nativeMode) {
      window.DtvTV?.stopVideo?.();
      nativeMode = false;
      setNativeVideoClass(false);
    }
    if (player) {
      try {
        player.destroy();
      } catch {
        /* ignore */
      }
      player = null;
    }
    let plugin: unknown = null;
    try {
      if (variant.format === "flv") {
        plugin = (await import("xgplayer-flv")).default;
      } else if (variant.format === "hls") {
        plugin = (await import("xgplayer-hls.js")).default;
      }
    } catch {
      plugin = null;
    }
    if (token !== renderToken) return;
    const options: Record<string, unknown> = {
      el: videoHost,
      url: variant.url,
      isLive: true,
      width: "100%",
      height: "100%",
      autoplay: true,
      controls: false,
      volume: 0.8,
      closeVideoClick: true,
      lang: "zh",
      flv: { retryCount: 8, retryDelay: 1200, maxLatency: 24, targetLatency: 8 },
      hlsOpts: { manifestLoadingMaxRetry: 6, fragLoadingMaxRetry: 8 },
    };
    if (plugin) options.plugins = [plugin];
    try {
      player = new Player(options as never);
      // 高码率线路起播时有几秒解码预热会掉帧，等真正 playing 再撤掉缓冲层。
      player.on("playing", () => {
        if (token === renderToken) {
          loading.style.display = "none";
          stallChecks = 0;
          lastProgress = -1;
        }
      });
      player.on("waiting", () => {
        if (token === renderToken) {
          loading.style.display = "grid";
          loading.textContent = "正在缓冲…";
        }
      });
      player.on("error", () => showError("播放失败，请换一个清晰度或线路"));
    } catch (error) {
      showError(errorMessage(error));
    }
  };

  // 高码率线路在电视 WebView 上可能解码停滞：缓冲继续增长但 currentTime 不动。
  // 检测到停滞或持续高丢帧时自动降一档，避免画面卡死。
  const startWatchdog = (): void => {
    if (watchdog !== null) window.clearInterval(watchdog);
    watchdog = window.setInterval(() => {
      if (token !== renderToken || !playerMode || nativeMode) return;
      const media = player?.media as HTMLVideoElement | null;
      if (!media || !info || media.paused || media.readyState < 2) return;
      const time = media.currentTime;
      if (Math.abs(time - lastProgress) > 0.2) {
        lastProgress = time;
        stallChecks = 0;
      } else {
        stallChecks += 1;
      }
      const quality = media.getVideoPlaybackQuality?.();
      const dropRatio =
        quality && quality.totalVideoFrames > 120
          ? quality.droppedVideoFrames / quality.totalVideoFrames
          : 0;
      if (stallChecks < 3 && dropRatio <= 0.25) return;

      switchToLowerVariant();
    }, 2000);
    onDispose(() => {
      if (watchdog !== null) window.clearInterval(watchdog);
      watchdog = null;
      if (noticeTimer !== null) window.clearTimeout(noticeTimer);
    });
  };

  const renderControls = (): void => {
    if (!info) return;
    const chips = h("div", "row");
    qualityChips = chips;
    const qualityLabel = h("span", "status", "画质");
    chips.append(qualityLabel);
    for (const variant of info.variants) {
      const button = focusable(h("button", "chip", variant.label));
      button.dataset.variantId = variant.id;
      button.dataset.active = String(currentVariantId === variant.id);
      button.onclick = () => void playVariant(variant);
      chips.append(button);
    }
    if (info.lines.length > 1) {
      chips.append(h("span", "status", "线路"));
      for (const line of info.lines) {
        const button = focusable(h("button", "chip", line.label));
        button.onclick = () => {
          void api.streamInfo(platform, roomId).then((next) => {
            if (token !== renderToken) return;
            const variant =
              next.variants.find((v) => v.id === currentVariantId) ?? preferredVariant(next.variants);
            if (variant) void playVariant(variant);
          });
        };
        chips.append(button);
      }
    }
    const toggleDanmaku = focusable(h("button", "chip", "弹幕：开"));
    danmakuToggle = toggleDanmaku;
    toggleDanmaku.onclick = () => {
      danmakuVisible = !danmakuVisible;
      toggleDanmaku.textContent = `弹幕：${danmakuVisible ? "开" : "关"}`;
      danmakuEngine.setEnabled(danmakuVisible);
    };
    chips.append(toggleDanmaku);
    bottom.append(chips);
    firstFocus();
  };

  void api.streamInfo(platform, roomId).then((next) => {
    if (token !== renderToken) return;
    info = next;
    title.textContent = `${next.nickname} · ${next.title}`;
    if (!next.isLive || next.variants.length === 0) {
      showError("房间未开播或暂时无法获取直播流");
      return;
    }
    const preferred = preferredVariant(next.variants);
    currentVariantId = preferred?.id ?? null;
    renderControls();
    if (preferred) void playVariant(preferred);
    startWatchdog();
    startDanmaku();
  }).catch((error: unknown) => {
    if (token === renderToken) showError(errorMessage(error));
  });

  const keyHandler = (event: KeyboardEvent): void => {
    if (!playerMode || overlay) return;
    switch (event.key) {
      case " ":
        event.preventDefault();
        if (nativeMode) {
          nativePaused = !nativePaused;
          if (nativePaused) window.DtvTV?.pauseVideo?.();
          else window.DtvTV?.resumeVideo?.();
        } else if (player?.paused) {
          void player.play();
        } else {
          player?.pause();
        }
        break;
      case "d":
      case "D":
        event.preventDefault();
        danmakuToggle?.click();
        break;
      default:
        break;
    }
  };
  document.addEventListener("keydown", keyHandler);
  onDispose(() => document.removeEventListener("keydown", keyHandler));
}

function renderVod(url: string, title: string): void {
  const screen = h("div", "player-screen");
  const stage = h("div", "player-stage");
  const videoHost = h("div");
  videoHost.style.width = "100%";
  videoHost.style.height = "100%";
  const loading = h("div", "loading", "正在加载视频…");
  const top = h("div", "player-top");
  const back = focusable(h("button", "glass", "返回"));
  back.onclick = goBack;
  top.append(back, h("div", "glass player-info", title));
  stage.append(videoHost, loading, top);
  const bottom = h("div", "player-bottom");
  bottom.append(h("span", "status", "空格播放/暂停 · 返回键退出"));
  screen.append(stage, bottom);
  setChildren(app, screen);
  playerMode = true;
  keepPlayerUiAwake(screen);

  let nativeMode = false;
  let nativePaused = false;
  const videoHandler = (type: string): void => {
    if (!nativeMode) return;
    if (type === "playing") {
      nativePaused = false;
      loading.style.display = "none";
    } else if (type === "loading" || type === "buffering") {
      loading.style.display = "grid";
      loading.className = "loading";
      loading.textContent = "正在缓冲…";
    } else if (type === "error") {
      loading.className = "error-box";
      loading.textContent = "播放失败，请换一个清晰度或线路";
    }
  };
  installVideoListener(videoHandler);
  onDispose(() => {
    if (nativeMode) window.DtvTV?.stopVideo?.();
    setNativeVideoClass(false);
    uninstallVideoListener(videoHandler);
  });

  if (shouldUseNativeVideo(url)) {
    nativeMode = true;
    setNativeVideoClass(true);
    window.DtvTV?.playVideo?.(url, "hls", "vod");
  } else {
    void (async () => {
      let plugin: unknown = null;
      if (/\.m3u8(\?|$)/i.test(url)) {
        try {
          plugin = (await import("xgplayer-hls.js")).default;
        } catch {
          plugin = null;
        }
      }
      const options: Record<string, unknown> = {
        el: videoHost, url, width: "100%", height: "100%",
        autoplay: true, controls: false, volume: 0.8,
      };
      if (plugin) options.plugins = [plugin];
      player = new Player(options as never);
      player.on("playing", () => { loading.style.display = "none"; });
      player.on("error", () => {
        loading.className = "error-box";
        loading.textContent = "播放失败，请换一个清晰度或线路";
      });
    })().catch((error: unknown) => {
      loading.className = "error-box";
      loading.textContent = errorMessage(error);
    });
  }

  const keyHandler = (event: KeyboardEvent): void => {
    if (event.key !== " ") return;
    event.preventDefault();
    if (nativeMode) {
      nativePaused = !nativePaused;
      if (nativePaused) window.DtvTV?.pauseVideo?.();
      else window.DtvTV?.resumeVideo?.();
    } else if (player) {
      if (player.paused) void player.play();
      else player.pause();
    }
  };
  document.addEventListener("keydown", keyHandler);
  onDispose(() => document.removeEventListener("keydown", keyHandler));
}

function renderCms(token: number): void {
  const screen = h("div", "screen");
  screen.append(
    topbar("cms", "站点", () => {
      void api.cmsConfig().then((config) => {
        showTextInput("MacCMS Provide 接口地址（单站点）", config.baseURL, (value) => {
          if (value) void api.saveCmsConfig(value).then(() => render());
        });
      });
    }),
    h("h1", "section-title", "CMS 点播"),
  );
  const categoryRow = h("div", "chip-row");
  const grid = h("div", "grid");
  screen.append(categoryRow, grid);
  const pager = h("div", "pager");
  screen.append(pager);
  setChildren(app, screen);

  let typeId = "";
  let page = 1;
  let keyword = "";
  const load = async (): Promise<void> => {
    const [config, categories, list] = await Promise.all([
      api.cmsConfig(),
      api.cmsCategories(),
      api.cmsList(typeId, page, keyword),
    ]);
    if (token !== renderToken) return;
    setChildren(categoryRow);

    const siteChip = focusable(
      h("button", "chip", `站点：${config.siteName || "默认"}`),
    );
    siteChip.onclick = () => {
      const sites = config.sites.filter((site) => !site.disabled);
      if (sites.length < 2) {
        void api.cmsConfig().then((current) => {
          showTextInput("MacCMS Provide 接口地址", current.baseURL, (value) => {
            if (value) void api.saveCmsConfig(value).then(() => render());
          });
        });
        return;
      }
      const index = sites.findIndex((site) => site.key === config.siteKey);
      const next = sites[(index + 1) % sites.length];
      void api.selectCmsSite(next.key).then(() => render());
    };
    categoryRow.append(siteChip);

    const all = focusable(h("button", "chip", "全部"));
    all.dataset.active = String(!typeId && !keyword);
    all.onclick = () => {
      typeId = "";
      keyword = "";
      page = 1;
      void load();
    };
    categoryRow.append(all);
    for (const category of categories) {
      if (category.parentId !== "0") continue;
      const chip = focusable(h("button", "chip", category.name));
      chip.dataset.active = String(typeId === category.id);
      chip.onclick = () => {
        typeId = category.id;
        keyword = "";
        page = 1;
        void load();
      };
      categoryRow.append(chip);
    }
    const allSourceSearch = focusable(h("button", "chip", "全源搜索"));
    allSourceSearch.onclick = () => showCmsSearch();
    categoryRow.append(allSourceSearch);
    const searchButton = focusable(h("button", "chip", "本站点搜索"));
    searchButton.onclick = () => {
      showTextInput("影片名", keyword, (value) => {
        keyword = value;
        page = 1;
        void load();
      });
    };
    categoryRow.append(searchButton);

    setChildren(grid,
      ...list.items.map((vod) => {
        const card = focusable(h("button", "card"));
        const cover = cardCover(
          vod.pic,
          vod.name,
          vod.sourceName || vod.typeName || "影片",
        );
        const body = h("div", "card-body");
        body.append(h("div", "card-title", vod.name), h("div", "card-sub", vod.remarks || vod.year));
        card.append(cover, body);
        card.onclick = () => navigate(
          `#/cms-detail?id=${encodeURIComponent(vod.id)}&source=${encodeURIComponent(vod.source || "")}&title=${encodeURIComponent(vod.name)}`,
        );
        return card;
      }),
    );
    if (list.items.length === 0) grid.append(h("div", "empty", "没有影片"));

    setChildren(pager);
    const prev = focusable(h("button", "chip", "◀ 上一页"));
    prev.disabled = page <= 1;
    prev.onclick = () => {
      page = Math.max(1, page - 1);
      void load();
    };
    const next = focusable(h("button", "chip", "下一页 ▶"));
    next.disabled = page >= list.pageCount;
    next.onclick = () => {
      page += 1;
      void load();
    };
    pager.append(prev, next);
    firstFocus();
  };
  void load().catch((error: unknown) => {
    if (token === renderToken) setChildren(grid,h("div", "error-box", errorMessage(error)));
  });
}

function renderCmsDetail(
  vodId: string,
  source: string,
  titleHint: string,
  token: number,
): void {
  const screen = h("div", "screen");
  const back = focusable(h("button", "chip", "◀ 返回列表"));
  back.onclick = () => navigate("#/cms");
  const title = h("h1", "section-title", "影片详情");
  const content = h("div", "cms-detail");
  screen.append(topbar("cms", "搜索", () => navigate("#/cms")), back, title, content);
  setChildren(app, screen);

  void api.cmsDetail(vodId, source, titleHint).then((detail) => {
    if (token !== renderToken) return;
    title.textContent = detail.vod.name;
    const poster = h("div", "cms-poster");
    poster.append(cardCover(detail.vod.pic, detail.vod.name));
    const episodes = h("div", "episodes");
    if (detail.content) episodes.append(h("div", "hint", detail.content));
    for (const playSource of detail.playSources) {
      episodes.append(h("h2", "section-title", playSource.name));
      for (const episode of playSource.episodes) {
        const button = focusable(h("button", "chip", episode.name));
        button.onclick = () =>
          navigate(
            `#/vod?url=${encodeURIComponent(episode.url)}&title=${encodeURIComponent(`${detail.vod.name} ${episode.name}`)}`,
          );
        episodes.append(button);
      }
    }
    if (detail.playSources.length === 0) episodes.append(h("div", "empty", "暂无播放线路"));
    content.append(poster, episodes);
    firstFocus();
  }).catch((error: unknown) => {
    if (token === renderToken) content.append(h("div", "error-box", errorMessage(error)));
  });
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

window.addEventListener("keydown", (event: KeyboardEvent) => {
  if (event.key === "Escape" || event.key === "Backspace") {
    event.preventDefault();
    goBack();
    return;
  }
  if (overlay) return;
  if (document.activeElement instanceof HTMLInputElement) return;
  const directions: Record<string, "left" | "right" | "up" | "down"> = {
    ArrowLeft: "left",
    ArrowRight: "right",
    ArrowUp: "up",
    ArrowDown: "down",
  };
  const direction = directions[event.key];
  if (direction) {
    event.preventDefault();
    moveFocus(direction);
  }
});

window.addEventListener("hashchange", render);

void api.loadConfig().then(render);
