import { ChevronLeft, X } from "lucide-react";
import { useRef } from "react";
import type { PlayerSource } from "@/features/player/useXgPlayer";
import { useXgPlayer } from "@/features/player/useXgPlayer";
import { cn } from "@/lib/cn";
import { useCmsPlayer } from "@/state/CmsPlayerProvider";
import styles from "./CmsPlayerOverlay.module.css";

/** 根据 URL 后缀判断点播格式；未知后缀按 mp4 交给浏览器原生解码。 */
function detectFormat(url: string): PlayerSource["format"] {
  const lower = url.split("?")[0].toLowerCase();
  if (lower.endsWith(".m3u8")) return "hls";
  if (lower.endsWith(".flv")) return "flv";
  return "mp4";
}

/** 控制条上的 mm:ss / h:mm:ss 时间显示。 */
function formatTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "00:00";
  const total = Math.floor(seconds);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const pad = (value: number) => String(value).padStart(2, "0");
  return hours > 0 ? `${hours}:${pad(minutes)}:${pad(secs)}` : `${pad(minutes)}:${pad(secs)}`;
}

/**
 * CMS 点播播放器覆盖层。
 *
 * 独立于直播 PlayerPage：不接弹幕、不碰流中继，只用 useXgPlayer 播一个
 * 确定的 URL。选集/换线路时改 nonce 强制重建实例，避免 MSE 残留。
 */
export function CmsPlayerOverlay() {
  const { playback, switchTo, close } = useCmsPlayer();
  const hostRef = useRef<HTMLDivElement>(null);

  const episode = playback
    ? playback.detail.playSources[playback.sourceIndex]?.episodes[playback.episodeIndex]
    : undefined;

  // useXgPlayer 按 url/format/nonce 这些原始值做重建判断，因此这里直接构造
  // 即可，不需要 memo（React Compiler 也更容易优化）。
  const source: PlayerSource | null = episode?.url
    ? {
        url: episode.url,
        format: detectFormat(episode.url),
        // 换集/换线路时索引变化也会重建实例，避免 MSE 残留。
        nonce: (playback?.sourceIndex ?? 0) * 10000 + (playback?.episodeIndex ?? 0) + 1,
      }
    : null;

  // hook 必须在条件返回之前调用（Hooks 规则）
  const player = useXgPlayer(hostRef, source, false);

  if (!playback || !episode) return null;

  const { detail, sourceIndex, episodeIndex } = playback;
  const sources = detail.playSources;

  return (
    <div className={styles.overlay} role="dialog" aria-modal="true" aria-label="点播播放器">
      <div className={styles.topBar}>
        <button
          type="button"
          className={styles.iconBtn}
          onClick={close}
          aria-label="关闭播放器"
        >
          <ChevronLeft size={20} strokeWidth={2.2} />
        </button>
        <div className={styles.titleArea}>
          <span className={styles.title}>{detail.vod.name}</span>
          <span className={styles.episodeName}>
            {sources[sourceIndex]?.name} · {episode.name}
          </span>
        </div>
        <button
          type="button"
          className={styles.iconBtn}
          onClick={close}
          aria-label="关闭"
        >
          <X size={18} strokeWidth={2.2} />
        </button>
      </div>

      <div className={styles.stageWrap}>
        <div className={styles.stage} ref={hostRef} />
        {(player.state === "loading" || player.state === "buffering") && (
          <div className={styles.centerHint}>正在加载…</div>
        )}
        {player.state === "error" && (
          <div className={styles.centerHint}>
            <span>播放失败：{player.error ?? "未知错误"}</span>
            <button type="button" onClick={close}>返回</button>
          </div>
        )}
      </div>

      {player.duration > 0 && (
        <div className={styles.progressBar}>
          <span className={styles.timeLabel}>{formatTime(player.currentTime)}</span>
          <input
            type="range"
            className={styles.progressRange}
            min={0}
            max={player.duration}
            step={0.1}
            value={Math.min(player.currentTime, player.duration)}
            onChange={(event) => player.seek(Number(event.target.value))}
            aria-label="播放进度"
          />
          <span className={styles.timeLabel}>{formatTime(player.duration)}</span>
        </div>
      )}

      <div className={styles.controls}>
        <button type="button" className={styles.playBtn} onClick={player.togglePlay}>
          {player.state === "playing" ? "暂停" : "播放"}
        </button>
        <div className={styles.volume}>
          <button
            type="button"
            onClick={player.toggleMute}
            aria-label={player.volume > 0 ? "静音" : "取消静音"}
          >
            {player.volume > 0 ? "🔊" : "🔇"}
          </button>
          <input
            type="range"
            min={0}
            max={1}
            step={0.05}
            value={player.volume}
            onChange={(event) => player.setVolume(Number(event.target.value))}
            aria-label="音量"
          />
        </div>
        {player.pipSupported && (
          <button type="button" className={styles.pipBtn} onClick={player.togglePip}>
            {player.pipActive ? "退出小窗" : "画中画"}
          </button>
        )}
      </div>

      <div className={styles.episodePanel}>
        {sources.map((source, sIndex) => (
          <div key={`${source.name}-${sIndex}`} className={styles.sourceBlock}>
            <h3 className={styles.sourceTitle}>{source.name}</h3>
            <div className={styles.episodeGrid}>
              {source.episodes.map((ep, eIndex) => (
                <button
                  key={`${ep.name}-${eIndex}`}
                  type="button"
                  className={cn(
                    styles.episodeChip,
                    sIndex === sourceIndex && eIndex === episodeIndex && styles.episodeChipActive,
                  )}
                  onClick={() => switchTo(sIndex, eIndex)}
                >
                  {ep.name}
                </button>
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
