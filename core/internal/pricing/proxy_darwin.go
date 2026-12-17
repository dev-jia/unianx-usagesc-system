//go:build darwin

package pricing

import (
	"context"
	"net/http"
	"net/url"
	"os/exec"
	"sync"
	"time"
)

const darwinProxyCacheTTL = 15 * time.Second

var (
	darwinProxyMu      sync.Mutex
	darwinProxyCached  darwinProxyConfig
	darwinProxyUpdated time.Time
)

func loadDarwinProxyConfig() darwinProxyConfig {
	darwinProxyMu.Lock()
	if !darwinProxyUpdated.IsZero() && time.Since(darwinProxyUpdated) < darwinProxyCacheTTL {
		cfg := darwinProxyCached
		darwinProxyMu.Unlock()
		return cfg
	}
	darwinProxyMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()

	var cfg darwinProxyConfig
	if err == nil {
		cfg = parseDarwinScutilProxy(string(out))
	}

	darwinProxyMu.Lock()
	darwinProxyCached = cfg
	darwinProxyUpdated = time.Now()
	darwinProxyMu.Unlock()
	return cfg
}

func detectSystemProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	cfg := loadDarwinProxyConfig()
	return cfg.proxyURL(req.URL)
}
