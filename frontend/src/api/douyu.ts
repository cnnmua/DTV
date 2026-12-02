import * as Douyu from "../../bindings/dtv/internal/services/douyuservice";

import { createDanmakuSubscription } from "@/lib/danmakuSubscription";
import {
  mapCategory,
  mapCategoryGroup,
  mapSearchHit,
  mapStreamInfo,
  mapStreamer,
  mapStreamerPage,
} from "./mappers";
import type { Category, CategoryGroup, DanmakuMessage, SearchHit, StreamInfo, Streamer, StreamerPage } from "./types";

/**
 * 斗鱼后端适配层。
 *
 * 职责：Wails 绑定 ↔ `DtvApi` 契约之间的翻译（字段映射见 mappers.ts），
 * 以及把后端弹幕事件转成订阅回调。
 *
 * 之所以不把绑定直接铺到组件里：绑定是生成物（`wails3 generate bindings`
 * 会清空重写），而 `DtvApi` 是稳定契约，两者之间必须有一层隔离。
 */

export { createDanmakuSubscription } from "@/lib/danmakuSubscription";

/** 列表页大小（斗鱼接口会按此截断）。 */
const PAGE_SIZE = 30;

/**
 * Wails 绑定返回的是 Promise 子类（CancellablePromise），
 * 这里统一成普通 Promise，避免上层被迫依赖 runtime 类型。
 */
function toPromise<T>(p: Promise<T>): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    p.then(resolve, reject);
  });
}

export const douyuApi = {
  listCategories(): Promise<CategoryGroup[]> {
    return toPromise(Douyu.FetchCategories()).then((list) => (list ?? []).map(mapCategoryGroup));
  },

  listStreamers(categoryId: string, page = 1): Promise<StreamerPage> {
    return toPromise(Douyu.FetchLiveList(categoryId, page, PAGE_SIZE)).then((page_) =>
      mapStreamerPage(page_, "douyu"),
    );
  },

  /** 三级分区列表（首页"更多分类"入口用）。 */
  listStreamersForCate3(cate3Id: string, page = 1): Promise<StreamerPage> {
    return toPromise(Douyu.FetchLiveListForCate3(cate3Id, page, PAGE_SIZE)).then((page_) =>
      mapStreamerPage(page_, "douyu"),
    );
  },

  /** 某个二级分区下的三级分类。 */
  listSubCategories(cate2Id: string): Promise<Category[]> {
    return toPromise(Douyu.FetchThreeCate(cate2Id)).then((list) => (list ?? []).map(mapCategory));
  },
  search(keyword: string): Promise<SearchHit[]> {
    return toPromise(Douyu.SearchAnchor(keyword)).then((hits) => (hits ?? []).map(mapSearchHit));
  },

  getStreamInfo(roomId: string, line?: string | null): Promise<StreamInfo> {
    return toPromise(Douyu.GetStreamInfo(roomId, line ?? "")).then((info) => {
      if (!info) throw new Error(`房间 ${roomId} 未返回信息`);
      return mapStreamInfo(info, "douyu");
    });
  },

  /** 房间卡片信息（关注列表刷新用，不含取流）。 */
  getRoomInfo(roomId: string): Promise<Streamer> {
    return toPromise(Douyu.FetchRoomInfo(roomId)).then((info) => mapStreamer(info, "douyu"));
  },

  getStreamURL(roomId: string, quality = "", line = ""): Promise<string> {
    return toPromise(Douyu.GetStreamURL(roomId, quality, line));
  },

  subscribeDanmaku(roomId: string, onMessage: (msg: DanmakuMessage) => void): () => void {
    return createDanmakuSubscription(
      roomId,
      (id) => toPromise(Douyu.StartDanmaku(id)),
      (handle) => toPromise(Douyu.StopDanmaku(handle)),
      onMessage,
    );
  },
};
