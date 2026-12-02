import { lazy, Suspense, useEffect, useState } from "react";
import { useLocation } from "react-router-dom";
import type { LivePlatform } from "@/api";
import { SignalMark } from "@/components/common/SignalMark";
import { cn } from "@/lib/cn";
import { parsePlatform } from "@/lib/navigation";
import { useCmsPlayer } from "@/state/CmsPlayerProvider";
import styles from "./AppShell.module.css";

const PlayerPage = lazy(() =>
  import("@/screens/PlayerPage").then((module) => ({ default: module.PlayerPage })),
);

interface PlayerRoom {
  platform: LivePlatform;
  roomId: string;
}

function roomFromLocation(pathname: string, search: string): PlayerRoom | null {
  if (pathname !== "/player") return null;
  const params = new URLSearchParams(search);
  return {
    platform: parsePlatform(params.get("platform")),
    roomId: params.get("roomId") ?? "",
  };
}

/**
 * 常驻播放器容器。
 *
 * 旧实现把 PlayerPage 挂在 `/player` 路由里：一点平台 Tab 去看预览列表，
 * 路由就卸载播放器，直播声画立刻中断；从 A 房间点 B 房间又要整页重建。
 *
 * 这里让 PlayerPage 在首次进入直播间后一直挂载：
 *   - 在播放页：正常占据内容区；
 *   - 在平台预览 / 订阅页：移到视口外继续播放，不卸载 React 实例，
 *     因此播放器、弹幕订阅、音量与面板状态都保留；
 *   - 换房间：只更新 props，同一个 PlayerPage 内部换流，不整页重建。
 *
 * 例外：开始 CMS 点播时必须真正退出直播后台播放。这里卸载 PlayerPage
 * （连带销毁 xgplayer 实例并退订弹幕），并清掉 lastRoom，避免关掉点播后
 * 又从旧房间自动续播。之后要看直播需要重新从列表进入房间。
 */
export function PlayerStack() {
  const { pathname, search } = useLocation();
  const { playback: cmsPlayback } = useCmsPlayer();
  const routeRoom = roomFromLocation(pathname, search);
  const routePlatform = routeRoom?.platform;
  const routeRoomId = routeRoom?.roomId;
  const [lastRoom, setLastRoom] = useState<PlayerRoom | null>(routeRoom);

  useEffect(() => {
    if (!routePlatform || !routeRoomId) return;
    setLastRoom((prev) =>
      prev?.platform === routePlatform && prev.roomId === routeRoomId
        ? prev
        : { platform: routePlatform, roomId: routeRoomId },
    );
  }, [routePlatform, routeRoomId]);

  // CMS 开始点播：退出直播后台，且不要记住旧房间供之后自动续播。
  useEffect(() => {
    if (cmsPlayback) setLastRoom(null);
  }, [cmsPlayback]);

  // 手动打开 /player 但没带 roomId 时也要显示空状态，而不是偷偷续播旧房间。
  // cmsPlayback 非空时即使路由还停留在 /player，也不再挂载直播播放器。
  const room = routeRoom ?? lastRoom;
  if (cmsPlayback || !room?.roomId) return null;

  return (
    <div
      className={cn(styles.playerLayer, !routeRoom && styles.playerLayerHidden)}
      aria-hidden={!routeRoom}
    >
      <Suspense
        fallback={
          <div className={styles.playerFallback} aria-busy="true">
            <SignalMark size={30} animated />
            <span>正在准备播放器…</span>
          </div>
        }
      >
        <PlayerPage
          platform={room.platform}
          roomId={room.roomId}
          active={Boolean(routeRoom)}
        />
      </Suspense>
    </div>
  );
}
