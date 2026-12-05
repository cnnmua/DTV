package tvbridge

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	imageMaxBytes   = 12 << 20
	imageCacheMax   = 128
	cmsImageHostTTL = 24 * time.Hour
	cmsImageHostMax = 128
)

// CMS APIs may serve posters from arbitrary CDNs. Hosts seen in CMS responses
// are trusted temporarily so /api/image can proxy them, without opening the
// proxy to every host on the internet.
var cmsImageHosts = struct {
	sync.Mutex
	hosts map[string]time.Time
	order []string
}{hosts: map[string]time.Time{}}

type cachedImage struct {
	body        []byte
	contentType string
	at          time.Time
}

type imageProxy struct {
	mu      sync.Mutex
	client  *http.Client
	entries map[string]cachedImage
	order   []string
}

func newImageProxy() *imageProxy {
	return &imageProxy{
		client: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				return validateImageURL(req.URL.String())
			},
		},
		entries: map[string]cachedImage{},
	}
}

func validateImageURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return errors.New("invalid image URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return errors.New("image URL must be http/https")
	}
	host := strings.ToLower(parsed.Hostname())
	if ip := net.ParseIP(host); ip != nil &&
		(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return errors.New("private image host is not allowed")
	}
	if isKnownImageHost(host) || isCmsImageHost(host) {
		return nil
	}
	return fmt.Errorf("image host not allowed: %s", host)
}

func isKnownImageHost(host string) bool {
	allowed := []string{
		"douyucdn.cn", "hdslb.com", "bilivideo.com", "acgvideo.com",
		"msstatic.com", "huyacdn.com", "douyinpic.com", "douyincdn.com",
		"byteimg.com", "pstatp.com", "snssdk.com",
	}
	for _, suffix := range allowed {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

// trustCmsImageURL records the host of a URL returned by the configured CMS.
func trustCmsImageURL(raw string) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return
	}
	host := strings.ToLower(parsed.Hostname())
	if ip := net.ParseIP(host); ip != nil &&
		(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return
	}
	cmsImageHosts.Lock()
	defer cmsImageHosts.Unlock()
	cmsImageHosts.hosts[host] = time.Now()
	found := false
	for _, item := range cmsImageHosts.order {
		if item == host {
			found = true
			break
		}
	}
	if !found {
		cmsImageHosts.order = append(cmsImageHosts.order, host)
	}
	for len(cmsImageHosts.order) > cmsImageHostMax {
		oldest := cmsImageHosts.order[0]
		cmsImageHosts.order = cmsImageHosts.order[1:]
		delete(cmsImageHosts.hosts, oldest)
	}
}

func isCmsImageHost(host string) bool {
	cmsImageHosts.Lock()
	defer cmsImageHosts.Unlock()
	at, ok := cmsImageHosts.hosts[host]
	if !ok {
		return false
	}
	if time.Since(at) > cmsImageHostTTL {
		delete(cmsImageHosts.hosts, host)
		for i, item := range cmsImageHosts.order {
			if item == host {
				cmsImageHosts.order = append(cmsImageHosts.order[:i], cmsImageHosts.order[i+1:]...)
				break
			}
		}
		return false
	}
	return true
}

func imageReferer(host string) string {
	switch {
	case strings.HasSuffix(host, "douyucdn.cn"), strings.HasSuffix(host, "douyu.com"):
		return "https://www.douyu.com/"
	case strings.HasSuffix(host, "hdslb.com"), strings.HasSuffix(host, "bilibili.com"),
		strings.HasSuffix(host, "bilivideo.com"), strings.HasSuffix(host, "acgvideo.com"):
		return "https://live.bilibili.com/"
	case strings.HasSuffix(host, "msstatic.com"), strings.HasSuffix(host, "huya.com"),
		strings.HasSuffix(host, "huyacdn.com"):
		return "https://www.huya.com/"
	case strings.HasSuffix(host, "douyinpic.com"), strings.HasSuffix(host, "douyincdn.com"),
		strings.HasSuffix(host, "byteimg.com"), strings.HasSuffix(host, "pstatp.com"),
		strings.HasSuffix(host, "snssdk.com"):
		return "https://live.douyin.com/"
	default:
		return ""
	}
}

func (b *Bridge) handleImage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("t") != b.imageToken() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	raw := r.URL.Query().Get("url")
	if err := validateImageURL(raw); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	entry, ok := b.images.get(raw)
	if !ok {
		parsed, _ := url.Parse(raw)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, raw, nil)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
		if referer := imageReferer(strings.ToLower(parsed.Hostname())); referer != "" {
			req.Header.Set("Referer", referer)
		}
		resp, err := b.images.client.Do(req)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			writeError(w, http.StatusBadGateway, fmt.Errorf("image upstream status %d", resp.StatusCode))
			return
		}
		contentType := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(contentType, "image/") {
			writeError(w, http.StatusBadGateway, fmt.Errorf("unexpected content type %q", contentType))
			return
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, imageMaxBytes))
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		entry = cachedImage{body: body, contentType: contentType, at: time.Now()}
		b.images.put(raw, entry)
	}
	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(entry.body)
}

func (p *imageProxy) get(key string) (cachedImage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return cachedImage{}, false
	}
	if time.Since(entry.at) > 24*time.Hour {
		delete(p.entries, key)
		return cachedImage{}, false
	}
	return entry, true
}

func (p *imageProxy) put(key string, entry cachedImage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.entries[key]; !exists {
		p.order = append(p.order, key)
	}
	p.entries[key] = entry
	for len(p.order) > imageCacheMax {
		oldest := p.order[0]
		p.order = p.order[1:]
		delete(p.entries, oldest)
	}
}
