package service

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

// SettingOutboundProxy is the egress proxy of the control plane itself (GitHub
// API, repository archives, webhooks). It is separate from a project's proxy,
// which only applies inside preview VMs.
const SettingOutboundProxy = "outbound_proxy"

// SettingOutboundNoProxy lists hosts that must bypass that proxy.
const SettingOutboundNoProxy = "outbound_no_proxy"

// defaultNoProxy keeps loopback and the two internal networks direct: the health
// recheck and agent traffic are on the VM network and must never go out through
// the egress proxy.
const defaultNoProxy = "localhost,127.0.0.1,::1,192.168.110.0/24,192.168.122.0/24"

type proxyConfig struct {
	proxy   *url.URL
	noProxy []string
}

var currentProxy atomic.Pointer[proxyConfig]

// outboundTransport is shared by every control plane HTTP client so that a proxy
// saved in the UI applies to all of them at once, without a restart.
var outboundTransport = &http.Transport{
	Proxy:           outboundProxyFor,
	MaxIdleConns:    32,
	IdleConnTimeout: 90 * time.Second,
}

// directTransport never proxies; the VM health probe must not depend on the
// egress proxy being reachable.
var directTransport = &http.Transport{Proxy: nil, IdleConnTimeout: 90 * time.Second}

// outboundProxyFor resolves the proxy for one request: the UI setting wins, then
// the process environment, then a direct connection.
func outboundProxyFor(req *http.Request) (*url.URL, error) {
	cfg := currentProxy.Load()
	if cfg == nil {
		return http.ProxyFromEnvironment(req)
	}
	if matchesNoProxy(req.URL.Hostname(), cfg.noProxy) {
		return nil, nil
	}
	return cfg.proxy, nil
}

// matchesNoProxy implements the useful subset of NO_PROXY: "*", exact hosts,
// domain suffixes and IPv4 CIDR ranges.
func matchesNoProxy(host string, list []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, entry := range list {
		entry = strings.ToLower(strings.TrimSpace(entry))
		switch {
		case entry == "":
			continue
		case entry == "*":
			return true
		case strings.HasPrefix(entry, "."):
			if strings.HasSuffix(host, entry) || host == strings.TrimPrefix(entry, ".") {
				return true
			}
		case strings.Contains(entry, "/"):
			if hostInCIDR(host, entry) {
				return true
			}
		default:
			if host == entry || strings.HasSuffix(host, "."+entry) {
				return true
			}
		}
	}
	return false
}

// hostInCIDR reports whether an IP host falls inside an IPv4 CIDR range.
func hostInCIDR(host, cidr string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	return network.Contains(ip)
}

// OutboundProxyHost renders the configured proxy without its credentials, which
// is what the settings page shows.
func OutboundProxyHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.User != nil {
		// url.User escapes the asterisks into %2A; build the masked form by hand.
		return fmt.Sprintf("%s://***@%s", parsed.Scheme, parsed.Host)
	}
	return parsed.String()
}

// LoadOutboundProxy restores the proxy from the database at startup.
func LoadOutboundProxy(db *gorm.DB) error {
	raw := GetSetting(db, SettingOutboundProxy, "")
	noProxy := GetSetting(db, SettingOutboundNoProxy, defaultNoProxy)
	if strings.TrimSpace(raw) == "" {
		currentProxy.Store(nil)
		return nil
	}
	_, err := applyOutboundProxy(raw, noProxy)
	return err
}

// SaveOutboundProxy validates and persists the proxy, then applies it live.
// An empty raw value clears the setting and falls back to the environment.
func SaveOutboundProxy(db *gorm.DB, raw, noProxy string) error {
	raw = strings.TrimSpace(raw)
	noProxy = strings.TrimSpace(noProxy)
	if noProxy == "" {
		noProxy = defaultNoProxy
	}
	if raw == "" {
		if err := SetSetting(db, SettingOutboundProxy, ""); err != nil {
			return err
		}
		if err := SetSetting(db, SettingOutboundNoProxy, noProxy); err != nil {
			return err
		}
		currentProxy.Store(nil)
		return nil
	}
	if _, err := applyOutboundProxy(raw, noProxy); err != nil {
		return err
	}
	if err := SetSetting(db, SettingOutboundProxy, raw); err != nil {
		return err
	}
	return SetSetting(db, SettingOutboundNoProxy, noProxy)
}

// applyOutboundProxy parses a proxy URL and installs it for new requests.
func applyOutboundProxy(raw, noProxy string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("代理地址不合法: %w", err)
	}
	switch parsed.Scheme {
	case "http", "https", "socks5":
	default:
		return nil, fmt.Errorf("代理地址必须以 http://、https:// 或 socks5:// 开头")
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("代理地址缺少主机名")
	}
	entries := strings.Split(noProxy, ",")
	currentProxy.Store(&proxyConfig{proxy: parsed, noProxy: entries})
	return parsed, nil
}

// TestOutboundProxy fetches a tiny GitHub endpoint through the current proxy so
// the operator gets an immediate answer instead of a failed deployment later.
func (d *Deployer) TestOutboundProxy(ctx context.Context) (int, time.Duration, error) {
	client := &http.Client{Timeout: 15 * time.Second, Transport: outboundTransport}
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/rate_limit", nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, time.Since(started), err
	}
	defer resp.Body.Close()
	return resp.StatusCode, time.Since(started), nil
}
