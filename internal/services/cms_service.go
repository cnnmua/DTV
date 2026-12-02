// Package services 是 Go 业务逻辑与前端之间的 IPC 边界。
package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"dtv/internal/appdirs"
	"dtv/internal/platforms/common"
)

// CMS 点播服务的默认站点：MacCMS10 的 Provide 采集接口。
// 用户可以在 UI 里改成任意兼容 MacCMS v10 的站点地址。
const (
	cmsDefaultBaseURL = "https://lzzyapi.com/api.php/provide/vod/"
	cmsConfigName     = "cms.json"
	cmsMaxPageSize    = 100
)

var (
	errCmsNoBaseURL = errors.New("CMS 站点地址为空")
	errCmsBadURL    = errors.New("CMS 站点地址必须是 http/https URL")
)

// CmsConfig 是 CMS 站点配置（持久化到 %APPDATA%\DTV\cms.json）。
type CmsConfig struct {
	BaseURL string `json:"baseURL"`
}

// CmsCategory 是 MacCMS 的分区（class.type_pid=0 为一级，其余为子分区）。
type CmsCategory struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
	Name     string `json:"name"`
}

// CmsVod 是影视卡片/详情共用的归一化字段。
type CmsVod struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Sub      string `json:"sub"`
	Pic      string `json:"pic"`
	Remarks  string `json:"remarks"`
	Year     string `json:"year"`
	Area     string `json:"area"`
	Actor    string `json:"actor"`
	Director string `json:"director"`
	Class    string `json:"class"`
	TypeID   string `json:"typeId"`
	TypeName string `json:"typeName"`
	Score    string `json:"score"`
	PlayFrom string `json:"playFrom"`
	Time     string `json:"time"`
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

// CmsService 代理 MacCMS 的 Provide 接口并把字段归一化为前端模型。
//
// 注意：Provide 接口是采集/对接用的老格式，返回顶层 code/page/pagecount/
// total/list/class，和模块接口（/api.php/vod/get_list，info 包裹）不同；
// 因此这里单独解析，不与其它平台共用。
type CmsService struct {
	mu      sync.RWMutex
	baseURL string
	client  *common.HttpClient
}

// NewCmsService 创建服务并读取已保存的站点配置。
func NewCmsService() *CmsService {
	s := &CmsService{client: common.NewHttpClient(), baseURL: cmsDefaultBaseURL}
	s.loadConfig()
	return s
}

func (s *CmsService) configPath() string {
	return filepath.Join(appdirs.Ensure(appdirs.ConfigDir()), cmsConfigName)
}

func (s *CmsService) loadConfig() {
	data, err := os.ReadFile(s.configPath())
	if err != nil {
		return
	}
	var cfg CmsConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return
	}
	if base, err := normalizeCmsBaseURL(cfg.BaseURL); err == nil {
		s.baseURL = base
	}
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

// GetConfig 返回当前生效的 CMS 站点地址。
func (s *CmsService) GetConfig() CmsConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CmsConfig{BaseURL: s.baseURL}
}

// SaveConfig 校验并持久化站点地址，同时立即生效。
func (s *CmsService) SaveConfig(baseURL string) error {
	base, err := normalizeCmsBaseURL(baseURL)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(CmsConfig{BaseURL: base}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.configPath(), data, 0o644); err != nil {
		return fmt.Errorf("保存 CMS 配置失败: %w", err)
	}
	s.mu.Lock()
	s.baseURL = base
	s.mu.Unlock()
	return nil
}

// ResetConfig 恢复默认站点地址。
func (s *CmsService) ResetConfig() error {
	return s.SaveConfig(cmsDefaultBaseURL)
}

func (s *CmsService) requestURL(params url.Values) (string, error) {
	s.mu.RLock()
	base := s.baseURL
	s.mu.RUnlock()
	base, err := normalizeCmsBaseURL(base)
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

// cmsRawList 是 Provide 接口的原始响应（list/class 用 map 容忍字段类型差异）。
type cmsRawList struct {
	Code      int              `json:"code"`
	Msg       string           `json:"msg"`
	Page      int              `json:"page"`
	PageCount int              `json:"pagecount"`
	Total     int              `json:"total"`
	List      []map[string]any `json:"list"`
	Class     []map[string]any `json:"class"`
}

func (s *CmsService) fetch(params url.Values) (*cmsRawList, error) {
	rawURL, err := s.requestURL(params)
	if err != nil {
		return nil, err
	}
	text, err := s.client.GetText(rawURL, map[string]string{
		"Accept": "application/json, text/plain, */*",
	})
	if err != nil {
		return nil, fmt.Errorf("请求 CMS 站点失败: %w", err)
	}
	var out cmsRawList
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("解析 CMS 响应失败: %w", err)
	}
	if out.Code != 1 {
		return nil, fmt.Errorf("CMS 接口返回错误(%d): %s", out.Code, out.Msg)
	}
	return &out, nil
}

// ListCategories 拉取分区树（class 字段随任意列表请求返回）。
func (s *CmsService) ListCategories() ([]CmsCategory, error) {
	params := url.Values{}
	params.Set("ac", "list")
	params.Set("pagesize", "1")
	out, err := s.fetch(params)
	if err != nil {
		return nil, err
	}
	categories := make([]CmsCategory, 0, len(out.Class))
	for _, item := range out.Class {
		id := cmsField(item, "type_id")
		name := cmsField(item, "type_name")
		if id == "" || name == "" {
			continue
		}
		categories = append(categories, CmsCategory{
			ID:       id,
			ParentID: cmsField(item, "type_pid"),
			Name:     name,
		})
	}
	return categories, nil
}

// ListVods 拉取一页影视列表；typeID="0"/"" 表示全部分区，keyword 非空时走搜索。
func (s *CmsService) ListVods(typeID string, page int, pageSize int, keyword string) (CmsVodPage, error) {
	params := url.Values{}
	params.Set("ac", "list")
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > cmsMaxPageSize {
		pageSize = 20
	}
	params.Set("pg", strconv.Itoa(page))
	params.Set("pagesize", strconv.Itoa(pageSize))
	if typeID != "" && typeID != "0" {
		params.Set("t", typeID)
	}
	if strings.TrimSpace(keyword) != "" {
		params.Set("wd", strings.TrimSpace(keyword))
	}
	out, err := s.fetch(params)
	if err != nil {
		return CmsVodPage{}, err
	}
	items := make([]CmsVod, 0, len(out.List))
	for _, item := range out.List {
		items = append(items, cmsVodFromMap(item))
	}
	return CmsVodPage{
		Items:     items,
		Page:      out.Page,
		PageCount: out.PageCount,
		Total:     out.Total,
	}, nil
}

// GetDetail 拉取详情并解析播放线路（$$$ 分隔线路，线路内 # 分隔集数）。
func (s *CmsService) GetDetail(vodID string) (CmsVodDetail, error) {
	id := strings.TrimSpace(vodID)
	if id == "" {
		return CmsVodDetail{}, errors.New("缺少影片 ID")
	}
	params := url.Values{}
	params.Set("ac", "detail")
	params.Set("ids", id)
	out, err := s.fetch(params)
	if err != nil {
		return CmsVodDetail{}, err
	}
	if len(out.List) == 0 {
		return CmsVodDetail{}, errors.New("影片不存在或已下架")
	}
	item := out.List[0]
	return CmsVodDetail{
		Vod:         cmsVodFromMap(item),
		Content:     cmsField(item, "vod_content"),
		PlaySources: parseCmsPlaySources(cmsField(item, "vod_play_from"), cmsField(item, "vod_play_url")),
	}, nil
}

func cmsVodFromMap(item map[string]any) CmsVod {
	return CmsVod{
		ID:       cmsField(item, "vod_id"),
		Name:     cmsField(item, "vod_name"),
		Sub:      cmsField(item, "vod_sub"),
		Pic:      cmsField(item, "vod_pic"),
		Remarks:  cmsField(item, "vod_remarks"),
		Year:     cmsField(item, "vod_year"),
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
		for _, part := range strings.Split(block, "#") {
			pair := strings.SplitN(strings.TrimSpace(part), "$", 2)
			if len(pair) != 2 {
				continue
			}
			epName := strings.TrimSpace(pair[0])
			epURL := strings.TrimSpace(pair[1])
			if epURL == "" {
				continue
			}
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
