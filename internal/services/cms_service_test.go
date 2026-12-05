package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dtv/internal/platforms/common"
)

func TestNormalizeCmsBaseURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		bad  bool
	}{
		{"  https://example.com/api.php/provide/vod/  ", "https://example.com/api.php/provide/vod", false},
		{"http://localhost:8080/api.php/provide/vod", "http://localhost:8080/api.php/provide/vod", false},
		{"", "", true},
		{"ftp://example.com/x", "", true},
		{"https://user:pass@example.com/x", "", true},
	}
	for _, c := range cases {
		got, err := normalizeCmsBaseURL(c.raw)
		if c.bad {
			if err == nil {
				t.Errorf("raw=%q: 期望错误，实际通过 (%q)", c.raw, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("raw=%q: got (%q, %v), want %q", c.raw, got, err, c.want)
		}
	}
}

func TestCmsServiceListAndDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("ac") {
		case "list":
			if q.Get("wd") != "" {
				if q.Get("wd") != "搜索词" {
					t.Errorf("wd = %q", q.Get("wd"))
				}
			}
			if q.Get("t") == "7" && q.Get("wd") != "" {
				t.Errorf("分类与搜索不应同时传: %v", q)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 1, "msg": "数据列表", "page": 2, "pagecount": 9, "total": 180,
				"class": []map[string]any{
					{"type_id": 1, "type_pid": 0, "type_name": "电影片"},
					{"type_id": 6, "type_pid": 1, "type_name": "动作片"},
				},
				"list": []map[string]any{
					{"vod_id": 42, "vod_name": "测试影片", "vod_pic": "https://img.example/a.jpg",
						"type_id": 6, "type_name": "动作片", "vod_year": "2024", "vod_remarks": "已完结"},
				},
			})
		case "detail":
			if q.Get("ids") != "42" {
				t.Errorf("ids = %q", q.Get("ids"))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 1, "msg": "数据列表",
				"list": []map[string]any{{
					"vod_id": 42, "vod_name": "测试影片", "vod_content": "简介内容",
					"vod_play_from": "线路A$$$线路B",
					"vod_play_url":  "第1集$https://a.example/1.m3u8#第2集$https://a.example/2.m3u8$$$完整版$https://b.example/full.mp4",
				}},
			})
		default:
			http.Error(w, "bad ac", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	s := &CmsService{client: common.NewHttpClient(), baseURL: server.URL}

	categories, err := s.ListCategories()
	if err != nil {
		t.Fatalf("ListCategories: %v", err)
	}
	if len(categories) != 2 || categories[0].Name != "电影片" || categories[1].ParentID != "1" {
		t.Fatalf("categories = %+v", categories)
	}

	page, err := s.ListVods("6", 2, 20, "")
	if err != nil {
		t.Fatalf("ListVods: %v", err)
	}
	if page.Page != 2 || page.Total != 180 || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	if page.Items[0].ID != "42" || page.Items[0].TypeName != "动作片" {
		t.Fatalf("item = %+v", page.Items[0])
	}

	if _, err := s.ListVods("0", 1, 20, "搜索词"); err != nil {
		t.Fatalf("ListVods keyword: %v", err)
	}

	detail, err := s.GetDetail("42")
	if err != nil {
		t.Fatalf("GetDetail: %v", err)
	}
	if detail.Content != "简介内容" || len(detail.PlaySources) != 2 {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.PlaySources[0].Episodes) != 2 || detail.PlaySources[0].Episodes[1].Name != "第2集" {
		t.Fatalf("source0 = %+v", detail.PlaySources[0])
	}
	if detail.PlaySources[1].Name != "线路B" || detail.PlaySources[1].Episodes[0].URL != "https://b.example/full.mp4" {
		t.Fatalf("source1 = %+v", detail.PlaySources[1])
	}
}

func TestCmsServiceErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1001,"msg":"参数错误"}`))
	}))
	defer server.Close()
	s := &CmsService{client: common.NewHttpClient(), baseURL: server.URL}
	if _, err := s.ListVods("0", 1, 20, ""); err == nil || !strings.Contains(err.Error(), "参数错误") {
		t.Fatalf("err = %v", err)
	}
}

// 多站点配置归一化：重复 API 去重、停用站点识别、兼容旧 baseURL。
func TestCmsMultiSiteConfigNormalization(t *testing.T) {
	cfg, err := normalizeCmsConfig(cmsConfig{
		CacheTime: 3600,
		APISites: map[string]cmsSite{
			"site-a": {Name: "A", API: "https://a.example/api.php/provide/vod/"},
			"site-b": {Name: "B", API: "https://a.example/api.php/provide/vod/"},
			"site-c": {Name: "C", API: "https://c.example/api.php/provide/vod/"},
			"bad":    {Name: "bad", API: "ftp://bad.example"},
		},
		ActiveSite: "site-c",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.APISites) != 2 || cfg.ActiveSite != "site-c" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if cfg.CacheTime != 3600 || cfg.BaseURL != "https://c.example/api.php/provide/vod" {
		t.Fatalf("normalized = %+v", cfg)
	}

	legacy, err := normalizeCmsConfig(cmsConfig{BaseURL: "https://legacy.example/api.php/provide/vod/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy.APISites) != 1 || legacy.BaseURL != "https://legacy.example/api.php/provide/vod" {
		t.Fatalf("legacy = %+v", legacy)
	}
}

// 并行全源搜索：一个站点挂掉不影响其它站点，且按 source+id 去重。
func TestCmsSearchAllAggregatesSites(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 1, "page": 1, "pagecount": 3, "total": 1,
			"list": []map[string]any{{"vod_id": 7, "vod_name": "共同影片"}},
		})
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer bad.Close()

	s := &CmsService{
		client: common.NewHttpClient(), cache: &cmsCache{},
		cfg: cmsConfig{
			CacheTime: 1, ActiveSite: "good",
			APISites: map[string]cmsSite{
				"good": {Name: "好站", API: good.URL},
				"bad":  {Name: "坏站", API: bad.URL},
			},
		},
		baseURL: good.URL,
	}
	result, err := s.SearchAll("测试", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].Source != "good" || result.Total != 1 {
		t.Fatalf("result = %+v", result)
	}
}

// 详情兜底：detail 返回空列表时按标题搜索补详情，并从简介提取 m3u8 线路。
func TestCmsDetailFallbackAndM3U8(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("ac") == "detail" {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "list": []map[string]any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 1,
			"list": []map[string]any{{
				"vod_id": 99, "vod_name": "兜底影片",
				"vod_content": "<p>在线播放 https://cdn.example/v/99.m3u8</p>",
			}},
		})
	}))
	defer server.Close()

	s := &CmsService{
		client: common.NewHttpClient(), cache: &cmsCache{},
		cfg: cmsConfig{
			CacheTime: 1, ActiveSite: "default",
			APISites: map[string]cmsSite{"default": {Name: "默认", API: server.URL}},
		},
		baseURL: server.URL,
	}
	detail, err := s.GetDetailWithSource("99", "", "兜底影片")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Vod.Name != "兜底影片" || detail.Content != "在线播放 https://cdn.example/v/99.m3u8" {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.PlaySources) != 1 || detail.PlaySources[0].Episodes[0].URL != "https://cdn.example/v/99.m3u8" {
		t.Fatalf("sources = %+v", detail.PlaySources)
	}
}

// CMS 海报域名在接口返回后被临时信任，且内网地址永远不允许。
func TestCmsImageHostTrust(t *testing.T) {
	trustCmsImageURL("https://poster.example.com/a.jpg", "https://site.example")
	if !isCmsImageHost("poster.example.com") {
		t.Fatal("CMS poster host should be trusted")
	}
	if !isPrivateImageHost("127.0.0.1") || !isPrivateImageHost("10.0.0.8") {
		t.Fatal("private host should be rejected")
	}
	if _, err := normalizeRemoteImageURL("http://127.0.0.1/poster.jpg"); err == nil {
		t.Fatal("private image URL should be rejected")
	}
}

// 自签名站点只有显式 insecure=true 时才能访问，默认仍严格校验。
func TestCmsInsecureSiteTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 1, "page": 1, "pagecount": 1, "total": 1,
			"list": []map[string]any{{"vod_id": 1, "vod_name": "自签名站点影片"}},
		})
	}))
	defer server.Close()

	site := CmsSiteView{Key: "self-signed", Name: "自签名", API: server.URL}
	s := &CmsService{client: common.NewHttpClient(), cache: &cmsCache{}}

	if _, err := s.fetch(context.Background(), site, url.Values{"ac": {"list"}}); err == nil {
		t.Fatal("self-signed site should fail with default TLS verification")
	}
	site.Insecure = true
	out, err := s.fetch(context.Background(), site, url.Values{"ac": {"list"}})
	if err != nil || len(out.List) != 1 {
		t.Fatalf("insecure fetch: out=%+v err=%v", out, err)
	}
}
