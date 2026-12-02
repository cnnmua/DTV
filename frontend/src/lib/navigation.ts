import { useCallback } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import type { LivePlatform } from "@/api";
import { loadJSON, STORAGE_KEYS } from "./storage";

/** URL 里的平台参数 → 合法平台；未知值统一回落到斗鱼。 */
export function parsePlatform(raw: string | null | undefined): LivePlatform {
  switch (raw) {
    case "huya":
    case "douyin":
    case "bilibili":
    case "douyu":
      return raw;
    default:
      return "douyu";
  }
}

/** 直播间的 URL 形状与老项目保持一致（`/player?platform=&roomId=`）。 */
export function playerPath(platform: LivePlatform, roomId: string): string {
  return `/player?platform=${encodeURIComponent(platform)}&roomId=${encodeURIComponent(roomId)}`;
}

/** 平台首页：斗鱼是 `/`，其它平台是 `/<platform>`。 */
export function platformHomePath(platform: LivePlatform): string {
  return platform === "douyu" ? "/" : `/${platform}`;
}

/**
 * 启动时的默认落地页：
 *   - 有订阅分区 → 订阅 Tab；
 *   - 没有订阅 → 斗鱼首页。
 *
 * 只在应用从根路径启动时生效（此时 hash 为空 / `#/`）。用户手动打开
 * `#/huya`、`#/player?...` 这类深链接时不覆盖。必须在 React/HashRouter
 * 挂载之前调用（main.tsx），否则会先闪一下斗鱼首页再跳转。
 */
export function applyStartupLanding(): void {
  if (typeof window === "undefined") return;

  const hash = window.location.hash;
  if (hash && hash !== "#/" && hash !== "#") return;

  let saved: unknown = [];
  try {
    saved = loadJSON<unknown>(STORAGE_KEYS.subscriptions, []);
  } catch {
    return;
  }
  if (!Array.isArray(saved) || saved.length === 0) return;

  // 和 SubscriptionProvider.normalize 的判定保持一致：至少有一条
  // 平台合法、cate2Id 非空的记录，才认为"确实订阅过分区"。
  const hasValid = saved.some((item) => {
    if (!item || typeof item !== "object") return false;
    const record = item as Record<string, unknown>;
    const platform = String(record.platform ?? "").toLowerCase();
    if (!["douyu", "huya", "douyin", "bilibili"].includes(platform)) return false;
    const keyId = String(record.key ?? "").split(":")[1] ?? "";
    const cate2Id = String(record.cate2Id ?? record.douyuId ?? record.cate2Href ?? keyId).trim();
    return Boolean(cate2Id);
  });
  if (!hasValid) return;

  window.history.replaceState(
    null,
    "",
    `${window.location.pathname}${window.location.search}#/subscribe`,
  );
}

/**
 * 打开一个直播间。
 *
 * 关键规则：**当前已经在播放页时用 replace，而不是 push**。
 *
 * 否则在 A 房间的侧边栏点开 B，浏览器会留下 A → B 两条历史记录；从 B
 * 返回时 `navigate(-1)` 会退回 A，A 的 PlayerPage 被重新挂载、播放器重新
 * 拉流，看起来就像"退出 B 之后又自动进回了 A"。
 *
 * 用 replace 顶掉旧房间后：
 *   - 常驻 PlayerPage 只换 props，在内部把直播流与弹幕订阅切到 B，
 *     不会整页重建，也不会留下 A 的播放实例；
 *   - B 的上一页直接是进入 A 之前的那一页（平台列表 / 订阅页），
 *     退出 B 不会再回到 A。
 */
export function useOpenPlayer(): (platform: LivePlatform, roomId: string) => void {
  const navigate = useNavigate();
  const { pathname } = useLocation();

  return useCallback(
    (platform: LivePlatform, roomId: string) => {
      const href = playerPath(platform, roomId);
      if (pathname.startsWith("/player")) navigate(href, { replace: true });
      else navigate(href);
    },
    [navigate, pathname],
  );
}
