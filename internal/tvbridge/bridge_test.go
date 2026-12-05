package tvbridge

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type fakeDanmaku struct {
	started []string
	stopped []uint64
	handle  uint64
}

func (f *fakeDanmaku) Start(room string) (uint64, error) {
	f.handle++
	f.started = append(f.started, room)
	return f.handle, nil
}

func (f *fakeDanmaku) StopToken(handle uint64) bool {
	f.stopped = append(f.stopped, handle)
	return true
}

func TestBridgeStartsAndServesStaticAndAPI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>DTV TV</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := New()
	if err := b.SetAssetDir(dir); err != nil {
		t.Fatal(err)
	}
	port, err := b.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	resp, err := http.Get(base + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	var health map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	if health["ok"] != true {
		t.Fatalf("health payload = %v", health)
	}

	resp2, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	body, err := io.ReadAll(resp2.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "<h1>DTV TV</h1>" {
		t.Fatalf("index.html = %q", body)
	}

	// Unknown API paths must not be swallowed by the SPA fallback.
	resp3, err := http.Get(base + "/api/nope")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown API status = %d", resp3.StatusCode)
	}
}

func TestBridgeCORS(t *testing.T) {
	b := New()
	port, err := b.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	req, _ := http.NewRequest(http.MethodOptions, fmt.Sprintf("http://127.0.0.1:%d/api/list", port), nil)
	req.Header.Set("Origin", "http://127.0.0.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("CORS header = %q", got)
	}
}

func TestDanmakuOnlyOneRoomIsActive(t *testing.T) {
	b := New()
	fake := &fakeDanmaku{}
	b.danmaku["douyu"] = fake

	if err := b.startDanmaku("douyu", "100"); err != nil {
		t.Fatal(err)
	}
	if err := b.startDanmaku("douyu", "100"); err != nil {
		t.Fatal(err)
	}
	if len(fake.started) != 1 {
		t.Fatalf("duplicate start: %v", fake.started)
	}
	if err := b.startDanmaku("douyu", "200"); err != nil {
		t.Fatal(err)
	}
	if len(fake.started) != 2 || len(fake.stopped) != 1 {
		t.Fatalf("starts=%v stops=%v", fake.started, fake.stopped)
	}
	b.stopDanmaku("douyu|200")
	if len(fake.stopped) != 2 {
		t.Fatalf("stops=%v", fake.stopped)
	}
}

func TestImageProxyRejectsUnknownHosts(t *testing.T) {
	if err := validateImageURL("https://evil.example/a.png"); err == nil {
		t.Fatal("expected unknown host to be rejected")
	}
	if err := validateImageURL("https://i0.hdslb.com/bfs/live/a.jpg"); err != nil {
		t.Fatalf("bilibili CDN rejected: %v", err)
	}
}

func TestImageProxyAllowsCmsPosterHost(t *testing.T) {
	const poster = "https://p.lzp261118.com/upload/vod/20260106-1/poster.jpg"
	trustCmsImageURL(poster)
	if err := validateImageURL(poster); err != nil {
		t.Fatalf("CMS poster host rejected: %v", err)
	}
	trustCmsImageURL("http://127.0.0.1/poster.jpg")
	if err := validateImageURL("http://127.0.0.1/poster.jpg"); err == nil {
		t.Fatal("expected private image host to stay rejected")
	}
}
