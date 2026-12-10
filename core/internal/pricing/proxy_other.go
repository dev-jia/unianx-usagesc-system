//go:build !windows

package pricing

import (
	"net/http"
	"net/url"
)

func detectSystemProxy(_ *http.Request) (*url.URL, error) {
	return nil, nil
}

func parseWindowsProxyServer(raw, _ string) string {
	return raw
}
