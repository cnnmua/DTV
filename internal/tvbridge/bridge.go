// Package tvbridge exposes DTV's existing Go platform logic over a small JSON
// HTTP API. It is intentionally free of Wails dependencies so the same code can
// be compiled for desktop tooling and bound into an Android TV app with
// gomobile.
package tvbridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"dtv/internal/platforms/bilibili"
	"dtv/internal/platforms/common"
	"dtv/internal/platforms/douyin"
	"dtv/internal/platforms/douyu"
	"dtv/internal/platforms/huya"
)

const version = "0.1.0"

// platformAPI is the subset shared by all four live platforms.
type platformAPI interface {
	FetchCategories() ([]common.CategoryGroup, error)
	FetchLiveList(string, int, int) (common.StreamerPage, error)
	GetStreamInfo(string, string) (*common.StreamInfo, error)
	GetStreamURL(string, string, string) (string, error)
}

// apiWrapper adapts clients whose category list is a package-level function.
type apiWrapper struct {
	categories func() ([]common.CategoryGroup, error)
	list       func(string, int, int) (common.StreamerPage, error)
	info       func(string, string) (*common.StreamInfo, error)
	url        func(string, string, string) (string, error)
}

func (w *apiWrapper) FetchCategories() ([]common.CategoryGroup, error) {
	return w.categories()
}

func (w *apiWrapper) FetchLiveList(category string, page, limit int) (common.StreamerPage, error) {
	return w.list(category, page, limit)
}

func (w *apiWrapper) GetStreamInfo(roomID, line string) (*common.StreamInfo, error) {
	return w.info(roomID, line)
}

func (w *apiWrapper) GetStreamURL(roomID, quality, line string) (string, error) {
	return w.url(roomID, quality, line)
}

type danmakuStarter interface {
	Start(string) (uint64, error)
	StopToken(uint64) bool
}

type danmakuSession struct {
	handle uint64
	stop   func(uint64) bool
}

type wsClient struct {
	conn    *websocket.Conn
	roomKey string
	ch      chan []byte
}

// Bridge owns the local HTTP server, platform clients and danmaku sessions.
type Bridge struct {
	mu       sync.Mutex
	server   *http.Server
	listener net.Listener
	port     int
	assetDir string
	token    string

	apis     map[string]platformAPI
	douyu    *douyu.Client
	huya     *huya.Client
	douyin   *douyin.Client
	bilibili *bilibili.Client
	danmaku  map[string]danmakuStarter
	cms      *cmsClient
	images   *imageProxy

	dmMu     sync.Mutex
	sessions map[string]danmakuSession

	wsMu    sync.RWMutex
	clients map[*wsClient]struct{}
}

// New creates a bridge with all four platforms wired to one danmaku hub, so
// switching rooms always stops the previous subscription exactly once.
func New() *Bridge {
	b := &Bridge{
		apis:     map[string]platformAPI{},
		danmaku:  map[string]danmakuStarter{},
		sessions: map[string]danmakuSession{},
		clients:  map[*wsClient]struct{}{},
		assetDir: ".",
		cms:      newCmsClient(),
		images:   newImageProxy(),
	}
	hub := common.NewDanmakuHub()
	emit := func(name string, payload any) {
		if name != common.EventDanmakuMessage {
			return
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			log.Printf("[tvbridge] marshal danmaku: %v", err)
			return
		}
		b.broadcast(raw)
	}

	b.douyu = douyu.NewClient()
	b.apis["douyu"] = &apiWrapper{
		categories: b.douyu.FetchCategories,
		list:       b.douyu.FetchLiveList,
		info:       b.douyu.StreamInfo,
		url:        b.douyu.StreamURL,
	}
	b.huya = huya.NewClient()
	b.apis["huya"] = &apiWrapper{
		categories: huya.FetchCategories,
		list:       b.huya.FetchLiveList,
		info:       b.huya.StreamInfo,
		url:        b.huya.StreamURL,
	}
	b.douyin = douyin.NewClient()
	b.apis["douyin"] = &apiWrapper{
		categories: douyin.FetchCategories,
		list:       b.douyin.FetchLiveList,
		info:       b.douyin.StreamInfo,
		url:        b.douyin.StreamURL,
	}
	b.bilibili = bilibili.NewClient()
	b.apis["bilibili"] = &apiWrapper{
		categories: bilibili.FetchCategories,
		list:       b.bilibili.FetchLiveList,
		info:       b.bilibili.StreamInfo,
		url:        b.bilibili.StreamURL,
	}

	b.danmaku["douyu"] = douyu.NewDanmakuManager(emit, hub)
	b.danmaku["huya"] = huya.NewDanmakuManager(emit, hub)
	b.danmaku["douyin"] = douyin.NewDanmakuManager(emit, hub)
	b.danmaku["bilibili"] = bilibili.NewDanmakuManager(emit, hub)
	return b
}

// SetAssetDir points the HTTP server at the directory holding the TV web UI.
func (b *Bridge) SetAssetDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("asset dir is empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", abs)
	}
	b.mu.Lock()
	b.assetDir = abs
	b.mu.Unlock()
	return nil
}

// SetEnv lets the Android host point Go's os.UserConfigDir / os.UserCacheDir
// at an app-writable directory before the first request is served.
func SetEnv(key, value string) error {
	return os.Setenv(key, value)
}

// Start listens on 127.0.0.1. port=0 picks a free port; the actual port is
// returned so the caller can point a WebView at it.
func (b *Bridge) Start(port int) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server != nil {
		return b.port, nil
	}
	if port < 0 {
		port = 0
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return 0, fmt.Errorf("listen: %w", err)
	}
	if b.token == "" {
		b.token = randomToken()
	}
	srv := &http.Server{
		Handler:           withCORS(b.routes()),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	b.server = srv
	b.listener = ln
	b.port = ln.Addr().(*net.TCPAddr).Port
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[tvbridge] server stopped: %v", err)
		}
	}()
	return b.port, nil
}

// BoundPort returns 0 when the bridge has not been started.
func (b *Bridge) BoundPort() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.port
}

// Stop shuts down the server and all platform subscriptions.
func (b *Bridge) Stop() error {
	b.mu.Lock()
	srv := b.server
	b.server = nil
	b.mu.Unlock()

	b.wsMu.Lock()
	for client := range b.clients {
		_ = client.conn.Close(websocket.StatusNormalClosure, "shutdown")
	}
	b.clients = map[*wsClient]struct{}{}
	b.wsMu.Unlock()

	b.dmMu.Lock()
	for key, session := range b.sessions {
		if session.stop != nil {
			session.stop(session.handle)
		}
		delete(b.sessions, key)
	}
	b.dmMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return nil
}

// Version returns the bridge protocol version.
func Version() string { return version }

func (b *Bridge) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": version})
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version":    version,
			"platforms":  []string{"douyu", "huya", "douyin", "bilibili"},
			"imageToken": b.imageToken(),
		})
	})
	mux.HandleFunc("/api/categories", b.handleCategories)
	mux.HandleFunc("/api/list", b.handleList)
	mux.HandleFunc("/api/search", b.handleSearch)
	mux.HandleFunc("/api/room", b.handleRoom)
	mux.HandleFunc("/api/stream", b.handleStream)
	mux.HandleFunc("/api/danmaku", b.handleDanmaku)
	mux.HandleFunc("/api/cms/config", b.handleCmsConfig)
	mux.HandleFunc("/api/cms/categories", b.handleCmsCategories)
	mux.HandleFunc("/api/cms/list", b.handleCmsList)
	mux.HandleFunc("/api/cms/search", b.handleCmsSearch)
	mux.HandleFunc("/api/cms/detail", b.handleCmsDetail)
	mux.HandleFunc("/api/image", b.handleImage)
	mux.HandleFunc("/", b.handleStatic)
	return mux
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func (b *Bridge) apiFor(platform string) (platformAPI, error) {
	api, ok := b.apis[strings.ToLower(strings.TrimSpace(platform))]
	if !ok {
		return nil, fmt.Errorf("unsupported platform: %s", platform)
	}
	return api, nil
}

func defaultCategory(platform string, groups []common.CategoryGroup) string {
	for _, group := range groups {
		for _, category := range group.Categories {
			if category.ID != "" {
				return category.ID
			}
		}
	}
	// Static fallbacks for platforms whose category endpoint is cached offline.
	switch platform {
	case "bilibili":
		return "2_86"
	case "huya":
		return "1"
	case "douyin":
		return "1_1"
	default:
		return ""
	}
}

func (b *Bridge) handleCategories(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	if platform == "douyu" {
		groups, err := b.douyu.FetchCategories()
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, groups)
		return
	}
	api, err := b.apiFor(platform)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	groups, err := api.FetchCategories()
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (b *Bridge) handleList(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	api, err := b.apiFor(platform)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	category := r.URL.Query().Get("category")
	page := queryInt(r, "page", 1)
	limit := queryInt(r, "limit", 20)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 60 {
		limit = 20
	}
	if strings.TrimSpace(category) == "" {
		groups, err := api.FetchCategories()
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		category = defaultCategory(platform, groups)
	}
	result, err := api.FetchLiveList(category, page, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (b *Bridge) handleSearch(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
	if keyword == "" {
		writeJSON(w, http.StatusOK, []common.SearchHit{})
		return
	}
	if platform == "douyin" {
		room, err := b.douyin.Streamer(keyword)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, []common.SearchHit{{
			ID: room.ID, Nickname: room.Nickname, Title: room.Title,
			Avatar: room.Avatar, IsLive: room.IsLive,
		}})
		return
	}
	var (
		hits []common.SearchHit
		err  error
	)
	switch platform {
	case "douyu":
		hits, err = b.douyu.SearchAnchor(keyword, 1, 20)
	case "huya":
		hits, err = b.huya.SearchAnchor(keyword, 1, 20)
	case "bilibili":
		hits, err = b.bilibili.SearchRoom(keyword, 1, 20)
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported platform: %s", platform))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

func (b *Bridge) handleRoom(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	roomID := r.URL.Query().Get("roomId")
	if strings.TrimSpace(roomID) == "" {
		writeError(w, http.StatusBadRequest, errors.New("missing roomId"))
		return
	}
	var (
		room common.Streamer
		err  error
	)
	switch platform {
	case "douyu":
		var info *common.Streamer
		info, err = b.douyu.FetchRoomInfo(roomID)
		if info != nil {
			room = *info
		}
	case "huya":
		room, err = b.huya.Streamer(roomID)
	case "douyin":
		room, err = b.douyin.Streamer(roomID)
	case "bilibili":
		room, err = b.bilibili.Streamer(roomID)
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported platform: %s", platform))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (b *Bridge) handleStream(w http.ResponseWriter, r *http.Request) {
	api, err := b.apiFor(r.URL.Query().Get("platform"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	roomID := r.URL.Query().Get("roomId")
	if strings.TrimSpace(roomID) == "" {
		writeError(w, http.StatusBadRequest, errors.New("missing roomId"))
		return
	}
	if r.URL.Query().Get("onlyUrl") == "1" {
		raw, err := api.GetStreamURL(roomID, r.URL.Query().Get("quality"), r.URL.Query().Get("line"))
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": raw})
		return
	}
	info, err := api.GetStreamInfo(roomID, r.URL.Query().Get("line"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (b *Bridge) handleDanmaku(w http.ResponseWriter, r *http.Request) {
	platform := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("platform")))
	roomID := strings.TrimSpace(r.URL.Query().Get("roomId"))
	if _, ok := b.danmaku[platform]; !ok || roomID == "" {
		writeError(w, http.StatusBadRequest, errors.New("invalid platform or roomId"))
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	roomKey := platform + "|" + roomID
	if err := b.startDanmaku(platform, roomID); err != nil {
		_ = conn.Close(websocket.StatusInternalError, err.Error())
		return
	}
	client := &wsClient{conn: conn, roomKey: roomKey, ch: make(chan []byte, 128)}
	b.wsMu.Lock()
	b.clients[client] = struct{}{}
	b.wsMu.Unlock()
	go b.writeDanmaku(client)
	defer func() {
		b.wsMu.Lock()
		delete(b.clients, client)
		remaining := 0
		for client := range b.clients {
			if client.roomKey == roomKey {
				remaining++
			}
		}
		b.wsMu.Unlock()
		if remaining == 0 {
			b.stopDanmaku(roomKey)
		}
	}()
	ctx := conn.CloseRead(context.Background())
	<-ctx.Done()
}

func (b *Bridge) writeDanmaku(client *wsClient) {
	for payload := range client.ch {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := client.conn.Write(ctx, websocket.MessageText, payload)
		cancel()
		if err != nil {
			return
		}
	}
}

func (b *Bridge) broadcast(payload []byte) {
	b.wsMu.RLock()
	defer b.wsMu.RUnlock()
	for client := range b.clients {
		select {
		case client.ch <- payload:
		default: // slow TV client: drop the message rather than block all rooms
		}
	}
}

func (b *Bridge) startDanmaku(platform, roomID string) error {
	manager, ok := b.danmaku[platform]
	if !ok {
		return fmt.Errorf("unsupported platform: %s", platform)
	}
	key := platform + "|" + roomID
	b.dmMu.Lock()
	defer b.dmMu.Unlock()
	if _, exists := b.sessions[key]; exists {
		return nil
	}
	for oldKey, session := range b.sessions {
		if session.stop != nil {
			session.stop(session.handle)
		}
		delete(b.sessions, oldKey)
	}
	handle, err := manager.Start(roomID)
	if err != nil {
		return err
	}
	b.sessions[key] = danmakuSession{handle: handle, stop: manager.StopToken}
	return nil
}

func (b *Bridge) stopDanmaku(key string) {
	b.dmMu.Lock()
	defer b.dmMu.Unlock()
	session, ok := b.sessions[key]
	if !ok {
		return
	}
	if session.stop != nil {
		session.stop(session.handle)
	}
	delete(b.sessions, key)
}

func (b *Bridge) imageToken() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.token
}

func (b *Bridge) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, errors.New("unknown endpoint"))
		return
	}
	b.mu.Lock()
	dir := b.assetDir
	b.mu.Unlock()

	clean := strings.TrimPrefix(filepath.Clean(r.URL.Path), string(filepath.Separator))
	if clean != "" {
		candidate := filepath.Join(dir, filepath.FromSlash(clean))
		rel, err := filepath.Rel(dir, candidate)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				http.ServeFile(w, r, candidate)
				return
			}
		}
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "TV UI assets missing", http.StatusNotFound)
		return
	}
	http.ServeFile(w, r, index)
}

func randomToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf)
}
