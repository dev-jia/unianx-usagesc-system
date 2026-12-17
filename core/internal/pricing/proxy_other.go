//go:build !windows && !darwin

package pricing

import (
	"net/http"
	"net/url"
)

func detectSystemProxy(_ *http.Request) (*url.URL, error) {
	return nil, nil
}
