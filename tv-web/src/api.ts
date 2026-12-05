export type Platform = "douyu" | "huya" | "douyin" | "bilibili";

export interface Category {
  id: string;
  name: string;
}

export interface CategoryGroup {
  id: string;
  name: string;
  categories: Category[];
}

export interface Streamer {
  id: string;
  platform: Platform;
  nickname: string;
  title: string;
  cover: string;
  avatar: string;
  viewers: number;
  categoryName: string;
  isLive: boolean;
}

export interface StreamerPage {
  items: Streamer[];
  page: number;
  hasMore: boolean;
  totalPages?: number;
}

export interface StreamVariant {
  id: string;
  label: string;
  url: string;
  format: "flv" | "hls" | string;
  urls?: string[];
}

export interface StreamInfo {
  roomId: string;
  platform: Platform;
  title: string;
  nickname: string;
  avatar: string;
  isLive: boolean;
  variants: StreamVariant[];
  lines: { id: string; label: string }[];
}

export interface SearchHit {
  id: string;
  nickname: string;
  title: string;
  avatar: string;
  isLive: boolean;
}

export interface DanmakuMessage {
  id: string;
  nickname: string;
  content: string;
  level: number;
  color?: string;
  kind: string;
  at: number;
}

export interface CmsCategory {
  id: string;
  parentId: string;
  name: string;
}

export interface CmsVod {
  id: string;
  name: string;
  sub: string;
  pic: string;
  remarks: string;
  year: string;
  typeName: string;
  source?: string;
  sourceName?: string;
}

export interface CmsVodPage {
  items: CmsVod[];
  page: number;
  pageCount: number;
  total: number;
}

export interface CmsDetail {
  vod: CmsVod;
  content: string;
  playSources: { name: string; episodes: { name: string; url: string }[] }[];
}

let imageToken = "";

async function get<T>(path: string): Promise<T> {
  const response = await fetch(path, { cache: "no-store" });
  const data = (await response.json()) as T & { error?: string };
  if (!response.ok) {
    throw new Error(data?.error || `HTTP ${response.status}`);
  }
  return data;
}

export async function loadConfig(): Promise<void> {
  try {
    const config = (await get<{ imageToken?: string }>("/api/config")) || {};
    imageToken = config.imageToken || "";
  } catch {
    imageToken = "";
  }
}

export function imageUrl(raw: string): string {
  if (!raw) return "";
  if (!imageToken) return raw;
  return `/api/image?t=${encodeURIComponent(imageToken)}&url=${encodeURIComponent(raw)}`;
}

export function categoryGroups(platform: Platform): Promise<CategoryGroup[]> {
  return get<CategoryGroup[]>(`/api/categories?platform=${platform}`);
}

export function liveList(
  platform: Platform,
  category: string,
  page = 1,
): Promise<StreamerPage> {
  return get<StreamerPage>(
    `/api/list?platform=${platform}&category=${encodeURIComponent(category)}&page=${page}&limit=24`,
  );
}

export function search(platform: Platform, keyword: string): Promise<SearchHit[]> {
  return get<SearchHit[]>(
    `/api/search?platform=${platform}&keyword=${encodeURIComponent(keyword)}`,
  );
}

export function streamInfo(platform: Platform, roomId: string): Promise<StreamInfo> {
  return get<StreamInfo>(
    `/api/stream?platform=${platform}&roomId=${encodeURIComponent(roomId)}`,
  );
}

export function danmakuSocket(platform: Platform, roomId: string): WebSocket {
  const protocol = location.protocol === "https:" ? "wss:" : "ws:";
  return new WebSocket(
    `${protocol}//${location.host}/api/danmaku?platform=${platform}&roomId=${encodeURIComponent(roomId)}`,
  );
}

export interface CmsConfig {
  baseURL: string;
  siteKey: string;
  siteName: string;
  sites: { key: string; name: string; api: string; detail?: string; disabled?: boolean }[];
  cacheTime: number;
  customCategories?: { name?: string; type: "movie" | "tv"; query: string }[];
}

export function cmsConfig(): Promise<CmsConfig> {
  return get<CmsConfig>("/api/cms/config");
}

function postCmsConfig(body: Record<string, unknown>): Promise<CmsConfig> {
  return fetch("/api/cms/config", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).then(async (response) => {
    const data = (await response.json()) as CmsConfig & { error?: string };
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    return data;
  });
}

export function saveCmsConfig(baseURL: string): Promise<CmsConfig> {
  return postCmsConfig({ baseURL });
}

export function selectCmsSite(key: string): Promise<CmsConfig> {
  return postCmsConfig({ siteKey: key });
}

export function saveCmsSites(config: {
  api_site: Record<string, { name: string; api: string; detail?: string; disabled?: boolean }>;
  cache_time?: number;
  activeSite?: string;
}): Promise<CmsConfig> {
  return postCmsConfig(config);
}

export function cmsCategories(): Promise<CmsCategory[]> {
  return get("/api/cms/categories");
}

export function cmsList(typeId: string, page = 1, keyword = ""): Promise<CmsVodPage> {
  return get<CmsVodPage>(
    `/api/cms/list?typeId=${encodeURIComponent(typeId)}&page=${page}&pageSize=24&keyword=${encodeURIComponent(keyword)}`,
  );
}

export function cmsSearch(keyword: string, page = 1): Promise<CmsVodPage> {
  return get<CmsVodPage>(
    `/api/cms/search?keyword=${encodeURIComponent(keyword)}&page=${page}&pageSize=24`,
  );
}

export function cmsDetail(
  vodId: string,
  source = "",
  title = "",
): Promise<CmsDetail> {
  const query = new URLSearchParams({ vodId });
  if (source) query.set("source", source);
  if (title) query.set("title", title);
  return get<CmsDetail>(`/api/cms/detail?${query.toString()}`);
}

export const PLATFORM_LABEL: Record<Platform, string> = {
  douyu: "斗鱼",
  huya: "虎牙",
  douyin: "抖音",
  bilibili: "B站",
};

export function formatViewers(value: number): string {
  if (value >= 10000) return `${(value / 10000).toFixed(1)}万`;
  return String(value || 0);
}
