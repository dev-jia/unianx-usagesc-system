package sync

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
)

const propfindXMLBody = `<?xml version="1.0" encoding="utf-8" ?>` +
	`<d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/></d:prop></d:propfind>`

type WebDAVStorage struct {
	baseURL     *url.URL
	rootPath    string
	username    string
	password    string
	httpClient  *http.Client
	minInterval time.Duration
	maxRetries  int

	mu          sync.Mutex
	lastReq     time.Time
	ensuredDirs map[string]bool
}

func NewWebDAVStorage(cfg model.SyncConfig, sec Secrets) (*WebDAVStorage, error) {
	raw := strings.TrimSpace(cfg.Endpoint)
	if raw == "" {
		return nil, fmt.Errorf("webdav endpoint is required")
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid webdav endpoint %q", cfg.Endpoint)
	}
	root := strings.Trim(strings.TrimSpace(cfg.RootPath), "/")
	return &WebDAVStorage{
		baseURL:     u,
		rootPath:    root,
		username:    strings.TrimSpace(sec.Username),
		password:    sec.Token,
		httpClient:  pricing.NewHTTPClient(30*time.Second, cfg.InsecureTLS),
		minInterval: 150 * time.Millisecond,
		maxRetries:  4,
		ensuredDirs: make(map[string]bool),
	}, nil
}

func (w *WebDAVStorage) Name() string {
	return "webdav"
}

func (w *WebDAVStorage) targetURL(fullRel string, trailingSlash bool) string {
	cleaned := strings.Trim(fullRel, "/")
	u := *w.baseURL
	basePath := strings.TrimRight(u.Path, "/")
	if cleaned == "" {
		u.Path = basePath + "/"
	} else {
		u.Path = basePath + "/" + cleaned
		if trailingSlash {
			u.Path += "/"
		}
	}
	return u.String()
}

func (w *WebDAVStorage) doWithRetry(ctx context.Context, buildReq func() (*http.Request, error)) (*http.Response, []byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	backoff := 300 * time.Millisecond
	for attempt := 0; attempt <= w.maxRetries; attempt++ {
		if w.minInterval > 0 && !w.lastReq.IsZero() {
			if wait := w.minInterval - time.Since(w.lastReq); wait > 0 {
				if err := sleepCtx(ctx, wait); err != nil {
					return nil, nil, err
				}
			}
		}

		req, err := buildReq()
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", "usagesc/0.1")
		if w.username != "" || w.password != "" {
			req.SetBasicAuth(w.username, w.password)
		}

		w.lastReq = time.Now()
		resp, err := w.httpClient.Do(req)
		if err != nil {
			if attempt == w.maxRetries {
				return nil, nil, err
			}
			if err := sleepCtx(ctx, backoff); err != nil {
				return nil, nil, err
			}
			backoff *= 2
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, nil, readErr
		}

		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < w.maxRetries {
			wait := parseRetryAfter(resp.Header.Get("Retry-After"), backoff)
			if err := sleepCtx(ctx, wait); err != nil {
				return nil, nil, err
			}
			backoff *= 2
			continue
		}

		return resp, body, nil
	}
	return nil, nil, fmt.Errorf("webdav retries exhausted")
}

func (w *WebDAVStorage) TestConnection(ctx context.Context) error {
	target := w.targetURL("", true)
	resp, _, err := w.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(propfindXMLBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Depth", "0")
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		return req, nil
	})
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		resp, _, err = w.doWithRetry(ctx, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodOptions, target, nil)
		})
		if err != nil {
			return err
		}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuthFailed
	}
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusMultiStatus {
		return fmt.Errorf("webdav test returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (w *WebDAVStorage) EnsureRoot(ctx context.Context) error {
	return w.ensureFullDir(ctx, w.rootPath)
}

func (w *WebDAVStorage) ensureFullDir(ctx context.Context, fullDir string) error {
	fullDir = strings.Trim(fullDir, "/")
	if fullDir == "" || fullDir == "." {
		return nil
	}
	parts := strings.Split(fullDir, "/")
	cur := ""
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		w.mu.Lock()
		done := w.ensuredDirs[cur]
		w.mu.Unlock()
		if done {
			continue
		}
		dirURL := w.targetURL(cur, true)
		resp, _, err := w.doWithRetry(ctx, func() (*http.Request, error) {
			return http.NewRequestWithContext(ctx, "MKCOL", dirURL, nil)
		})
		if err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return ErrAuthFailed
		case http.StatusOK, http.StatusCreated, http.StatusNoContent, http.StatusMovedPermanently, http.StatusMethodNotAllowed:
			// 405 Method Not Allowed and 301 mean the collection already exists per RFC 4918.
			w.mu.Lock()
			w.ensuredDirs[cur] = true
			w.mu.Unlock()
		default:
			if resp.StatusCode >= 400 {
				return fmt.Errorf("webdav MKCOL %s returned HTTP %d", cur, resp.StatusCode)
			}
		}
	}
	return nil
}

func (w *WebDAVStorage) ListDevices(ctx context.Context) ([]string, error) {
	fullDevices, err := joinRemotePath(w.rootPath, "devices")
	if err != nil {
		return nil, err
	}
	target := w.targetURL(fullDevices, true)
	resp, body, err := w.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(propfindXMLBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Depth", "1")
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		return req, nil
	})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrAuthFailed
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict {
		return nil, nil
	}
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("webdav PROPFIND devices returned HTTP %d", resp.StatusCode)
	}
	return parseWebDAVDeviceDirs(body, fullDevices), nil
}

func (w *WebDAVStorage) GetFile(ctx context.Context, relPath string, ifNoneMatch string) ([]byte, string, bool, error) {
	full, err := joinRemotePath(w.rootPath, relPath)
	if err != nil {
		return nil, "", false, err
	}
	target := w.targetURL(full, false)
	resp, body, err := w.doWithRetry(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		return req, nil
	})
	if err != nil {
		return nil, "", false, err
	}
	etag := resp.Header.Get("ETag")
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, etag, true, nil
	case http.StatusNotFound, http.StatusConflict:
		return nil, "", false, ErrNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, "", false, ErrAuthFailed
	case http.StatusOK:
		return body, etag, false, nil
	default:
		return nil, "", false, fmt.Errorf("webdav GET %s returned HTTP %d", relPath, resp.StatusCode)
	}
}

func (w *WebDAVStorage) PutBatch(ctx context.Context, _ string, files []BatchFile) error {
	for _, f := range files {
		full, err := joinRemotePath(w.rootPath, f.Path)
		if err != nil {
			return err
		}
		if f.Delete {
			target := w.targetURL(full, false)
			resp, _, err := w.doWithRetry(ctx, func() (*http.Request, error) {
				return http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
			})
			if err != nil {
				return err
			}
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return ErrAuthFailed
			}
			if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusConflict {
				return fmt.Errorf("webdav DELETE %s returned HTTP %d", f.Path, resp.StatusCode)
			}
			continue
		}

		dir := path.Dir(full)
		if dir != "." && dir != "" {
			if err := w.ensureFullDir(ctx, dir); err != nil {
				return err
			}
		}
		target := w.targetURL(full, false)
		ct := "application/octet-stream"
		if strings.HasSuffix(f.Path, ".json") {
			ct = "application/json; charset=utf-8"
		}
		payload := f.Content
		resp, _, err := w.doWithRetry(ctx, func() (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", ct)
			return req, nil
		})
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return ErrAuthFailed
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("webdav PUT %s returned HTTP %d", f.Path, resp.StatusCode)
		}
	}
	return nil
}

type webdavMultistatus struct {
	Responses []webdavResponse `xml:"response"`
}

type webdavResponse struct {
	Href      string           `xml:"href"`
	Propstats []webdavPropstat `xml:"propstat"`
}

type webdavPropstat struct {
	Status string `xml:"status"`
	Prop   struct {
		ResourceType struct {
			Collection *struct{} `xml:"collection"`
		} `xml:"resourcetype"`
	} `xml:"prop"`
}

func parseWebDAVDeviceDirs(xmlBody []byte, fullDevicesPath string) []string {
	var ms webdavMultistatus
	if err := xml.Unmarshal(xmlBody, &ms); err != nil {
		return nil
	}
	marker := "/" + strings.Trim(fullDevicesPath, "/") + "/"
	seen := make(map[string]struct{})
	for _, r := range ms.Responses {
		isCol := false
		for _, ps := range r.Propstats {
			if ps.Prop.ResourceType.Collection != nil {
				isCol = true
				break
			}
		}
		href := strings.TrimSpace(r.Href)
		if !isCol && !strings.HasSuffix(href, "/") {
			continue
		}
		if u, err := url.Parse(href); err == nil && u.Path != "" {
			href = u.Path
		}
		if unesc, err := url.PathUnescape(href); err == nil {
			href = unesc
		}
		idx := strings.Index(href, marker)
		var sub string
		if idx >= 0 {
			sub = href[idx+len(marker):]
		} else {
			// Fallback when server uses a rewritten mount prefix: look for "/devices/"
			devMarker := "/devices/"
			if j := strings.Index(href, devMarker); j >= 0 {
				sub = href[j+len(devMarker):]
			}
		}
		sub = strings.Trim(sub, "/")
		if sub == "" || strings.Contains(sub, "/") || sub == "." || sub == ".." {
			continue
		}
		seen[sub] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func parseRetryAfter(hdr string, fallback time.Duration) time.Duration {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return fallback
	}
	if sec, err := strconv.Atoi(hdr); err == nil {
		if sec <= 0 {
			return 50 * time.Millisecond
		}
		d := time.Duration(sec) * time.Second
		if d > 15*time.Second {
			return 15 * time.Second
		}
		return d
	}
	if tm, err := http.ParseTime(hdr); err == nil {
		d := time.Until(tm)
		if d <= 0 {
			return 50 * time.Millisecond
		}
		if d > 15*time.Second {
			return 15 * time.Second
		}
		return d
	}
	return fallback
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
