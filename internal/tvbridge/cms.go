package tvbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dtv/internal/platforms/common"
)

// Minimal MacCMS v10 Provide client for the TV UI. Kept here instead of
// importing internal/services because that package contains Wails-only code
// which cannot be cross-compiled by gomobile.
//
// The config shape is compatible with MoonTV/LunaTV's api_site format so a
// user can paste an existing config, but no source list is bundled here.
const (
	cmsDefaultBaseURL  = "https://lzzyapi.com/api.php/provide/vod/"
	cmsDefaultTTL      = 2 * time.Hour
	cmsMaxPageSize     = 100
	cmsMaxCacheEntries = 512
	cmsDetailTimeout   = 12 * time.Second
	cmsConfigName      = "cms.json"
	cmsMaxBodyBytes    = 8 << 20
)

// cmsSearchTimeout is a variable so tests can shorten it.
var cmsSearchTimeout = 8 * time.Second

type cmsSite struct {
	Name     string `json:"name"`
	API      string `json:"api"`
	Detail   string `json:"detail,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type cmsSiteView struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	API      string `json:"api"`
	Detail   string `json:"detail,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type cmsCustomCategory struct {
	Name  string `json:"name,omitempty"`
	Type  string `json:"type"`
	Query string `json:"query"`
}

type cmsConfig struct {
	BaseURL          string              `json:"baseURL,omitempty"`
	CacheTime        int                 `json:"cache_time,omitempty"`
	APISites         map[string]cmsSite  `json:"api_site,omitempty"`
	CustomCategories []cmsCustomCategory `json:"custom_category,omitempty"`
	ActiveSite       string              `json:"activeSite,omitempty"`
}

type cmsConfigView struct {
	BaseURL          string              `json:"baseURL"`
	SiteKey          string              `json:"siteKey"`
	SiteName         string              `json:"siteName"`
	Sites            []cmsSiteView       `json:"sites"`
	CacheTime        int                 `json:"cacheTime"`
	CustomCategories []cmsCustomCategory `json:"customCategories"`
}

type cmsCategory struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
	Name     string `json:"name"`
}

type cmsVod struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Sub        string `json:"sub"`
	Pic        string `json:"pic"`
	Remarks    string `json:"remarks"`
	Year       string `json:"year"`
	Area       string `json:"area"`
	Actor      string `json:"actor"`
	Director   string `json:"director"`
	Class      string `json:"class"`
	TypeID     string `json:"typeId"`
	TypeName   string `json:"typeName"`
	Score      string `json:"score"`
	PlayFrom   string `json:"playFrom"`
	Time       string `json:"time"`
	Source     string `json:"source,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
}

type cmsVodPage struct {
	Items     []cmsVod `json:"items"`
	Page      int      `json:"page"`
	PageCount int      `json:"pageCount"`
	Total     int      `json:"total"`
}

type cmsEpisode struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type cmsPlaySource struct {
	Name     string       `json:"name"`
	Episodes []cmsEpisode `json:"episodes"`
}

type cmsDetail struct {
	Vod         cmsVod          `json:"vod"`
	Content     string          `json:"content"`
	PlaySources []cmsPlaySource `json:"playSources"`
}

type cmsRawList struct {
	Code      int              `json:"code"`
	Msg       string           `json:"msg"`
	Page      int              `json:"page"`
	PageCount int              `json:"pagecount"`
	Total     int              `json:"total"`
	List      []map[string]any `json:"list"`
	Class     []map[string]any `json:"class"`
}

type cmsCacheEntry struct {
	body []byte
	at   time.Time
}

type cmsCache struct {
	mu      sync.Mutex
	entries map[string]cmsCacheEntry
	order   []string
}

func newCmsCache() *cmsCache {
	return &cmsCache{entries: map[string]cmsCacheEntry{}}
}

func (p *cmsCache) get(key string, ttl time.Duration) ([]byte, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return nil, false
	}
	if time.Since(entry.at) > ttl {
		delete(p.entries, key)
		for i, item := range p.order {
			if item == key {
				p.order = append(p.order[:i], p.order[i+1:]...)
				break
			}
		}
		return nil, false
	}
	return entry.body, true
}

func (p *cmsCache) put(key string, body []byte) {
	if len(body) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.entries[key]; !exists {
		p.order = append(p.order, key)
	}
	p.entries[key] = cmsCacheEntry{body: body, at: time.Now()}
	for len(p.order) > cmsMaxCacheEntries {
		oldest := p.order[0]
		p.order = p.order[1:]
		delete(p.entries, oldest)
	}
}

func (p *cmsCache) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = map[string]cmsCacheEntry{}
	p.order = nil
}

type cmsClient struct {
	mu     sync.RWMutex
	cfg    cmsConfig
	client *common.HttpClient
	cache  *cmsCache
}

func newCmsClient() *cmsClient {
	c := &cmsClient{client: common.NewHttpClient(), cache: newCmsCache()}
	c.load()
	return c
}

func cmsConfigPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "DTV", cmsConfigName)
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "DTV", cmsConfigName)
}

func (c *cmsClient) load() {
	raw, err := os.ReadFile(cmsConfigPath())
	if err != nil {
		c.cfg, _ = normalizeCmsConfig(cmsConfig{BaseURL: cmsDefaultBaseURL})
		return
	}
	var cfg cmsConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		c.cfg, _ = normalizeCmsConfig(cmsConfig{BaseURL: cmsDefaultBaseURL})
		return
	}
	normalized, err := normalizeCmsConfig(cfg)
	if err != nil {
		c.cfg, _ = normalizeCmsConfig(cmsConfig{BaseURL: cmsDefaultBaseURL})
		return
	}
	c.cfg = normalized
}

func (c *cmsClient) writeConfig() error {
	path := cmsConfigPath()
	data, err := json.MarshalIndent(c.cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("save CMS config: %w", err)
	}
	c.cache.clear()
	return nil
}

func normalizeCmsURL(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	if base == "" {
		return "", errors.New("CMS site URL is empty")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("CMS site URL must be an http/https URL")
	}
	return strings.TrimRight(base, "/"), nil
}

var cmsKeyRE = regexp.MustCompile(`[^a-z0-9_-]+`)

func normalizeCmsKey(raw, api string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	key = cmsKeyRE.ReplaceAllString(key, "-")
	key = strings.Trim(key, "-")
	if key != "" {
		return key
	}
	u, err := url.Parse(api)
	if err == nil && u.Hostname() != "" {
		return cmsKeyRE.ReplaceAllString(strings.ToLower(u.Hostname()), "-")
	}
	return "site"
}

func normalizeCmsConfig(cfg cmsConfig) (cmsConfig, error) {
	out := cmsConfig{CacheTime: cfg.CacheTime, ActiveSite: strings.TrimSpace(cfg.ActiveSite)}
	if out.CacheTime < 0 || out.CacheTime > int((24*time.Hour)/time.Second) {
		out.CacheTime = int(cmsDefaultTTL / time.Second)
	}
	if out.CacheTime == 0 {
		out.CacheTime = int(cmsDefaultTTL / time.Second)
	}

	sites := map[string]cmsSite{}
	seenAPI := map[string]string{}
	keys := make([]string, 0, len(cfg.APISites))
	for key := range cfg.APISites {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		site := cfg.APISites[rawKey]
		api, err := normalizeCmsURL(site.API)
		if err != nil {
			continue
		}
		key := normalizeCmsKey(rawKey, api)
		if _, exists := sites[key]; exists {
			continue
		}
		if other, exists := seenAPI[api]; exists {
			_ = other
			continue
		}
		name := strings.TrimSpace(site.Name)
		if name == "" {
			name = key
		}
		detail := strings.TrimSpace(site.Detail)
		if detail != "" {
			if parsed, err := url.Parse(detail); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				detail = ""
			} else {
				detail = strings.TrimRight(detail, "/")
			}
		}
		sites[key] = cmsSite{Name: name, API: api, Detail: detail, Disabled: site.Disabled}
		seenAPI[api] = key
	}

	if len(sites) == 0 {
		base, err := normalizeCmsURL(cfg.BaseURL)
		if err != nil {
			base = cmsDefaultBaseURL
		}
		sites["default"] = cmsSite{Name: "默认站点", API: base}
	}
	out.APISites = sites

	enabledKeys := make([]string, 0, len(sites))
	for key, site := range sites {
		if !site.Disabled {
			enabledKeys = append(enabledKeys, key)
		}
	}
	sort.Strings(enabledKeys)
	if len(enabledKeys) == 0 {
		for key := range sites {
			enabledKeys = append(enabledKeys, key)
		}
		sort.Strings(enabledKeys)
	}
	if out.ActiveSite == "" || sites[out.ActiveSite].API == "" || sites[out.ActiveSite].Disabled {
		out.ActiveSite = enabledKeys[0]
	}
	out.BaseURL = sites[out.ActiveSite].API

	seenCategory := map[string]bool{}
	for _, category := range cfg.CustomCategories {
		query := strings.TrimSpace(category.Query)
		typ := strings.TrimSpace(category.Type)
		if query == "" || (typ != "movie" && typ != "tv") {
			continue
		}
		key := typ + "|" + query
		if seenCategory[key] {
			continue
		}
		seenCategory[key] = true
		name := strings.TrimSpace(category.Name)
		if name == "" {
			name = query
		}
		out.CustomCategories = append(out.CustomCategories, cmsCustomCategory{Name: name, Type: typ, Query: query})
	}
	return out, nil
}

func (c *cmsClient) config() cmsConfigView {
	c.mu.RLock()
	defer c.mu.RUnlock()
	keys := make([]string, 0, len(c.cfg.APISites))
	for key := range c.cfg.APISites {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sites := make([]cmsSiteView, 0, len(keys))
	for _, key := range keys {
		site := c.cfg.APISites[key]
		sites = append(sites, cmsSiteView{
			Key: key, Name: site.Name, API: site.API, Detail: site.Detail, Disabled: site.Disabled,
		})
	}
	active := c.cfg.APISites[c.cfg.ActiveSite]
	categories := append([]cmsCustomCategory{}, c.cfg.CustomCategories...)
	return cmsConfigView{
		BaseURL: active.API, SiteKey: c.cfg.ActiveSite, SiteName: active.Name,
		Sites: sites, CacheTime: c.cfg.CacheTime, CustomCategories: categories,
	}
}

func (c *cmsClient) save(raw string) error {
	base, err := normalizeCmsURL(raw)
	if err != nil {
		return err
	}
	cfg, err := normalizeCmsConfig(cmsConfig{
		BaseURL:   base,
		CacheTime: c.config().CacheTime,
		APISites: map[string]cmsSite{
			"default": {Name: "默认站点", API: base},
		},
	})
	if err != nil {
		return err
	}
	return c.saveConfig(cfg)
}

func (c *cmsClient) saveConfig(cfg cmsConfig) error {
	normalized, err := normalizeCmsConfig(cfg)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = normalized
	return c.writeConfig()
}

func (c *cmsClient) selectSite(key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	site, ok := c.cfg.APISites[strings.TrimSpace(key)]
	if !ok || site.Disabled {
		return fmt.Errorf("unknown CMS site: %s", key)
	}
	c.cfg.ActiveSite = strings.TrimSpace(key)
	c.cfg.BaseURL = site.API
	return c.writeConfig()
}

func (c *cmsClient) cacheTTL() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cfg.CacheTime <= 0 {
		return cmsDefaultTTL
	}
	return time.Duration(c.cfg.CacheTime) * time.Second
}

func (c *cmsClient) activeSite() (cmsSiteView, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	site, ok := c.cfg.APISites[c.cfg.ActiveSite]
	if !ok {
		return cmsSiteView{}, false
	}
	return cmsSiteView{Key: c.cfg.ActiveSite, Name: site.Name, API: site.API, Detail: site.Detail, Disabled: site.Disabled}, !site.Disabled
}

func (c *cmsClient) enabledSites() []cmsSiteView {
	c.mu.RLock()
	defer c.mu.RUnlock()
	keys := make([]string, 0, len(c.cfg.APISites))
	for key, site := range c.cfg.APISites {
		if !site.Disabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	sites := make([]cmsSiteView, 0, len(keys))
	for _, key := range keys {
		site := c.cfg.APISites[key]
		sites = append(sites, cmsSiteView{Key: key, Name: site.Name, API: site.API, Detail: site.Detail})
	}
	return sites
}

func (c *cmsClient) fetch(ctx context.Context, site cmsSiteView, params url.Values) (*cmsRawList, error) {
	base, err := normalizeCmsURL(site.API)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for key, values := range params {
		for _, value := range values {
			q.Set(key, value)
		}
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if site.Detail != "" {
		req.Header.Set("Referer", site.Detail+"/")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request CMS site: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("CMS site returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, cmsMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read CMS response: %w", err)
	}
	var out cmsRawList
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decode CMS response: %w", err)
	}
	if out.Code != 1 {
		return nil, fmt.Errorf("CMS error (%d): %s", out.Code, out.Msg)
	}
	for _, item := range out.List {
		trustCmsImageURL(cmsField(item, "vod_pic"))
	}
	return &out, nil
}

func (c *cmsClient) cached(key string, build func() ([]byte, error)) ([]byte, error) {
	if body, ok := c.cache.get(key, c.cacheTTL()); ok {
		return body, nil
	}
	body, err := build()
	if err != nil || len(body) == 0 {
		return body, err
	}
	c.cache.put(key, body)
	return body, nil
}

func (c *cmsClient) categoriesWithContext(ctx context.Context) ([]cmsCategory, error) {
	site, ok := c.activeSite()
	if !ok {
		return nil, errors.New("no enabled CMS site")
	}
	key := "categories|" + site.Key
	raw, err := c.cached(key, func() ([]byte, error) {
		out, err := c.fetch(ctx, site, url.Values{"ac": {"list"}, "pagesize": {"1"}})
		if err != nil {
			return nil, err
		}
		categories := make([]cmsCategory, 0, len(out.Class))
		for _, item := range out.Class {
			id, name := cmsField(item, "type_id"), cmsField(item, "type_name")
			if id == "" || name == "" {
				continue
			}
			categories = append(categories, cmsCategory{ID: id, ParentID: cmsField(item, "type_pid"), Name: name})
		}
		if len(categories) == 0 {
			return nil, nil
		}
		return json.Marshal(categories)
	})
	if err != nil {
		return nil, err
	}
	var categories []cmsCategory
	if err := json.Unmarshal(raw, &categories); err != nil {
		return nil, err
	}
	return categories, nil
}

func (c *cmsClient) categories() ([]cmsCategory, error) {
	return c.categoriesWithContext(context.Background())
}

func (c *cmsClient) listWithContext(ctx context.Context, typeID string, page, pageSize int, keyword, source string) (cmsVodPage, error) {
	site, ok := c.activeSite()
	if !ok {
		return cmsVodPage{}, errors.New("no enabled CMS site")
	}
	if source != "" {
		for _, candidate := range c.enabledSites() {
			if candidate.Key == source {
				site = candidate
				break
			}
		}
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > cmsMaxPageSize {
		pageSize = 20
	}
	params := url.Values{
		"ac": {"list"}, "pg": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(pageSize)},
	}
	if typeID != "" && typeID != "0" {
		params.Set("t", typeID)
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		params.Set("wd", keyword)
	}
	key := "list|" + site.Key + "|" + params.Encode()
	raw, err := c.cached(key, func() ([]byte, error) {
		out, err := c.fetch(ctx, site, params)
		if err != nil {
			return nil, err
		}
		items := make([]cmsVod, 0, len(out.List))
		for _, item := range out.List {
			vod := cmsVodFromMap(item)
			vod.Source = site.Key
			vod.SourceName = site.Name
			items = append(items, vod)
		}
		if len(items) == 0 {
			return nil, nil
		}
		return json.Marshal(cmsVodPage{Items: items, Page: out.Page, PageCount: out.PageCount, Total: out.Total})
	})
	if err != nil {
		return cmsVodPage{}, err
	}
	var result cmsVodPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return cmsVodPage{}, err
	}
	return result, nil
}

func (c *cmsClient) list(typeID string, page, pageSize int, keyword string) (cmsVodPage, error) {
	return c.listWithContext(context.Background(), typeID, page, pageSize, keyword, "")
}

func (c *cmsClient) searchAllWithContext(ctx context.Context, keyword string, page, pageSize int) (cmsVodPage, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return cmsVodPage{}, errors.New("missing search keyword")
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > cmsMaxPageSize {
		pageSize = 20
	}
	sites := c.enabledSites()
	if len(sites) == 0 {
		return cmsVodPage{}, errors.New("no enabled CMS site")
	}
	parts := make([]string, 0, len(sites))
	for _, site := range sites {
		parts = append(parts, site.Key)
	}
	key := "search|" + strings.Join(parts, ",") + "|" + keyword + "|" + strconv.Itoa(page) + "|" + strconv.Itoa(pageSize)
	raw, err := c.cached(key, func() ([]byte, error) {
		pages := make([]cmsVodPage, len(sites))
		var wg sync.WaitGroup
		for i, site := range sites {
			wg.Add(1)
			go func(i int, site cmsSiteView) {
				defer wg.Done()
				requestCtx, cancel := context.WithTimeout(ctx, cmsSearchTimeout)
				defer cancel()
				params := url.Values{
					"ac": {"videolist"}, "wd": {keyword},
					"pg": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(pageSize)},
				}
				out, err := c.fetch(requestCtx, site, params)
				if err != nil {
					return
				}
				items := make([]cmsVod, 0, len(out.List))
				for _, item := range out.List {
					vod := cmsVodFromMap(item)
					vod.Source = site.Key
					vod.SourceName = site.Name
					items = append(items, vod)
				}
				pages[i] = cmsVodPage{Items: items, Page: out.Page, PageCount: out.PageCount, Total: out.Total}
			}(i, site)
		}
		wg.Wait()

		seen := map[string]bool{}
		items := make([]cmsVod, 0, pageSize*len(sites))
		pageCount, total := 1, 0
		for _, p := range pages {
			if p.PageCount > pageCount {
				pageCount = p.PageCount
			}
			total += p.Total
			for _, item := range p.Items {
				id := item.Source + "|" + strings.TrimSpace(item.ID)
				if seen[id] {
					continue
				}
				seen[id] = true
				items = append(items, item)
			}
		}
		if len(items) == 0 {
			return nil, nil
		}
		return json.Marshal(cmsVodPage{Items: items, Page: page, PageCount: pageCount, Total: total})
	})
	if err != nil {
		return cmsVodPage{}, err
	}
	var result cmsVodPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return cmsVodPage{}, err
	}
	return result, nil
}

func (c *cmsClient) searchAll(keyword string, page, pageSize int) (cmsVodPage, error) {
	return c.searchAllWithContext(context.Background(), keyword, page, pageSize)
}

var cmsYearRE = regexp.MustCompile(`(19|20)\d{2}`)

func cmsYear(raw string) string {
	return cmsYearRE.FindString(raw)
}

func findCmsRawByID(ctx context.Context, c *cmsClient, site cmsSiteView, vodID, title string) (map[string]any, error) {
	if strings.TrimSpace(title) == "" {
		return nil, nil
	}
	out, err := c.fetch(ctx, site, url.Values{
		"ac": {"videolist"}, "wd": {title}, "pg": {"1"}, "pagesize": {"20"},
	})
	if err != nil {
		return nil, err
	}
	for _, item := range out.List {
		if cmsField(item, "vod_id") == vodID {
			return item, nil
		}
	}
	return nil, nil
}

func (c *cmsClient) detailWithContext(ctx context.Context, vodID, source, title string) (cmsDetail, error) {
	vodID = strings.TrimSpace(vodID)
	if vodID == "" {
		return cmsDetail{}, errors.New("missing vod ID")
	}
	site, ok := c.activeSite()
	if !ok {
		return cmsDetail{}, errors.New("no enabled CMS site")
	}
	for _, candidate := range c.enabledSites() {
		if source != "" && candidate.Key == source {
			site = candidate
			break
		}
	}
	key := "detail|" + site.Key + "|" + vodID
	raw, err := c.cached(key, func() ([]byte, error) {
		requestCtx, cancel := context.WithTimeout(ctx, cmsDetailTimeout)
		defer cancel()
		out, err := c.fetch(requestCtx, site, url.Values{"ac": {"detail"}, "ids": {vodID}})
		if err == nil && len(out.List) == 0 && strings.TrimSpace(title) != "" {
			var fallback map[string]any
			fallback, err = findCmsRawByID(requestCtx, c, site, vodID, title)
			if err == nil && fallback != nil {
				out.List = []map[string]any{fallback}
			}
		}
		if err != nil {
			return nil, err
		}
		if len(out.List) == 0 {
			return nil, errors.New("vod not found")
		}
		item := out.List[0]
		content := cleanCmsHTML(cmsField(item, "vod_content"))
		detail := cmsDetail{
			Vod:         cmsVodFromMap(item),
			Content:     content,
			PlaySources: parseCmsPlaySources(cmsField(item, "vod_play_from"), cmsField(item, "vod_play_url")),
		}
		if len(detail.PlaySources) == 0 {
			detail.PlaySources = cmsM3U8SourcesFromContent(content)
		}
		detail.Vod.Source = site.Key
		detail.Vod.SourceName = site.Name
		return json.Marshal(detail)
	})
	if err != nil {
		return cmsDetail{}, err
	}
	var detail cmsDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return cmsDetail{}, err
	}
	return detail, nil
}

func (c *cmsClient) detail(vodID string) (cmsDetail, error) {
	return c.detailWithContext(context.Background(), vodID, "", "")
}

func (b *Bridge) handleCmsConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			BaseURL          string              `json:"baseURL"`
			CacheTime        int                 `json:"cache_time"`
			APISites         map[string]cmsSite  `json:"api_site"`
			CustomCategories []cmsCustomCategory `json:"custom_category"`
			ActiveSite       string              `json:"activeSite"`
			SiteKey          string              `json:"siteKey"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if len(body.APISites) > 0 {
			if err := b.cms.saveConfig(cmsConfig{
				BaseURL: body.BaseURL, CacheTime: body.CacheTime,
				APISites: body.APISites, CustomCategories: body.CustomCategories,
				ActiveSite: body.ActiveSite,
			}); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		} else if strings.TrimSpace(body.SiteKey) != "" || strings.TrimSpace(body.ActiveSite) != "" {
			key := body.SiteKey
			if key == "" {
				key = body.ActiveSite
			}
			if err := b.cms.selectSite(key); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		} else if strings.TrimSpace(body.BaseURL) != "" {
			if err := b.cms.save(body.BaseURL); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, b.cms.config())
}

func (b *Bridge) handleCmsCategories(w http.ResponseWriter, r *http.Request) {
	items, err := b.cms.categoriesWithContext(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (b *Bridge) handleCmsList(w http.ResponseWriter, r *http.Request) {
	result, err := b.cms.listWithContext(
		r.Context(),
		r.URL.Query().Get("typeId"),
		queryInt(r, "page", 1),
		queryInt(r, "pageSize", 20),
		r.URL.Query().Get("keyword"),
		r.URL.Query().Get("source"),
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (b *Bridge) handleCmsSearch(w http.ResponseWriter, r *http.Request) {
	result, err := b.cms.searchAllWithContext(
		r.Context(),
		r.URL.Query().Get("keyword"),
		queryInt(r, "page", 1),
		queryInt(r, "pageSize", 24),
	)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (b *Bridge) handleCmsDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := b.cms.detailWithContext(
		r.Context(),
		r.URL.Query().Get("vodId"),
		r.URL.Query().Get("source"),
		r.URL.Query().Get("title"),
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func cmsField(item map[string]any, key string) string {
	value, ok := item[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return ""
	}
}

func cmsVodFromMap(item map[string]any) cmsVod {
	return cmsVod{
		ID: cmsField(item, "vod_id"), Name: cmsField(item, "vod_name"),
		Sub: cmsField(item, "vod_sub"), Pic: cmsField(item, "vod_pic"),
		Remarks: cmsField(item, "vod_remarks"), Year: cmsYear(cmsField(item, "vod_year")),
		Area: cmsField(item, "vod_area"), Actor: cmsField(item, "vod_actor"),
		Director: cmsField(item, "vod_director"), Class: cmsField(item, "vod_class"),
		TypeID: cmsField(item, "type_id"), TypeName: cmsField(item, "type_name"),
		Score: cmsField(item, "vod_score"), PlayFrom: cmsField(item, "vod_play_from"),
		Time: cmsField(item, "vod_time"),
	}
}

var (
	cmsHTMLTagRE  = regexp.MustCompile(`<[^>]*>`)
	cmsSpaceRE    = regexp.MustCompile(`\s+`)
	cmsM3U8RE     = regexp.MustCompile(`https?://[^\s"'<>]+?\.m3u8(?:[?#][^\s"'<>]*)?`)
	cmsPlayableRE = regexp.MustCompile(`(?i)\.(m3u8|mp4)(?:[?#].*)?$`)
)

func cleanCmsHTML(raw string) string {
	text := html.UnescapeString(cmsHTMLTagRE.ReplaceAllString(raw, " "))
	return strings.TrimSpace(cmsSpaceRE.ReplaceAllString(text, " "))
}

func cmsM3U8SourcesFromContent(content string) []cmsPlaySource {
	matches := cmsM3U8RE.FindAllString(content, -1)
	if len(matches) == 0 {
		return []cmsPlaySource{}
	}
	seen := map[string]bool{}
	episodes := make([]cmsEpisode, 0, len(matches))
	for _, raw := range matches {
		link := strings.Trim(raw, "$\"',")
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		episodes = append(episodes, cmsEpisode{Name: fmt.Sprintf("第%d集", len(episodes)+1), URL: link})
	}
	return []cmsPlaySource{{Name: "视频内容", Episodes: episodes}}
}

func parseCmsPlaySources(from, playURL string) []cmsPlaySource {
	if strings.TrimSpace(playURL) == "" {
		return []cmsPlaySource{}
	}
	names := strings.Split(from, "$$$")
	blocks := strings.Split(playURL, "$$$")
	sources := make([]cmsPlaySource, 0, len(blocks))
	for i, block := range blocks {
		name := "Line 1"
		if i < len(names) && strings.TrimSpace(names[i]) != "" {
			name = strings.TrimSpace(names[i])
		} else if i > 0 {
			name = fmt.Sprintf("Line %d", i+1)
		}
		episodes := make([]cmsEpisode, 0, 8)
		seen := map[string]bool{}
		for _, part := range strings.Split(block, "#") {
			pair := strings.SplitN(strings.TrimSpace(part), "$", 2)
			if len(pair) != 2 {
				continue
			}
			epName, epURL := strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
			if !cmsPlayableRE.MatchString(epURL) || seen[epURL] {
				continue
			}
			seen[epURL] = true
			if epName == "" {
				epName = fmt.Sprintf("Episode %d", len(episodes)+1)
			}
			episodes = append(episodes, cmsEpisode{Name: epName, URL: epURL})
		}
		if len(episodes) > 0 {
			sources = append(sources, cmsPlaySource{Name: name, Episodes: episodes})
		}
	}
	return sources
}
