import * as Cms from "../../bindings/dtv/internal/services/cmsservice";

import type {
  CmsCategory,
  CmsConfig,
  CmsConfigView,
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

function normalizePage(
  result: Omit<CmsVodPage, "items"> & { items: CmsVodPage["items"] | null },
): CmsVodPage {
  return { ...result, items: result.items ?? [] };
}

export const cmsApi = {
  getConfig(): Promise<CmsConfig> {
    return toPromise(Cms.GetConfig());
  },

  getConfigView(): Promise<CmsConfigView> {
    return toPromise(Cms.GetConfigView()).then((cfg) => ({
      ...cfg,
      sites: cfg.sites ?? [],
      customCategories: cfg.customCategories ?? [],
    }));
  },

  saveConfig(baseURL: string, skipTLS = false): Promise<void> {
    return toPromise(Cms.SaveConfigWithTLS(baseURL, skipTLS));
  },

  saveConfigJSON(raw: string): Promise<void> {
    return toPromise(Cms.SaveConfigJSON(raw));
  },

  selectSite(key: string): Promise<void> {
    return toPromise(Cms.SelectSite(key));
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
      normalizePage,
    );
  },

  searchAll(keyword: string, page: number, pageSize: number): Promise<CmsVodPage> {
    return toPromise(Cms.SearchAll(keyword, page, pageSize)).then(normalizePage);
  },

  getDetail(vodId: string, source?: string, title?: string): Promise<CmsVodDetail> {
    return toPromise(Cms.GetDetailWithSource(vodId, source ?? "", title ?? "")).then(
      (result) => ({
        ...result,
        playSources: (result.playSources ?? []).map((source) => ({
          ...source,
          episodes: source.episodes ?? [],
        })),
      }),
    );
  },
};
