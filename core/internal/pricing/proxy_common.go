package pricing

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func parseWindowsProxyServer(raw, scheme string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "=") {
		return raw
	}
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	var fallback string
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(part[:eq]))
		v := strings.TrimSpace(part[eq+1:])
		if v == "" {
			continue
		}
		if k == scheme {
			return v
		}
		if k == "http" && fallback == "" {
			fallback = v
		} else if fallback == "" {
			fallback = v
		}
	}
	return fallback
}

type darwinProxyConfig struct {
	HTTPEnable             bool
	HTTPProxy              string
	HTTPPort               int
	HTTPSEnable            bool
	HTTPSProxy             string
	HTTPSPort              int
	SOCKSEnable            bool
	SOCKSProxy             string
	SOCKSPort              int
	ExcludeSimpleHostnames bool
	ExceptionsList         []string
}

// parseDarwinScutilProxy parses the text output of `scutil --proxy`.
func parseDarwinScutilProxy(raw string) darwinProxyConfig {
	var cfg darwinProxyConfig
	inExceptions := false

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "<dictionary>") {
			continue
		}
		if inExceptions {
			if trimmed == "}" {
				inExceptions = false
				continue
			}
			if idx := strings.Index(trimmed, ":"); idx > 0 {
				val := strings.TrimSpace(trimmed[idx+1:])
				if val != "" {
					cfg.ExceptionsList = append(cfg.ExceptionsList, val)
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "ExceptionsList") && strings.Contains(trimmed, "<array>") {
			inExceptions = true
			continue
		}
		idx := strings.Index(trimmed, ":")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		val := strings.TrimSpace(trimmed[idx+1:])
		switch key {
		case "HTTPEnable":
			cfg.HTTPEnable = val == "1"
		case "HTTPProxy":
			cfg.HTTPProxy = val
		case "HTTPPort":
			cfg.HTTPPort, _ = strconv.Atoi(val)
		case "HTTPSEnable":
			cfg.HTTPSEnable = val == "1"
		case "HTTPSProxy":
			cfg.HTTPSProxy = val
		case "HTTPSPort":
			cfg.HTTPSPort, _ = strconv.Atoi(val)
		case "SOCKSEnable":
			cfg.SOCKSEnable = val == "1"
		case "SOCKSProxy":
			cfg.SOCKSProxy = val
		case "SOCKSPort":
			cfg.SOCKSPort, _ = strconv.Atoi(val)
		case "ExcludeSimpleHostnames":
			cfg.ExcludeSimpleHostnames = val == "1"
		}
	}
	return cfg
}

func (c darwinProxyConfig) shouldBypass(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || isLoopbackHost(h) {
		return true
	}
	if c.ExcludeSimpleHostnames && !strings.Contains(h, ".") {
		return true
	}
	hostIP := net.ParseIP(h)
	for _, rawEntry := range c.ExceptionsList {
		e := strings.ToLower(strings.TrimSpace(rawEntry))
		if e == "" {
			continue
		}
		if e == h {
			return true
		}
		if strings.HasPrefix(e, "*.") {
			suffix := e[1:] // ".local"
			if strings.HasSuffix(h, suffix) {
				return true
			}
			continue
		}
		if strings.HasPrefix(e, ".") {
			if strings.HasSuffix(h, e) || h == strings.TrimPrefix(e, ".") {
				return true
			}
			continue
		}
		if strings.HasPrefix(e, "*") && strings.HasSuffix(h, strings.TrimPrefix(e, "*")) {
			return true
		}
		if hostIP != nil && strings.Contains(e, "/") {
			cidr := normalizeDarwinCIDR(e)
			if _, ipNet, err := net.ParseCIDR(cidr); err == nil && ipNet.Contains(hostIP) {
				return true
			}
		}
	}
	return false
}

// normalizeDarwinCIDR expands macOS shorthand CIDRs like "169.254/16" to "169.254.0.0/16".
func normalizeDarwinCIDR(raw string) string {
	ipPart, maskPart, ok := strings.Cut(raw, "/")
	if !ok {
		return raw
	}
	if strings.Contains(ipPart, ":") {
		return raw
	}
	octets := strings.Split(ipPart, ".")
	if len(octets) >= 4 {
		return raw
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	return strings.Join(octets, ".") + "/" + maskPart
}

func buildProxyURL(defaultScheme, host string, port int) (*url.URL, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, nil
	}
	if strings.Contains(host, "://") {
		return url.Parse(host)
	}
	hostPort := host
	if port > 0 && !strings.Contains(host, ":") {
		hostPort = net.JoinHostPort(host, strconv.Itoa(port))
	} else if port > 0 && strings.Count(host, ":") > 1 && !strings.HasPrefix(host, "[") {
		hostPort = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return url.Parse(fmt.Sprintf("%s://%s", defaultScheme, hostPort))
}

func (c darwinProxyConfig) proxyURL(reqURL *url.URL) (*url.URL, error) {
	if reqURL == nil {
		return nil, nil
	}
	if c.shouldBypass(reqURL.Hostname()) {
		return nil, nil
	}
	scheme := strings.ToLower(strings.TrimSpace(reqURL.Scheme))
	switch scheme {
	case "https":
		if c.HTTPSEnable && c.HTTPSProxy != "" {
			return buildProxyURL("http", c.HTTPSProxy, c.HTTPSPort)
		}
		if c.HTTPEnable && c.HTTPProxy != "" {
			return buildProxyURL("http", c.HTTPProxy, c.HTTPPort)
		}
		if c.SOCKSEnable && c.SOCKSProxy != "" {
			return buildProxyURL("socks5", c.SOCKSProxy, c.SOCKSPort)
		}
	default:
		if c.HTTPEnable && c.HTTPProxy != "" {
			return buildProxyURL("http", c.HTTPProxy, c.HTTPPort)
		}
		if c.SOCKSEnable && c.SOCKSProxy != "" {
			return buildProxyURL("socks5", c.SOCKSProxy, c.SOCKSPort)
		}
	}
	return nil, nil
}
