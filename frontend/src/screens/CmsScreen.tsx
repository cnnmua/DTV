import { AlertCircle, RotateCw, Search, Settings2, X } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { cmsApi } from "@/api/cms";
import type {
  CmsCategory,
  CmsConfigView,
  CmsVod,
  CmsVodDetail,
} from "@/api/types";
import { SmoothImage } from "@/components/common/SmoothImage";
import { Spinner } from "@/components/ui/Spinner";
import { cn } from "@/lib/cn";
import { useCmsPlayer } from "@/state/CmsPlayerProvider";
import styles from "./CmsScreen.module.css";

const PAGE_SIZE = 30;

/** 分区树 → 带"全部"的扁平列表。一级分区保留为分组头。 */
interface CategoryGroupView {
  header: CmsCategory | null;
  items: CmsCategory[];
}

function buildGroups(categories: CmsCategory[]): CategoryGroupView[] {
  const roots = categories.filter((c) => c.parentId === "0" || c.parentId === "");
  const children = categories.filter((c) => c.parentId !== "0" && c.parentId !== "");
  if (roots.length === 0) {
    return [{ header: null, items: categories }];
  }
  const groups: CategoryGroupView[] = [{ header: null, items: [] }]; // "全部"
  for (const root of roots) {
    const kids = children.filter((c) => c.parentId === root.id);
    groups.push({ header: root, items: kids });
  }
  return groups;
}

/**
 * CMS 点播首页。
 *
 * 布局沿用直播首页：分区栏 + 卡片墙 + 无限滚动；数据来自 Go 侧代理的
 * MacCMS Provide 接口，和用户是否登录直播平台无关。
 */
const DEFAULT_JSON_CONFIG = `{
  "cache_time": 7200,
  "activeSite": "",
  "api_site": {
    "my-site": {
      "name": "我的资源站",
      "api": "https://example.com/api.php/provide/vod/",
      "detail": "https://example.com",
      "insecure": false
    }
  },
  "custom_category": [
    { "type": "movie", "query": "华语", "name": "华语电影" }
  ]
}`;

export function CmsScreen() {
  const [config, setConfig] = useState<CmsConfigView | null>(null);
  const [configDraft, setConfigDraft] = useState("");
  const [configMode, setConfigMode] = useState<"url" | "json">("url");
  const [skipTLS, setSkipTLS] = useState(false);
  const [configOpen, setConfigOpen] = useState(false);
  const [configError, setConfigError] = useState<string | null>(null);
  const [configSaving, setConfigSaving] = useState(false);
  const [siteSwitching, setSiteSwitching] = useState(false);
  const [sitesExpanded, setSitesExpanded] = useState(false);

  const [categories, setCategories] = useState<CmsCategory[]>([]);
  const [activeTypeId, setActiveTypeId] = useState("0");
  const [keyword, setKeyword] = useState("");
  const [searchInput, setSearchInput] = useState("");
  const [items, setItems] = useState<CmsVod[]>([]);
  const [page, setPage] = useState(1);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [detail, setDetail] = useState<CmsVodDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  const { play } = useCmsPlayer();
  const listRef = useRef<HTMLDivElement>(null);
  const loadingRef = useRef(false);
  const requestSeq = useRef(0);

  /* ------------------------------------------------------------ 站点配置 */
  useEffect(() => {
    let cancelled = false;
    cmsApi
      .getConfigView()
      .then((cfg) => {
        if (cancelled) return;
        setConfig(cfg);
        setConfigDraft(cfg.baseURL);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(String(err));
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const applyConfig = useCallback(async (cfg: CmsConfigView) => {
    setConfig(cfg);
    setConfigDraft(cfg.baseURL);
    setSkipTLS(cfg.sites.find((site) => site.key === cfg.siteKey)?.insecure ?? false);
    setSitesExpanded(false);
    setActiveTypeId("0");
    setKeyword("");
    setSearchInput("");
    setReloadKey((k) => k + 1);
  }, []);

  const saveConfig = useCallback(async () => {
    setConfigSaving(true);
    setConfigError(null);
    try {
      const raw = configDraft.trim();
      if (configMode === "json") {
        await cmsApi.saveConfigJSON(raw);
      } else {
        await cmsApi.saveConfig(raw, skipTLS);
      }
      await applyConfig(await cmsApi.getConfigView());
      setConfigOpen(false);
    } catch (err: unknown) {
      setConfigError(err instanceof Error ? err.message : String(err));
    } finally {
      setConfigSaving(false);
    }
  }, [configDraft, configMode, skipTLS, applyConfig]);

  const switchSite = useCallback(
    async (key: string) => {
      if (siteSwitching || key === config?.siteKey) return;
      setSiteSwitching(true);
      try {
        await cmsApi.selectSite(key);
        await applyConfig(await cmsApi.getConfigView());
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setSiteSwitching(false);
      }
    },
    [siteSwitching, config?.siteKey, applyConfig],
  );

  /* ------------------------------------------------------------ 分区树 */
  useEffect(() => {
    let cancelled = false;
    cmsApi
      .listCategories()
      .then((list) => {
        if (!cancelled) setCategories(list);
      })
      .catch(() => {
        if (!cancelled) setCategories([]);
      });
    return () => {
      cancelled = true;
    };
  }, [reloadKey, config?.siteKey]);

  /* ------------------------------------------------------------ 列表数据 */
  const loadPage = useCallback(
    async (targetPage: number, append: boolean) => {
      if (loadingRef.current) return;
      loadingRef.current = true;
      const seq = ++requestSeq.current;
      if (append) setLoadingMore(true);
      else setLoading(true);
      setError(null);
      try {
        // 搜索走全源并行聚合；分类浏览仍使用当前站点。
        const result = keyword
          ? await cmsApi.searchAll(keyword, targetPage, PAGE_SIZE)
          : await cmsApi.listVods(activeTypeId, targetPage, PAGE_SIZE, "");
        if (seq !== requestSeq.current) return;
        setItems((prev) =>
          append ? [...prev, ...result.items] : result.items,
        );
        setPage(result.page);
        setHasMore(result.page < result.pageCount && result.items.length > 0);
        if (!append && listRef.current) listRef.current.scrollTop = 0;
      } catch (err: unknown) {
        if (seq === requestSeq.current) {
          setError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (seq === requestSeq.current) {
          setLoading(false);
          setLoadingMore(false);
          loadingRef.current = false;
        }
      }
    },
    [activeTypeId, keyword],
  );

  useEffect(() => {
    void loadPage(1, false);
  }, [loadPage, reloadKey]);

  const onScroll = useCallback(() => {
    const el = listRef.current;
    if (!el || !hasMore || loadingRef.current) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 300) {
      void loadPage(page + 1, true);
    }
  }, [hasMore, page, loadPage]);

  /* ------------------------------------------------------------ 搜索 */
  const submitSearch = useCallback(() => {
    setKeyword(searchInput.trim());
  }, [searchInput]);

  /* ------------------------------------------------------------ 详情 */
  const openDetail = useCallback(async (vod: CmsVod) => {
    setDetailLoading(true);
    setDetailError(null);
    setDetail(null);
    try {
      const next = await cmsApi.getDetail(vod.id, vod.source, vod.name);
      setDetail(next);
    } catch (err: unknown) {
      setDetailError(err instanceof Error ? err.message : String(err));
    } finally {
      setDetailLoading(false);
    }
  }, []);

  const startPlayback = useCallback(
    (sourceIndex: number, episodeIndex: number) => {
      if (!detail) return;
      const source = detail.playSources[sourceIndex];
      if (!source?.episodes[episodeIndex]) return;
      setDetail(null);
      play({ detail, sourceIndex, episodeIndex });
    },
    [detail, play],
  );

  const groups = useMemo(() => buildGroups(categories), [categories]);

  // 站点多时只展示前 3 个，但始终保留当前站点，避免切换后看不到自己选的源。
  const visibleSites = useMemo(() => {
    if (!config) return [];
    if (sitesExpanded || config.sites.length <= 3) return config.sites;
    const first = config.sites.slice(0, 3);
    if (first.some((site) => site.key === config.siteKey)) return first;
    const active = config.sites.find((site) => site.key === config.siteKey);
    return active ? [...first, active] : first;
  }, [config, sitesExpanded]);

  return (
    <div className={styles.root}>
      <div className={styles.header}>
        <div>
          <h1 className={styles.title}>CMS 点播</h1>
          <p className={styles.subtitle} title={config?.baseURL}>
            {config
              ? `${config.siteName || "当前站点"} · ${config.baseURL}`
              : "正在读取站点配置…"}
          </p>
        </div>
        <button
          type="button"
          className={styles.settingsBtn}
          onClick={() => {
            setConfigMode("url");
            setConfigDraft(config?.baseURL ?? "");
            setSkipTLS(config?.sites.find((site) => site.key === config.siteKey)?.insecure ?? false);
            setConfigError(null);
            setConfigOpen(true);
          }}
          aria-label="设置 CMS 站点"
        >
          <Settings2 size={16} strokeWidth={2.1} />
          站点设置
        </button>
      </div>

      {config && config.sites.length > 1 && (
        <div className={styles.siteBar}>
          <span className={styles.categoryHeader}>站点</span>
          {visibleSites.map((site) => (
            <button
              key={site.key}
              type="button"
              disabled={site.disabled || siteSwitching}
              className={cn(
                styles.categoryChip,
                config.siteKey === site.key && styles.categoryChipActive,
              )}
              onClick={() => void switchSite(site.key)}
              title={site.api}
            >
              {site.name}
            </button>
          ))}
          {config.sites.length > 3 && (
            <button
              type="button"
              className={styles.expandSitesBtn}
              onClick={() => setSitesExpanded((expanded) => !expanded)}
            >
              {sitesExpanded
                ? "收起"
                : `展开 (+${config.sites.length - visibleSites.length})`}
            </button>
          )}
        </div>
      )}

      {groups.length > 0 && (
        <div className={styles.categoryBar}>
          {groups.map((group, index) => (
            <div key={`${group.header?.id ?? "all"}-${index}`} className={styles.categoryGroup}>
              {group.header && (
                <span className={styles.categoryHeader}>{group.header.name}</span>
              )}
              {group.items.map((category) => (
                <button
                  key={category.id}
                  type="button"
                  className={cn(
                    styles.categoryChip,
                    activeTypeId === category.id && styles.categoryChipActive,
                  )}
                  onClick={() => {
                    setActiveTypeId(category.id);
                    setKeyword("");
                    setSearchInput("");
                  }}
                >
                  {category.name}
                </button>
              ))}
            </div>
          ))}
          {config?.customCategories.map((category) => (
            <button
              key={`${category.type}-${category.query}`}
              type="button"
              className={styles.categoryChip}
              onClick={() => {
                setSearchInput(category.query);
                setKeyword(category.query);
              }}
            >
              {category.name || category.query}
            </button>
          ))}
          <button
            type="button"
            className={cn(
              styles.categoryChip,
              activeTypeId === "0" && styles.categoryChipActive,
            )}
            onClick={() => {
              setActiveTypeId("0");
              setKeyword("");
              setSearchInput("");
            }}
          >
            全部
          </button>
        </div>
      )}

      <div className={styles.toolbar}>
        <div className={styles.searchBox}>
          <Search size={14} strokeWidth={2.2} aria-hidden="true" />
          <input
            value={searchInput}
            onChange={(event) => setSearchInput(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") submitSearch();
            }}
            placeholder="搜索影片名…"
            aria-label="搜索影片"
          />
          <button type="button" onClick={submitSearch} disabled={!searchInput.trim()}>
            搜索
          </button>
          {keyword && (
            <button
              type="button"
              className={styles.clearSearch}
              onClick={() => {
                setKeyword("");
                setSearchInput("");
              }}
              aria-label="清除搜索"
            >
              <X size={13} />
            </button>
          )}
        </div>
        {(keyword || activeTypeId !== "0") && (
          <span className={styles.resultHint}>共 {items.length} 部</span>
        )}
      </div>

      {error && (
        <div className={styles.error} role="status">
          <AlertCircle size={16} />
          <span>{error}</span>
          <button type="button" onClick={() => setReloadKey((k) => k + 1)}>
            <RotateCw size={14} /> 重试
          </button>
        </div>
      )}

      <div className={styles.listArea} ref={listRef} onScroll={onScroll}>
        <div className={styles.grid}>
          {items.map((vod) => (
            <button
              key={`${vod.source ?? ""}-${vod.id}`}
              type="button"
              className={styles.card}
              onClick={() => void openDetail(vod)}
            >
              <div className={styles.coverWrap}>
                {vod.pic ? (
                  <SmoothImage src={vod.pic} alt="" className={styles.cover} direct />
                ) : (
                  <div className={styles.coverPlaceholder} />
                )}
                {vod.remarks && <span className={styles.remarks}>{vod.remarks}</span>}
              </div>
              <div className={styles.cardBody}>
                <span className={styles.cardTitle} title={vod.name}>
                  {vod.name}
                </span>
                <span className={styles.cardMeta}>
                  {vod.sourceName && config && config.sites.length > 1
                    ? `${vod.sourceName} · `
                    : ""}
                  {vod.typeName || "影片"}
                  {vod.year ? ` · ${vod.year}` : ""}
                </span>
              </div>
            </button>
          ))}
        </div>
        {loading && <div className={styles.loading}><Spinner size={15} /> 正在加载…</div>}
        {loadingMore && <div className={styles.loading}><Spinner size={15} /> 加载更多…</div>}
        {!loading && !hasMore && items.length > 0 && (
          <div className={styles.listEnd}>没有更多了</div>
        )}
        {!loading && !error && items.length === 0 && (
          <div className={styles.empty}>
            <ClapperboardEmpty />
            <span>没有找到影片</span>
          </div>
        )}
      </div>

      {/* 详情弹层 */}
      {detail && (
        <div className={styles.overlay} role="dialog" aria-modal="true" aria-label="影片详情">
          <div className={styles.detailPanel}>
            <button
              type="button"
              className={styles.closeBtn}
              onClick={() => setDetail(null)}
              aria-label="关闭详情"
            >
              <X size={18} />
            </button>
            <div className={styles.detailHead}>
              {detail.vod.pic && (
                <SmoothImage src={detail.vod.pic} alt="" className={styles.detailPic} direct />
              )}
              <div className={styles.detailInfo}>
                <h2>{detail.vod.name}</h2>
                <p className={styles.detailMeta}>
                  {detail.vod.typeName} · {detail.vod.year || "年份未知"}
                  {detail.vod.actor && ` · ${detail.vod.actor}`}
                </p>
                {detail.content && (
                  <p className={styles.detailContent}>{stripHtml(detail.content)}</p>
                )}
              </div>
            </div>

            <div className={styles.episodeArea}>
              {detail.playSources.length === 0 ? (
                <p className={styles.noSource}>该影片暂无可用播放地址</p>
              ) : (
                detail.playSources.map((source, sourceIndex) => (
                  <div key={`${source.name}-${sourceIndex}`} className={styles.sourceBlock}>
                    <h3 className={styles.sourceTitle}>{source.name}</h3>
                    <div className={styles.episodeGrid}>
                      {source.episodes.map((episode, episodeIndex) => (
                        <button
                          key={`${episode.name}-${episodeIndex}`}
                          type="button"
                          className={styles.episodeChip}
                          onClick={() => startPlayback(sourceIndex, episodeIndex)}
                        >
                          {episode.name}
                        </button>
                      ))}
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      )}

      {detailLoading && (
        <div className={styles.overlay} role="status">
          <div className={styles.detailLoading}>
            <Spinner size={20} /> 正在加载详情…
          </div>
        </div>
      )}
      {detailError && (
        <div className={styles.overlay} role="alert">
          <div className={styles.detailLoading}>
            <AlertCircle size={20} /> {detailError}
            <button type="button" onClick={() => setDetailError(null)}>关闭</button>
          </div>
        </div>
      )}

      {/* 站点设置弹层 */}
      {configOpen && (
        <div className={styles.overlay} role="dialog" aria-modal="true" aria-label="站点设置">
          <div className={styles.configPanel}>
            <button
              type="button"
              className={styles.closeBtn}
              onClick={() => setConfigOpen(false)}
              aria-label="关闭设置"
            >
              <X size={18} />
            </button>
            <h2>站点设置</h2>
            <div className={styles.configTabs}>
              <button
                type="button"
                className={cn(styles.configTab, configMode === "url" && styles.configTabActive)}
                onClick={() => {
                  setConfigMode("url");
                  setConfigDraft(config?.baseURL ?? "");
                  setConfigError(null);
                }}
              >
                单个站点
              </button>
              <button
                type="button"
                className={cn(styles.configTab, configMode === "json" && styles.configTabActive)}
                onClick={() => {
                  setConfigMode("json");
                  setConfigDraft(DEFAULT_JSON_CONFIG);
                  setConfigError(null);
                }}
              >
                多站点 JSON
              </button>
            </div>
            {configMode === "url" ? (
              <>
                <p className={styles.configHint}>
                  填写兼容 MacCMS v10 的 Provide 地址，例如：<br />
                  <code>https://example.com/api.php/provide/vod/</code>
                </p>
                <input
                  className={styles.configInput}
                  value={configDraft}
                  onChange={(event) => setConfigDraft(event.target.value)}
                  placeholder="https://…/api.php/provide/vod/"
                  aria-label="CMS 站点地址"
                />
                <label className={styles.tlsOption}>
                  <input
                    type="checkbox"
                    checked={skipTLS}
                    onChange={(event) => setSkipTLS(event.target.checked)}
                  />
                  跳过 TLS 证书校验（仅用于自签名站点，有安全风险）
                </label>
              </>
            ) : (
              <>
                <p className={styles.configHint}>
                  支持 MoonTV/LunaTV 风格的 <code>api_site</code> 配置：多个站点并行搜索、
                  去重，<code>cache_time</code> 控制缓存秒数。自签名站点可为该站点单独设置
                  <code> "insecure": true</code> 跳过证书校验。DTV 不内置任何资源站列表。
                </p>
                <textarea
                  className={styles.configTextarea}
                  value={configDraft}
                  onChange={(event) => setConfigDraft(event.target.value)}
                  spellCheck={false}
                  aria-label="CMS 多站点 JSON 配置"
                />
              </>
            )}
            {configError && <p className={styles.configError}>{configError}</p>}
            <div className={styles.configActions}>
              <button
                type="button"
                className={styles.secondaryBtn}
                onClick={() => setConfigOpen(false)}
              >
                取消
              </button>
              <button
                type="button"
                className={styles.primaryBtn}
                onClick={() => void saveConfig()}
                disabled={configSaving || !configDraft.trim()}
              >
                {configSaving ? "保存中…" : "保存并重试"}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function stripHtml(html: string): string {
  return html.replace(/<[^>]*>/g, "").replace(/\s+/g, " ").trim().slice(0, 300);
}

function ClapperboardEmpty() {
  return (
    <svg width="36" height="36" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5">
      <path d="M3 7h18v12H3z" />
      <path d="M3 7l2-4h14l2 4" />
      <path d="M8 7L6 3M13 7l-2-4M18 7l-2-4" />
    </svg>
  );
}
