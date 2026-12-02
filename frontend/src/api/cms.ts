import * as Cms from "../../bindings/dtv/internal/services/cmsservice";

import type {
  CmsCategory,
  CmsConfig,
  CmsVodDetail,
  CmsVodPage,
} from "./types";

/**
 * Wails 绑定返回 CancellablePromise，统一成普通 Promise，
 * 和 douyu/huya 等适配层保持同样的边界。
 */
function toPromise<T>(p: Promise<T>): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    p.then(resolve, reject);
  });
}

export const cmsApi = {
  getConfig(): Promise<CmsConfig> {
    return toPromise(Cms.GetConfig());
  },

  saveConfig(baseURL: string): Promise<void> {
    return toPromise(Cms.SaveConfig(baseURL));
  },

  resetConfig(): Promise<void> {
    return toPromise(Cms.ResetConfig());
  },

  listCategories(): Promise<CmsCategory[]> {
    return toPromise(Cms.ListCategories()).then((list) => list ?? []);
  },

  listVods(
    typeId: string,
    page: number,
    pageSize: number,
    keyword: string,
  ): Promise<CmsVodPage> {
    return toPromise(Cms.ListVods(typeId, page, pageSize, keyword)).then(
      (result) => ({
        ...result,
        items: result.items ?? [],
      }),
    );
  },

  getDetail(vodId: string): Promise<CmsVodDetail> {
    return toPromise(Cms.GetDetail(vodId)).then((result) => ({
      ...result,
      playSources: (result.playSources ?? []).map((source) => ({
        ...source,
        episodes: source.episodes ?? [],
      })),
    }));
  },
};
