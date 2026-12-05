// Package services 是 Go 业务逻辑与前端之间的 IPC 边界。
package services

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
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

	"dtv/internal/appdirs"
	"dtv/internal/platforms/common"
)

// CMS 点播的默认站点：MacCMS10 的 Provide 采集接口。
// 用户可以在 UI 里改成任意兼容 MacCMS v10 的站点地址，也可以用
// MoonTV/LunaTV 风格的 api_site 配置一次接入多个站点。
const (
	cmsDefaultBaseURL  = "https://lzzyapi.com/api.php/provide/vod/"
	cmsConfigName      = "cms.json"
	cmsMaxPageSize     = 100
	cmsMaxCacheEntries = 512
	cmsDefaultTTL      = 2 * time.Hour
	cmsMaxBodyBytes    = 8 << 20
	cmsDetailTimeout   = 12 * time.Second
	cmsHTTPTimeout     = 45 * time.Second
	cmsConnectTimeout  = 15 * time.Second
)

// cmsSearchTimeout 是单个站点的搜索超时；某个站点挂掉不影响其它站点的结果。
var cmsSearchTimeout = 8 * time.Second

// cmsInsecureClient 仅供显式标记 insecure 的自签名站点使用；
// 不替换默认客户端，避免影响直播平台和图片代理的证书校验。
var cmsInsecureClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: cmsConnectTimeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, // #nosec G402 -- 用户显式选择
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
	Timeout: cmsHTTPTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	},
}

func cmsHTTPClient(defaultClient *common.HttpClient, insecure bool) interface {
	Do(*http.Request) (*http.Response, error)
} {
	if insecure {
		return cmsInsecureClient
	}
	return defaultClient
}

var (
	errCmsNoBaseURL = errors.New("CMS 站点地址为空")
	errCmsBadURL    = errors.New("CMS 站点地址必须是 http/https URL")
)

// CmsConfig 保持旧的桌面端配置形状（只暴露当前生效地址），
// 兼容已经存在的 cms.json。多站点详情通过 CmsConfigView 暴露。
type CmsConfig struct {
	BaseURL string `json:"baseURL"`
}

// CmsSiteView 是暴露给前端的单个 CMS 站点。
type CmsSiteView struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	API    string `json:"api"`
	Detail string `json:"detail,omitempty"`
	// Insecure 只对用户显式标记的自签名站点跳过 TLS 证书校验；默认必须校验。
	Insecure bool `json:"insecure,omitempty"`
	Disabled bool `json:"disabled,omitempty"`
}

// CmsCustomCategory 是用户自定义的分类入口（按关键词搜索）。
type CmsCustomCategory struct {
	Name  string `json:"name,omitempty"`
	Type  string `json:"type"`
	Query string `json:"query"`
}

// CmsConfigView 是多站点配置视图。
type CmsConfigView struct {
	BaseURL          string              `json:"baseURL"`
	SiteKey          string              `json:"siteKey"`
	SiteName         string              `json:"siteName"`
	Sites            []CmsSiteView       `json:"sites"`
	CacheTime        int                 `json:"cacheTime"`
	CustomCategories []CmsCustomCategory `json:"customCategories"`
}

// cmsSite 是持久化的站点配置。
type cmsSite struct {
	Name   string `json:"name"`
	API    string `json:"api"`
	Detail string `json:"detail,omitempty"`
	// insecure 仅用于自签名/证书链不完整的私有站点，需要用户显式声明。
	Insecure bool `json:"insecure,omitempty"`
	Disabled bool `json:"disabled,omitempty"`
}

// cmsConfig 与 MoonTV 的 api_site 形状兼容，同时兼容旧的单站点 baseURL。
type cmsConfig struct {
	BaseURL          string              `json:"baseURL,omitempty"`
	CacheTime        int                 `json:"cache_time,omitempty"`
	APISites         map[string]cmsSite  `json:"api_site,omitempty"`
	CustomCategories []CmsCustomCategory `json:"custom_category,omitempty"`
	ActiveSite       string              `json:"activeSite,omitempty"`
}

// CmsCategory 是 MacCMS 的分区（class.type_pid=0 为一级，其余为子分区）。
type CmsCategory struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
	Name     string `json:"name"`
}

// CmsVod 是影视卡片/详情共用的归一化字段。
type CmsVod struct {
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

// CmsVodPage 是一页列表 + 分页信息。
type CmsVodPage struct {
	Items     []CmsVod `json:"items"`
	Page      int      `json:"page"`
	PageCount int      `json:"pageCount"`
	Total     int      `json:"total"`
}

// CmsEpisode 是某一线路下的单集。
type CmsEpisode struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// CmsPlaySource 是一条播放线路（MacCMS 的 vod_play_from 中的一项）。
type CmsPlaySource struct {
	Name     string       `json:"name"`
	Episodes []CmsEpisode `json:"episodes"`
}

// CmsVodDetail 是影片详情：基础字段 + 简介 + 播放线路。
type CmsVodDetail struct {
	Vod         CmsVod          `json:"vod"`
	Content     string          `json:"content"`
	PlaySources []CmsPlaySource `json:"playSources"`
}

// cmsRawList 是 Provide 接口的原始响应。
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
	if p.entries == nil {
		p.entries = map[string]cmsCacheEntry{}
	}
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

// CmsService 代理 MacCMS 的 Provide 接口并把字段归一化为前端模型。
//
// 注意：Provide 接口是采集/对接用的老格式，返回顶层 code/page/pagecount/
// total/list/class，和模块接口（/api.php/vod/get_list，info 包裹）不同；
// 因此这里单独解析，不与其它平台共用。
type CmsService struct {
	mu      sync.RWMutex
	baseURL string // 当前生效站点地址（兼容旧代码与测试直接构造）
	client  *common.HttpClient
	cfg     cmsConfig
	cache   *cmsCache
}

// NewCmsService 创建服务并读取已保存的站点配置。
func NewCmsService() *CmsService {
	s := &CmsService{client: common.NewHttpClient(), baseURL: cmsDefaultBaseURL, cache: &cmsCache{}}
	s.loadConfig()
	return s
}

func (s *CmsService) configPath() string {
	return filepath.Join(appdirs.Ensure(appdirs.ConfigDir()), cmsConfigName)
}

func (s *CmsService) loadConfig() {
	data, err := os.ReadFile(s.configPath())
	if err != nil {
		s.cfg, _ = normalizeCmsConfig(cmsConfig{BaseURL: cmsDefaultBaseURL})
		s.baseURL = s.cfg.BaseURL
		return
	}
	var cfg cmsConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		cfg = cmsConfig{BaseURL: cmsDefaultBaseURL}
	}
	normalized, err := normalizeCmsConfig(cfg)
	if err != nil {
		normalized, _ = normalizeCmsConfig(cmsConfig{BaseURL: cmsDefaultBaseURL})
	}
	s.cfg = normalized
	s.baseURL = normalized.BaseURL
}

func normalizeCmsBaseURL(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	if base == "" {
		return "", errCmsNoBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errCmsBadURL
	}
	// 去掉末尾斜杠，参数拼接时统一补？，避免出现 "?ac=..." 拼在路径后。
	return strings.TrimRight(base, "/"), nil
}

var cmsKeyRE = regexp.MustCompile(`[^a-z0-9_-]+`)

func normalizeCmsKey(raw, api string) string {
	key := cmsKeyRE.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "-")
	key = strings.Trim(key, "-")
	if key != "" {
		return key
	}
	if u, err := url.Parse(api); err == nil && u.Hostname() != "" {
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
	seenAPI := map[string]bool{}
	keys := make([]string, 0, len(cfg.APISites))
	for key := range cfg.APISites {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		site := cfg.APISites[rawKey]
		api, err := normalizeCmsBaseURL(site.API)
		if err != nil {
			continue
		}
		key := normalizeCmsKey(rawKey, api)
		if _, exists := sites[key]; exists || seenAPI[api] {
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
		sites[key] = cmsSite{Name: name, API: api, Detail: detail, Insecure: site.Insecure, Disabled: site.Disabled}
		seenAPI[api] = true
	}
	if len(sites) == 0 {
		base, err := normalizeCmsBaseURL(cfg.BaseURL)
		if err != nil {
			base = cmsDefaultBaseURL
		}
		sites["default"] = cmsSite{Name: "默认站点", API: base}
	}
	out.APISites = sites

	enabled := make([]string, 0, len(sites))
	for key, site := range sites {
		if !site.Disabled {
			enabled = append(enabled, key)
		}
	}
	sort.Strings(enabled)
	if len(enabled) == 0 {
		for key := range sites {
			enabled = append(enabled, key)
		}
		sort.Strings(enabled)
	}
	if out.ActiveSite == "" || sites[out.ActiveSite].API == "" || sites[out.ActiveSite].Disabled {
		out.ActiveSite = enabled[0]
	}
	out.BaseURL = sites[out.ActiveSite].API

	seenCategory := map[string]bool{}
	for _, category := range cfg.CustomCategories {
		query, typ := strings.TrimSpace(category.Query), strings.TrimSpace(category.Type)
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
		out.CustomCategories = append(out.CustomCategories, CmsCustomCategory{Name: name, Type: typ, Query: query})
	}
	return out, nil
}

func (s *CmsService) writeConfig() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	path := s.configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("保存 CMS 配置失败: %w", err)
	}
	if s.cache != nil {
		s.cache.clear()
	}
	return nil
}

// GetConfig 返回当前生效的 CMS 站点地址。
func (s *CmsService) GetConfig() CmsConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CmsConfig{BaseURL: s.baseURL}
}

// GetConfigView 返回多站点配置（含站点列表、缓存时间与自定义分类）。
func (s *CmsService) GetConfigView() CmsConfigView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.cfg.APISites))
	for key := range s.cfg.APISites {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sites := make([]CmsSiteView, 0, len(keys))
	for _, key := range keys {
		site := s.cfg.APISites[key]
		sites = append(sites, CmsSiteView{
			Key: key, Name: site.Name, API: site.API, Detail: site.Detail, Insecure: site.Insecure, Disabled: site.Disabled,
		})
	}
	active := s.cfg.APISites[s.cfg.ActiveSite]
	categories := append([]CmsCustomCategory{}, s.cfg.CustomCategories...)
	return CmsConfigView{
		BaseURL: s.baseURL, SiteKey: s.cfg.ActiveSite, SiteName: active.Name,
		Sites: sites, CacheTime: s.cfg.CacheTime, CustomCategories: categories,
	}
}

// SaveConfig 校验并持久化站点地址，同时立即生效。
// 兼容旧 UI：传入单个地址会切换回单站点模式。
func (s *CmsService) SaveConfig(baseURL string) error {
	return s.SaveConfigWithTLS(baseURL, false)
}

// SaveConfigWithTLS 保存单站点地址；skipTLS=true 时只对这一个自签名站点跳过证书校验。
func (s *CmsService) SaveConfigWithTLS(baseURL string, skipTLS bool) error {
	base, err := normalizeCmsBaseURL(baseURL)
	if err != nil {
		return err
	}
	cfg, err := normalizeCmsConfig(cmsConfig{
		BaseURL:   base,
		CacheTime: s.GetConfigView().CacheTime,
		APISites: map[string]cmsSite{
			"default": {Name: "默认站点", API: base, Insecure: skipTLS},
		},
	})
	if err != nil {
		return err
	}
	return s.saveConfig(cfg)
}

// SaveConfigJSON 保存 MoonTV 风格的 JSON 配置（api_site / cache_time / custom_category）。
func (s *CmsService) SaveConfigJSON(raw string) error {
	var cfg cmsConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return fmt.Errorf("CMS 配置不是合法 JSON: %w", err)
	}
	normalized, err := normalizeCmsConfig(cfg)
	if err != nil {
		return err
	}
	return s.saveConfig(normalized)
}

func (s *CmsService) saveConfig(cfg cmsConfig) error {
	normalized, err := normalizeCmsConfig(cfg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = normalized
	s.baseURL = normalized.BaseURL
	return s.writeConfig()
}

// SelectSite 切换当前生效站点。
func (s *CmsService) SelectSite(key string) error {
	key = strings.TrimSpace(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	site, ok := s.cfg.APISites[key]
	if !ok || site.Disabled {
		return fmt.Errorf("未知的 CMS 站点: %s", key)
	}
	s.cfg.ActiveSite = key
	s.cfg.BaseURL = site.API
	s.baseURL = site.API
	return s.writeConfig()
}

// ResetConfig 恢复默认站点地址。
func (s *CmsService) ResetConfig() error {
	return s.SaveConfig(cmsDefaultBaseURL)
}

func (s *CmsService) activeSite() (CmsSiteView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	site, ok := s.cfg.APISites[s.cfg.ActiveSite]
	if !ok {
		// 测试/旧配置可能直接构造 CmsService，只设置 baseURL。
		if s.baseURL == "" {
			return CmsSiteView{}, false
		}
		return CmsSiteView{Key: "default", Name: "默认站点", API: s.baseURL}, true
	}
	return CmsSiteView{
		Key: s.cfg.ActiveSite, Name: site.Name, API: site.API, Detail: site.Detail, Insecure: site.Insecure,
	}, !site.Disabled
}

func (s *CmsService) enabledSites() []CmsSiteView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.cfg.APISites))
	for key, site := range s.cfg.APISites {
		if !site.Disabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	sites := make([]CmsSiteView, 0, len(keys))
	for _, key := range keys {
		site := s.cfg.APISites[key]
		sites = append(sites, CmsSiteView{Key: key, Name: site.Name, API: site.API, Detail: site.Detail, Insecure: site.Insecure})
	}
	if len(sites) == 0 && s.baseURL != "" {
		sites = append(sites, CmsSiteView{Key: "default", Name: "默认站点", API: s.baseURL})
	}
	return sites
}

func (s *CmsService) cacheTTL() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cfg.CacheTime <= 0 {
		return cmsDefaultTTL
	}
	return time.Duration(s.cfg.CacheTime) * time.Second
}

func (s *CmsService) getCache() *cmsCache {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.cache = &cmsCache{}
	}
	return s.cache
}

func (s *CmsService) requestURL(site CmsSiteView, params url.Values) (string, error) {
	base, err := normalizeCmsBaseURL(site.API)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	// 保留用户可能在 URL 里自带的 token 等 query 参数。
	q := u.Query()
	for key, values := range params {
		for _, value := range values {
			q.Set(key, value)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (s *CmsService) fetch(ctx context.Context, site CmsSiteView, params url.Values) (*cmsRawList, error) {
	rawURL, err := s.requestURL(site, params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if site.Detail != "" {
		req.Header.Set("Referer", site.Detail+"/")
	}
	resp, err := cmsHTTPClient(s.client, site.Insecure).Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 CMS 站点失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("CMS 站点返回 HTTP %d", resp.StatusCode)
	}
	text, err := io.ReadAll(io.LimitReader(resp.Body, cmsMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("读取 CMS 响应失败: %w", err)
	}
	var out cmsRawList
	dec := json.NewDecoder(strings.NewReader(string(text)))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("解析 CMS 响应失败: %w", err)
	}
	if out.Code != 1 {
		return nil, fmt.Errorf("CMS 接口返回错误(%d): %s", out.Code, out.Msg)
	}
	for _, item := range out.List {
		trustCmsImageURL(cmsField(item, "vod_pic"), site.Detail)
	}
	return &out, nil
}

func (s *CmsService) cached(key string, build func() ([]byte, error)) ([]byte, error) {
	if body, ok := s.getCache().get(key, s.cacheTTL()); ok {
		return body, nil
	}
	body, err := build()
	if err != nil || len(body) == 0 {
		return body, err
	}
	s.getCache().put(key, body)
	return body, nil
}

// ListCategories 拉取分区树（class 字段随任意列表请求返回）。
func (s *CmsService) ListCategories() ([]CmsCategory, error) {
	site, ok := s.activeSite()
	if !ok {
		return nil, errors.New("没有可用的 CMS 站点")
	}
	key := "categories|" + site.Key
	raw, err := s.cached(key, func() ([]byte, error) {
		out, err := s.fetch(context.Background(), site, url.Values{"ac": {"list"}, "pagesize": {"1"}})
		if err != nil {
			return nil, err
		}
		categories := make([]CmsCategory, 0, len(out.Class))
		for _, item := range out.Class {
			id, name := cmsField(item, "type_id"), cmsField(item, "type_name")
			if id == "" || name == "" {
				continue
			}
			categories = append(categories, CmsCategory{ID: id, ParentID: cmsField(item, "type_pid"), Name: name})
		}
		if len(categories) == 0 {
			return nil, nil
		}
		return json.Marshal(categories)
	})
	if err != nil {
		return nil, err
	}
	var categories []CmsCategory
	if err := json.Unmarshal(raw, &categories); err != nil {
		return nil, err
	}
	return categories, nil
}

// ListVods 拉取一页影视列表；typeID="0"/"" 表示全部分区，keyword 非空时走搜索。
func (s *CmsService) ListVods(typeID string, page int, pageSize int, keyword string) (CmsVodPage, error) {
	return s.ListVodsFromSource(typeID, "", page, pageSize, keyword)
}

// ListVodsFromSource 从指定站点拉取一页列表；source 为空时用当前站点。
func (s *CmsService) ListVodsFromSource(typeID, source string, page, pageSize int, keyword string) (CmsVodPage, error) {
	site, ok := s.activeSite()
	if !ok {
		return CmsVodPage{}, errors.New("没有可用的 CMS 站点")
	}
	if source != "" {
		for _, candidate := range s.enabledSites() {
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
	params := url.Values{"ac": {"list"}, "pg": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(pageSize)}}
	if typeID != "" && typeID != "0" {
		params.Set("t", typeID)
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		params.Set("wd", keyword)
	}
	key := "list|" + site.Key + "|" + params.Encode()
	raw, err := s.cached(key, func() ([]byte, error) {
		out, err := s.fetch(context.Background(), site, params)
		if err != nil {
			return nil, err
		}
		items := make([]CmsVod, 0, len(out.List))
		for _, item := range out.List {
			vod := cmsVodFromMap(item)
			vod.Source, vod.SourceName = site.Key, site.Name
			items = append(items, vod)
		}
		if len(items) == 0 {
			return nil, nil
		}
		return json.Marshal(CmsVodPage{Items: items, Page: out.Page, PageCount: out.PageCount, Total: out.Total})
	})
	if err != nil {
		return CmsVodPage{}, err
	}
	var result CmsVodPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return CmsVodPage{}, err
	}
	return result, nil
}

// SearchAll 并行搜索所有启用的站点，按站点 + ID 去重。
func (s *CmsService) SearchAll(keyword string, page, pageSize int) (CmsVodPage, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return CmsVodPage{}, errors.New("缺少搜索关键词")
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > cmsMaxPageSize {
		pageSize = 20
	}
	sites := s.enabledSites()
	if len(sites) == 0 {
		return CmsVodPage{}, errors.New("没有可用的 CMS 站点")
	}
	parts := make([]string, 0, len(sites))
	for _, site := range sites {
		parts = append(parts, site.Key)
	}
	key := "search|" + strings.Join(parts, ",") + "|" + keyword + "|" + strconv.Itoa(page) + "|" + strconv.Itoa(pageSize)
	raw, err := s.cached(key, func() ([]byte, error) {
		pages := make([]CmsVodPage, len(sites))
		var wg sync.WaitGroup
		for i, site := range sites {
			wg.Add(1)
			go func(i int, site CmsSiteView) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), cmsSearchTimeout)
				defer cancel()
				params := url.Values{
					"ac": {"videolist"}, "wd": {keyword},
					"pg": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(pageSize)},
				}
				out, err := s.fetch(ctx, site, params)
				if err != nil {
					return
				}
				items := make([]CmsVod, 0, len(out.List))
				for _, item := range out.List {
					vod := cmsVodFromMap(item)
					vod.Source, vod.SourceName = site.Key, site.Name
					items = append(items, vod)
				}
				pages[i] = CmsVodPage{Items: items, Page: out.Page, PageCount: out.PageCount, Total: out.Total}
			}(i, site)
		}
		wg.Wait()

		seen := map[string]bool{}
		items := make([]CmsVod, 0, pageSize*len(sites))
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
		return json.Marshal(CmsVodPage{Items: items, Page: page, PageCount: pageCount, Total: total})
	})
	if err != nil {
		return CmsVodPage{}, err
	}
	var result CmsVodPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return CmsVodPage{}, err
	}
	return result, nil
}

var cmsYearRE = regexp.MustCompile(`(19|20)\d{2}`)

func cmsYear(raw string) string {
	return cmsYearRE.FindString(raw)
}

func findCmsRawByID(ctx context.Context, s *CmsService, site CmsSiteView, vodID, title string) (map[string]any, error) {
	if strings.TrimSpace(title) == "" {
		return nil, nil
	}
	out, err := s.fetch(ctx, site, url.Values{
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

// GetDetail 拉取详情并解析播放线路（$$$ 分隔线路，线路内 # 分隔集数）。
func (s *CmsService) GetDetail(vodID string) (CmsVodDetail, error) {
	return s.GetDetailWithSource(vodID, "", "")
}

// GetDetailWithSource 优先按 ID 取详情；失败时用标题搜索兜底，并从简介中提取 m3u8 线路。
func (s *CmsService) GetDetailWithSource(vodID, source, title string) (CmsVodDetail, error) {
	vodID = strings.TrimSpace(vodID)
	if vodID == "" {
		return CmsVodDetail{}, errors.New("缺少影片 ID")
	}
	site, ok := s.activeSite()
	if !ok {
		return CmsVodDetail{}, errors.New("没有可用的 CMS 站点")
	}
	for _, candidate := range s.enabledSites() {
		if source != "" && candidate.Key == source {
			site = candidate
			break
		}
	}
	key := "detail|" + site.Key + "|" + vodID
	raw, err := s.cached(key, func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), cmsDetailTimeout)
		defer cancel()
		out, err := s.fetch(ctx, site, url.Values{"ac": {"detail"}, "ids": {vodID}})
		if err == nil && len(out.List) == 0 && strings.TrimSpace(title) != "" {
			var fallback map[string]any
			fallback, err = findCmsRawByID(ctx, s, site, vodID, title)
			if err == nil && fallback != nil {
				out.List = []map[string]any{fallback}
			}
		}
		if err != nil {
			return nil, err
		}
		if len(out.List) == 0 {
			return nil, errors.New("影片不存在或已下架")
		}
		item := out.List[0]
		content := cleanCmsHTML(cmsField(item, "vod_content"))
		detail := CmsVodDetail{
			Vod:         cmsVodFromMap(item),
			Content:     content,
			PlaySources: parseCmsPlaySources(cmsField(item, "vod_play_from"), cmsField(item, "vod_play_url")),
		}
		if len(detail.PlaySources) == 0 {
			detail.PlaySources = cmsM3U8SourcesFromContent(content)
		}
		detail.Vod.Source, detail.Vod.SourceName = site.Key, site.Name
		return json.Marshal(detail)
	})
	if err != nil {
		return CmsVodDetail{}, err
	}
	var detail CmsVodDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return CmsVodDetail{}, err
	}
	return detail, nil
}

func cmsVodFromMap(item map[string]any) CmsVod {
	return CmsVod{
		ID:       cmsField(item, "vod_id"),
		Name:     cmsField(item, "vod_name"),
		Sub:      cmsField(item, "vod_sub"),
		Pic:      cmsField(item, "vod_pic"),
		Remarks:  cmsField(item, "vod_remarks"),
		Year:     cmsYear(cmsField(item, "vod_year")),
		Area:     cmsField(item, "vod_area"),
		Actor:    cmsField(item, "vod_actor"),
		Director: cmsField(item, "vod_director"),
		Class:    cmsField(item, "vod_class"),
		TypeID:   cmsField(item, "type_id"),
		TypeName: cmsField(item, "type_name"),
		Score:    cmsField(item, "vod_score"),
		PlayFrom: cmsField(item, "vod_play_from"),
		Time:     cmsField(item, "vod_time"),
	}
}

// cmsField 兼容上游把数字字段返回成 json.Number 或字符串两种形式。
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

func cmsM3U8SourcesFromContent(content string) []CmsPlaySource {
	matches := cmsM3U8RE.FindAllString(content, -1)
	if len(matches) == 0 {
		return []CmsPlaySource{}
	}
	seen := map[string]bool{}
	episodes := make([]CmsEpisode, 0, len(matches))
	for _, raw := range matches {
		link := strings.Trim(raw, "$\"',")
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		episodes = append(episodes, CmsEpisode{Name: fmt.Sprintf("第 %d 集", len(episodes)+1), URL: link})
	}
	return []CmsPlaySource{{Name: "视频内容", Episodes: episodes}}
}

// parseCmsPlaySources 解析 MacCMS 的播放串：
//
//	vod_play_from = "线路A$$$线路B"
//	vod_play_url  = "第1集$url1#第2集$url2$$$第1集$url3"
func parseCmsPlaySources(from, playURL string) []CmsPlaySource {
	if strings.TrimSpace(playURL) == "" {
		return []CmsPlaySource{}
	}
	names := strings.Split(from, "$$$")
	blocks := strings.Split(playURL, "$$$")
	sources := make([]CmsPlaySource, 0, len(blocks))
	for i, block := range blocks {
		name := "线路 1"
		if i < len(names) && strings.TrimSpace(names[i]) != "" {
			name = strings.TrimSpace(names[i])
		} else if i > 0 {
			name = fmt.Sprintf("线路 %d", i+1)
		}
		episodes := make([]CmsEpisode, 0, 8)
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
				epName = fmt.Sprintf("第 %d 集", len(episodes)+1)
			}
			episodes = append(episodes, CmsEpisode{Name: epName, URL: epURL})
		}
		if len(episodes) > 0 {
			sources = append(sources, CmsPlaySource{Name: name, Episodes: episodes})
		}
	}
	return sources
}
