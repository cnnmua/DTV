import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import type { CmsPlayback } from "@/api/types";

/**
 * CMS 点播播放器状态。
 *
 * CMS 点播用独立的覆盖层播放，不和直播共用播放器实例。
 * 但两者不能并存：一旦 playback 非空，PlayerStack 会卸载直播 PlayerPage，
 * 让后台直播（视频流 + 弹幕订阅）真正退出，避免点播时仍有直播声音。
 */
interface CmsPlayerContextValue {
  playback: CmsPlayback | null;
  play: (playback: CmsPlayback) => void;
  /** 在当前影片里换集/换线路 */
  switchTo: (sourceIndex: number, episodeIndex: number) => void;
  close: () => void;
}

const CmsPlayerContext = createContext<CmsPlayerContextValue | null>(null);

export function CmsPlayerProvider({ children }: { children: ReactNode }) {
  const [playback, setPlayback] = useState<CmsPlayback | null>(null);

  const play = useCallback((next: CmsPlayback) => setPlayback(next), []);

  const switchTo = useCallback((sourceIndex: number, episodeIndex: number) => {
    setPlayback((prev) => {
      if (!prev) return prev;
      const source = prev.detail.playSources[sourceIndex];
      if (!source || !source.episodes[episodeIndex]) return prev;
      return { ...prev, sourceIndex, episodeIndex };
    });
  }, []);

  const close = useCallback(() => setPlayback(null), []);

  const value = useMemo<CmsPlayerContextValue>(
    () => ({ playback, play, switchTo, close }),
    [playback, play, switchTo, close],
  );

  return <CmsPlayerContext.Provider value={value}>{children}</CmsPlayerContext.Provider>;
}

export function useCmsPlayer(): CmsPlayerContextValue {
  const ctx = useContext(CmsPlayerContext);
  if (!ctx) throw new Error("useCmsPlayer 必须在 CmsPlayerProvider 内使用");
  return ctx;
}
