package tvbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dtv/internal/platforms/common"
)

func TestNormalizeCmsConfigImport(t *testing.T) {
	cfg, err := normalizeCmsConfig(cmsConfig{
		CacheTime: 7200,
		APISites: map[string]cmsSite{
			"A One": {Name: "A", API: "https://a.example/api.php/provide/vod/"},
			"dup":   {Name: "Dup", API: "https://a.example/api.php/provide/vod"},
			"bad":   {Name: "Bad", API: "ftp://bad.example/vod"},
			"":      {Name: "Host", API: "https://b.example/vod"},
		},
		CustomCategories: []cmsCustomCategory{
			{Type: "movie", Query: "华语"},
			{Type: "movie", Query: "华语"},
			{Type: "unknown", Query: "ignored"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.APISites) != 2 {
		t.Fatalf("sites = %v, want 2 unique sites", cfg.APISites)
	}
	if _, ok := cfg.APISites["a-one"]; !ok {
		t.Fatalf("normalized key missing: %v", cfg.APISites)
	}
	if _, ok := cfg.APISites["b-example"]; !ok {
		t.Fatalf("host-derived key missing: %v", cfg.APISites)
	}
	if cfg.ActiveSite != "a-one" {
		t.Fatalf("active site = %q", cfg.ActiveSite)
	}
	if len(cfg.CustomCategories) != 1 || cfg.CustomCategories[0].Name != "华语" {
		t.Fatalf("custom categories = %v", cfg.CustomCategories)
	}
}

func cmsTestClient(t *testing.T, sites map[string]cmsSite) *cmsClient {
	t.Helper()
	cfg, err := normalizeCmsConfig(cmsConfig{APISites: sites})
	if err != nil {
		t.Fatal(err)
	}
	return &cmsClient{client: common.NewHttpClient(), cache: newCmsCache(), cfg: cfg}
}

func TestCmsSearchAggregatesSourcesAndCaches(t *testing.T) {
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":1,"pagecount":3,"total":20,"list":[
			{"vod_id":"1","vod_name":"A1","vod_pic":"https://img.example/a.jpg"},
			{"vod_id":"1","vod_name":"A1 duplicate"},
			{"vod_id":"2","vod_name":"A2"}
		]}`)
	}))
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":1,"pagecount":2,"total":5,"list":[
			{"vod_id":"1","vod_name":"B1"}
		]}`)
	}))
	c := cmsTestClient(t, map[string]cmsSite{
		"a": {Name: "A", API: serverA.URL},
		"b": {Name: "B", API: serverB.URL},
	})

	page, err := c.searchAllWithContext(context.Background(), "test", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3 (dedup within a source, keep across sources)", len(page.Items))
	}
	if page.PageCount != 3 || page.Total != 25 {
		t.Fatalf("pageCount=%d total=%d", page.PageCount, page.Total)
	}
	sources := map[string]bool{}
	for _, item := range page.Items {
		sources[item.Source] = true
	}
	if !sources["a"] || !sources["b"] {
		t.Fatalf("sources = %v", sources)
	}

	// A cached response must survive both upstreams going away.
	serverA.Close()
	serverB.Close()
	cached, err := c.searchAllWithContext(context.Background(), "test", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(cached.Items) != 3 {
		t.Fatalf("cached items = %d", len(cached.Items))
	}
}

func TestCmsSearchTimeoutDoesNotFailOtherSources(t *testing.T) {
	old := cmsSearchTimeout
	cmsSearchTimeout = 120 * time.Millisecond
	t.Cleanup(func() { cmsSearchTimeout = old })

	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":1,"list":[{"vod_id":"1","vod_name":"fast"}]}`)
	}))
	defer fast.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		fmt.Fprint(w, `{"code":1,"list":[{"vod_id":"2","vod_name":"slow"}]}`)
	}))
	defer slow.Close()
	c := cmsTestClient(t, map[string]cmsSite{
		"fast": {Name: "Fast", API: fast.URL},
		"slow": {Name: "Slow", API: slow.URL},
	})

	page, err := c.searchAllWithContext(context.Background(), "test", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Source != "fast" {
		t.Fatalf("items = %+v, want only the fast source", page.Items)
	}
}

func TestCmsDetailFallsBackToTitleAndContentM3U8(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ac") == "detail" {
			fmt.Fprint(w, `{"code":1,"list":[]}`)
			return
		}
		fmt.Fprint(w, `{"code":1,"list":[{
			"vod_id":"123","vod_name":"Title","vod_year":"2024",
			"vod_content":"<p>简介 $https://media.example/v/index.m3u8</p>"
		}]}`)
	}))
	defer server.Close()
	c := cmsTestClient(t, map[string]cmsSite{"a": {Name: "A", API: server.URL}})

	detail, err := c.detailWithContext(context.Background(), "123", "", "Title")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Vod.ID != "123" || detail.Vod.Year != "2024" {
		t.Fatalf("vod = %+v", detail.Vod)
	}
	if strings.Contains(detail.Content, "<p>") || !strings.Contains(detail.Content, "简介") {
		t.Fatalf("content = %q", detail.Content)
	}
	if len(detail.PlaySources) != 1 || len(detail.PlaySources[0].Episodes) != 1 {
		t.Fatalf("playSources = %+v", detail.PlaySources)
	}
	if got := detail.PlaySources[0].Episodes[0].URL; got != "https://media.example/v/index.m3u8" {
		t.Fatalf("episode URL = %q", got)
	}
}

func TestParseCmsPlaySourcesPrefersPlayableURLs(t *testing.T) {
	sources := parseCmsPlaySources(
		"线路1$$$线路2",
		"第1集$https://x.example/a.m3u8#第2集$https://x.example/b.mp4#第3集$https://x.example/c.flv$$$第1集$https://x.example/d.m3u8",
	)
	if len(sources) != 2 {
		t.Fatalf("sources = %+v", sources)
	}
	if len(sources[0].Episodes) != 2 || len(sources[1].Episodes) != 1 {
		t.Fatalf("episodes = %+v", sources)
	}
	for _, source := range sources {
		for _, episode := range source.Episodes {
			if strings.Contains(episode.URL, "c.flv") {
				t.Fatalf("unplayable URL kept: %q", episode.URL)
			}
		}
	}
}

func TestCmsHTTPConfigAndSearchHandlers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":1,"list":[{"vod_id":"42","vod_name":"Test Movie"}]}`)
	}))
	defer server.Close()

	b := New()
	port, err := b.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	payload := fmt.Sprintf(`{"api_site":{"test":{"name":"Test","api":%q}}}`, server.URL)
	resp, err := http.Post(base+"/api/cms/config", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("config POST status = %d", resp.StatusCode)
	}
	var cfg cmsConfigView
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites) != 1 || cfg.Sites[0].Key != "test" || cfg.SiteKey != "test" {
		t.Fatalf("config = %+v", cfg)
	}

	searchResp, err := http.Get(base + "/api/cms/search?keyword=movie&page=1")
	if err != nil {
		t.Fatal(err)
	}
	defer searchResp.Body.Close()
	if searchResp.StatusCode != http.StatusOK {
		t.Fatalf("search status = %d", searchResp.StatusCode)
	}
	var page cmsVodPage
	if err := json.NewDecoder(searchResp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "42" || page.Items[0].Source != "test" {
		t.Fatalf("search page = %+v", page)
	}
}

func TestValidateImageURLRejectsPrivateIP(t *testing.T) {
	if err := validateImageURL("http://127.0.0.1/secret.jpg"); err == nil {
		t.Fatal("expected loopback image URL to be rejected")
	}
	if err := validateImageURL("http://192.168.1.10/secret.jpg"); err == nil {
		t.Fatal("expected private image URL to be rejected")
	}
}
