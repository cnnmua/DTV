import { Events } from "@wailsio/runtime";
import type { DanmakuMessage } from "@/api/types";

/** 后端全局弹幕事件名（与 Go 侧 common.EventDanmakuMessage 一致）。 */
const DANMAKU_EVENT = "danmaku-message";

/** 后端弹幕事件的 payload（与 Go 侧 common.DanmakuEvent 一一对应）。 */
interface DanmakuEventPayload {
  roomId: string;
  platform: string;
  message: DanmakuMessage;
}

/**
 * 四个平台共用的弹幕订阅实现。
 *
 * 后端同一时刻只监听一个房间，且每次 start 都会返回一个 generation 句柄：
 *   1. 调用平台 StartDanmaku(roomId)，拿到本次会话句柄
 *   2. 订阅全局事件，按 payload.roomId 过滤，丢弃上一个房间的残留弹幕
 *   3. 取消订阅时等 start 落地后再用句柄 StopDanmaku(handle)
 *
 * 关键：**start 完成前禁止 stop**。Wails 的绑定调用是并发的，如果 stop 先于
 * start 被 Go 侧处理，旧连接会成为没人能停掉的泄漏会话。句柄同时保证迟到的
 * stop 只会命中它自己那一次 start，不会误杀后接手的新房间。
 */
export function createDanmakuSubscription(
  roomId: string,
  start: (roomId: string) => Promise<string>,
  stop: (handle: string) => Promise<void>,
  onMessage: (msg: DanmakuMessage) => void,
): () => void {
  let stopped = false;
  let handle: string | null = null;
  let stopSent = false;

  const sendStop = () => {
    if (stopSent || !handle) return;
    stopSent = true;
    void stop(handle).catch((err: unknown) => {
      console.error("[danmaku] 停止监听失败", err);
    });
  };

  const started = start(roomId)
    .then((nextHandle) => {
      if (!nextHandle) return;
      handle = nextHandle;
      // start 期间已经收到取消：立刻按句柄补发 stop，只发一次
      if (stopped) sendStop();
    })
    .catch((err: unknown) => {
      console.error("[danmaku] 启动监听失败", err);
    });

  const off = Events.On(DANMAKU_EVENT, (ev: { data: DanmakuEventPayload }) => {
    if (stopped) return;
    const payload = ev?.data;
    // 房间切换的瞬间可能收到上一个房间的残留消息，必须过滤
    if (!payload || payload.roomId !== roomId) return;
    onMessage(payload.message);
  });

  return () => {
    if (stopped) return;
    stopped = true;
    off();
    // 无论 start 已经完成还是仍在进行，都在它 resolve 之后才发 stop
    void started.then(sendStop);
  };
}
