/**
 * TV 端轻量弹幕引擎。
 *
 * 参考桌面端 DanmuCanvasEngine 的低配思路：用 Web Animations API 驱动
 * translate3d，让滚动完全跑在合成器线程；限制同屏数量与每秒新增数，复用
 * DOM 节点，避免旧电视 WebView 在高码率画面上被弹幕抢占合成资源而掉帧。
 */

const FONT_SIZE = 30;
const LANE_HEIGHT = 46;
const MAX_LANES = 12;
const MAX_PER_SECOND = 14;
const SCROLL_SPEED = 140; // px/s
const MAX_POOL = 32;

interface Bullet {
  node: HTMLDivElement;
  animation: Animation | null;
  timer: number;
}

export interface DanmakuEngine {
  push(content: string, color?: string): void;
  setEnabled(enabled: boolean): void;
  destroy(): void;
}

export function createDanmakuEngine(layer: HTMLElement): DanmakuEngine {
  const scratch = document.createElement("canvas");
  scratch.width = 1;
  scratch.height = 1;
  const ctx = scratch.getContext("2d");

  const pool: HTMLDivElement[] = [];
  const active: Bullet[] = [];
  let enabled = true;
  let destroyed = false;
  let secondStart = 0;
  let secondCount = 0;

  const measure = (text: string): number => {
    if (!ctx) return Math.max(1, text.length * FONT_SIZE);
    ctx.font = `700 ${FONT_SIZE}px sans-serif`;
    return Math.max(1, Math.ceil(ctx.measureText(text).width));
  };

  const size = (): { width: number; height: number } => ({
    width: Math.max(0, layer.clientWidth),
    height: Math.max(0, layer.clientHeight),
  });

  const acquire = (): HTMLDivElement => {
    const node = pool.pop();
    if (node) return node;
    const created = document.createElement("div");
    created.style.position = "absolute";
    created.style.left = "0";
    created.style.top = "0";
    created.style.whiteSpace = "nowrap";
    created.style.fontWeight = "700";
    created.style.lineHeight = "1.25";
    created.style.pointerEvents = "none";
    created.style.userSelect = "none";
    created.style.willChange = "transform";
    created.style.backfaceVisibility = "hidden";
    created.style.contain = "layout style";
    created.style.textShadow = "0 2px 3px #000";
    layer.appendChild(created);
    return created;
  };

  const retire = (bullet: Bullet): void => {
    const index = active.indexOf(bullet);
    if (index >= 0) active.splice(index, 1);
    if (bullet.animation) {
      bullet.animation.onfinish = null;
      try {
        bullet.animation.cancel();
      } catch {
        /* ignore */
      }
      bullet.animation = null;
    }
    if (bullet.timer) {
      window.clearTimeout(bullet.timer);
      bullet.timer = 0;
    }
    bullet.node.style.visibility = "hidden";
    bullet.node.textContent = "";
    if (!destroyed && pool.length < MAX_POOL) pool.push(bullet.node);
    else bullet.node.remove();
  };

  const clear = (): void => {
    while (active.length > 0) retire(active[active.length - 1]);
  };

  return {
    push(content: string, color?: string): void {
      if (!enabled || destroyed || !content) return;
      const now = performance.now();
      if (now - secondStart >= 1000) {
        secondStart = now;
        secondCount = 0;
      }
      if (secondCount >= MAX_PER_SECOND) return;
      const { width, height } = size();
      if (width <= 0 || height <= 0) return;

      const laneCount = Math.max(1, Math.min(MAX_LANES, Math.floor(height / LANE_HEIGHT)));
      if (active.length >= laneCount) return;

      const laneCounts = new Array<number>(laneCount).fill(0);
      for (const bullet of active) {
        const lane = Number(bullet.node.dataset.lane ?? 0);
        if (lane >= 0 && lane < laneCount) laneCounts[lane] += 1;
      }
      const lane = laneCounts.indexOf(Math.min(...laneCounts));
      const textWidth = measure(content);
      const y = Math.round(lane * LANE_HEIGHT);
      const startX = width;
      const endX = -textWidth - 8;
      const duration = Math.round(((width + textWidth) / SCROLL_SPEED) * 1000);

      const node = acquire();
      node.dataset.lane = String(lane);
      node.style.fontSize = `${FONT_SIZE}px`;
      node.style.color = color || "#fff";
      node.style.visibility = "visible";
      node.textContent = content;

      const bullet: Bullet = { node, animation: null, timer: 0 };
      active.push(bullet);
      secondCount += 1;

      const frames = [
        { transform: `translate3d(${startX}px, ${y}px, 0)` },
        { transform: `translate3d(${endX}px, ${y}px, 0)` },
      ];
      if (typeof node.animate === "function") {
        const animation = node.animate(frames, {
          duration,
          easing: "linear",
          fill: "forwards",
        });
        bullet.animation = animation;
        animation.onfinish = () => {
          if (bullet.animation === animation) retire(bullet);
        };
      } else {
        node.style.transform = frames[0].transform;
        bullet.timer = window.setTimeout(() => retire(bullet), duration);
      }
    },
    setEnabled(next: boolean): void {
      enabled = next;
      if (!enabled) clear();
    },
    destroy(): void {
      if (destroyed) return;
      destroyed = true;
      clear();
      pool.forEach((node) => node.remove());
      pool.length = 0;
    },
  };
}
