package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type dnsResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type HostValidator struct {
	AllowedHosts      map[string]struct{}
	Resolver          dnsResolver
	Environment       string
	MockEffectiveHost string
	AllowPrivateMock  bool
	AllowInsecureHTTP bool
}

func newHostValidator(cfg Config) (*HostValidator, error) {
	allowed := make(map[string]struct{}, len(cfg.AllowedProviderHosts))
	for _, raw := range cfg.AllowedProviderHosts {
		host, port, err := parseAllowlistHost(raw)
		if err != nil {
			return nil, err
		}
		allowed[effectiveHost(host, port)] = struct{}{}
	}

	mockHost := ""
	if cfg.MockProviderURL != "" {
		parsed, err := url.Parse(cfg.MockProviderURL)
		if err != nil || parsed.Hostname() == "" {
			return nil, fmt.Errorf("MOCK_PROVIDER_URL is invalid")
		}
		mockHost = effectiveHost(strings.ToLower(parsed.Hostname()), effectivePort(parsed))
	}

	return &HostValidator{
		AllowedHosts:      allowed,
		Resolver:          net.DefaultResolver,
		Environment:       cfg.Environment,
		MockEffectiveHost: mockHost,
		AllowPrivateMock:  cfg.Environment == "development" && mockHost != "",
		AllowInsecureHTTP: cfg.AllowInsecureProviderHTTP && cfg.Environment == "development",
	}, nil
}

func parseAllowlistHost(raw string) (string, string, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" || strings.Contains(raw, "://") || strings.ContainsAny(raw, "/?#@*") {
		return "", "", fmt.Errorf("invalid ALLOWED_PROVIDER_HOSTS entry")
	}
	host, port := raw, "443"
	if strings.Contains(raw, ":") {
		var err error
		host, port, err = net.SplitHostPort(raw)
		if err != nil {
			return "", "", fmt.Errorf("invalid ALLOWED_PROVIDER_HOSTS entry")
		}
	}
	if net.ParseIP(host) != nil || isBlockedHostname(host) || !validDNSName(host) {
		return "", "", fmt.Errorf("unsafe ALLOWED_PROVIDER_HOSTS entry")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return "", "", fmt.Errorf("invalid ALLOWED_PROVIDER_HOSTS port")
	}
	return host, port, nil
}

func (v *HostValidator) ValidateAndResolve(ctx context.Context, rawURL string) (ResolvedTarget, error) {
	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ResolvedTarget{}, fmt.Errorf("target URL is invalid")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return ResolvedTarget{}, fmt.Errorf("target URL scheme is not allowed")
	}
	if parsed.Scheme == "http" && !v.AllowInsecureHTTP {
		return ResolvedTarget{}, fmt.Errorf("plaintext provider HTTP is forbidden")
	}
	if parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
		return ResolvedTarget{}, fmt.Errorf("target URL credentials, fragments, and queries are forbidden")
	}
	hostname := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if hostname == "" || net.ParseIP(hostname) != nil {
		return ResolvedTarget{}, fmt.Errorf("IP literal targets are forbidden")
	}
	if isBlockedHostname(hostname) || !validDNSName(hostname) {
		return ResolvedTarget{}, fmt.Errorf("target hostname is forbidden")
	}
	port := effectivePort(parsed)
	effective := effectiveHost(hostname, port)
	if _, ok := v.AllowedHosts[effective]; !ok {
		return ResolvedTarget{}, fmt.Errorf("target host is not allowlisted")
	}

	addresses, err := v.Resolver.LookupIPAddr(ctx, hostname)
	if err != nil || len(addresses) == 0 {
		return ResolvedTarget{}, fmt.Errorf("target DNS resolution failed")
	}
	allowPrivate := v.AllowPrivateMock && v.Environment == "development" && effective == v.MockEffectiveHost
	seen := make(map[string]struct{}, len(addresses))
	resolved := make([]string, 0, len(addresses))
	for _, address := range addresses {
		ip := address.IP
		if ip == nil || isAlwaysForbiddenIP(ip) || (!allowPrivate && ip.IsPrivate()) {
			return ResolvedTarget{}, fmt.Errorf("target DNS resolved to a forbidden address")
		}
		value := ip.String()
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			resolved = append(resolved, value)
		}
	}

	return ResolvedTarget{
		URL:           parsed.String(),
		Hostname:      hostname,
		Port:          port,
		EffectiveHost: effective,
		IPs:           resolved,
	}, nil
}

func effectivePort(parsed *url.URL) string {
	if port := parsed.Port(); port != "" {
		return port
	}
	if parsed.Scheme == "http" {
		return "80"
	}
	return "443"
}

func effectiveHost(host, port string) string {
	return strings.ToLower(host) + ":" + port
}

func isBlockedHostname(host string) bool {
	blocked := []string{
		"localhost",
		"metadata.google.internal",
		"metadata.google",
		"instance-data.ec2.internal",
		"kubernetes.default.svc",
	}
	for _, value := range blocked {
		if host == value {
			return true
		}
	}
	return strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa")
}

func validDNSName(host string) bool {
	if len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}
	return true
}

func isAlwaysForbiddenIP(ip net.IP) bool {
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	address = address.Unmap()
	for _, prefix := range forbiddenSpecialUsePrefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

var forbiddenSpecialUsePrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

type PinnedClientFactory struct {
	ConnectTimeout        time.Duration
	ResponseHeaderTimeout time.Duration
	RequestTimeout        time.Duration
	AllowInsecureHTTP     bool
	mu                    sync.Mutex
	clients               map[string]*http.Client
}

func (f *PinnedClientFactory) ClientFor(target ResolvedTarget) *http.Client {
	key := target.Hostname + ":" + target.Port + "|" + strings.Join(target.IPs, ",")
	f.mu.Lock()
	defer f.mu.Unlock()
	if client := f.clients[key]; client != nil {
		return client
	}
	if f.clients == nil {
		f.clients = make(map[string]*http.Client)
	}
	var next atomic.Uint64
	dialer := &net.Dialer{Timeout: f.ConnectTimeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   256,
		MaxConnsPerHost:       512,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: f.ResponseHeaderTimeout,
		TLSHandshakeTimeout:   f.ConnectTimeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: target.Hostname,
		},
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(host, target.Hostname) || port != target.Port || len(target.IPs) == 0 {
			return nil, fmt.Errorf("upstream dial target changed after validation")
		}
		ip := target.IPs[next.Add(1)%uint64(len(target.IPs))]
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip, target.Port))
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   f.RequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("provider redirects are forbidden")
		},
	}
	f.clients[key] = client
	return client
}
