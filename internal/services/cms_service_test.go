package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
