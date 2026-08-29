package main

import (
	"context"
	"net"
	"testing"
)

type staticResolver struct {
	addresses map[string][]net.IPAddr
	err       error
	calls     int
}

func (r *staticResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	r.calls++
	return r.addresses[host], r.err
}

func TestHostValidatorAllowsOnlyAllowlistedPublicTarget(t *testing.T) {
	resolver := &staticResolver{addresses: map[string][]net.IPAddr{
		"api.example.com": {{IP: net.ParseIP("8.8.8.8")}},
	}}
	validator := &HostValidator{
		AllowedHosts: map[string]struct{}{"api.example.com:443": {}},
		Resolver:     resolver,
		Environment:  "production",
	}

	target, err := validator.ValidateAndResolve(context.Background(), "https://api.example.com/v1/chat/completions")
	if err != nil {
		t.Fatalf("expected target to pass: %v", err)
	}
	if target.EffectiveHost != "api.example.com:443" || len(target.IPs) != 1 || target.IPs[0] != "8.8.8.8" {
		t.Fatalf("unexpected resolved target: %#v", target)
	}
}

func TestHostValidatorRejectsTargetBeforeDNSWhenNotAllowlisted(t *testing.T) {
	resolver := &staticResolver{addresses: map[string][]net.IPAddr{}}
	validator := &HostValidator{
		AllowedHosts: map[string]struct{}{"api.example.com:443": {}},
		Resolver:     resolver,
		Environment:  "production",
	}

	if _, err := validator.ValidateAndResolve(context.Background(), "https://attacker.example/v1"); err == nil {
		t.Fatal("expected non-allowlisted target to fail")
	}
	if resolver.calls != 0 {
		t.Fatalf("DNS should not run for a non-allowlisted target, got %d calls", resolver.calls)
	}
}

func TestHostValidatorRejectsSSRFTargets(t *testing.T) {
	tests := []struct {
		name       string
		rawURL     string
		allowHost  string
		addresses  []net.IPAddr
		insecureOK bool
	}{
		{name: "IP literal", rawURL: "https://169.254.169.254/latest", allowHost: "api.example.com:443"},
		{name: "localhost", rawURL: "https://localhost/v1", allowHost: "localhost:443"},
		{name: "metadata hostname", rawURL: "https://metadata.google.internal/v1", allowHost: "metadata.google.internal:443"},
		{name: "query injection", rawURL: "https://api.example.com/v1?next=http://localhost", allowHost: "api.example.com:443"},
		{name: "plaintext", rawURL: "http://api.example.com/v1", allowHost: "api.example.com:80", addresses: []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}},
		{name: "private DNS answer", rawURL: "https://api.example.com/v1", allowHost: "api.example.com:443", addresses: []net.IPAddr{{IP: net.ParseIP("10.1.2.3")}}},
		{name: "CGNAT DNS answer", rawURL: "https://api.example.com/v1", allowHost: "api.example.com:443", addresses: []net.IPAddr{{IP: net.ParseIP("100.64.1.2")}}},
		{name: "documentation DNS answer", rawURL: "https://api.example.com/v1", allowHost: "api.example.com:443", addresses: []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}},
		{name: "mixed DNS answers", rawURL: "https://api.example.com/v1", allowHost: "api.example.com:443", addresses: []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resolver := &staticResolver{addresses: map[string][]net.IPAddr{
				"api.example.com":          test.addresses,
				"localhost":                test.addresses,
				"metadata.google.internal": test.addresses,
			}}
			validator := &HostValidator{
				AllowedHosts:      map[string]struct{}{test.allowHost: {}},
				Resolver:          resolver,
				Environment:       "production",
				AllowInsecureHTTP: test.insecureOK,
			}
			if _, err := validator.ValidateAndResolve(context.Background(), test.rawURL); err == nil {
				t.Fatal("expected SSRF target to fail")
			}
		})
	}
}

func TestHostValidatorAllowsPrivateDevelopmentMockOnly(t *testing.T) {
	resolver := &staticResolver{addresses: map[string][]net.IPAddr{
		"mock-provider": {{IP: net.ParseIP("172.20.0.10")}},
	}}
	validator := &HostValidator{
		AllowedHosts:      map[string]struct{}{"mock-provider:8083": {}},
		Resolver:          resolver,
		Environment:       "development",
		MockEffectiveHost: "mock-provider:8083",
		AllowPrivateMock:  true,
		AllowInsecureHTTP: true,
	}

	if _, err := validator.ValidateAndResolve(context.Background(), "http://mock-provider:8083/v1/chat/completions"); err != nil {
		t.Fatalf("expected the exact development mock target to pass: %v", err)
	}

	validator.MockEffectiveHost = "other-mock:8083"
	if _, err := validator.ValidateAndResolve(context.Background(), "http://mock-provider:8083/v1/chat/completions"); err == nil {
		t.Fatal("expected private address to fail when it is not the configured mock")
	}
}

func TestAllowlistParserRejectsWildcardsAndIPAddresses(t *testing.T) {
	for _, value := range []string{"*.example.com", "127.0.0.1", "https://api.example.com", "api.example.com/path", "api.example.com:0"} {
		if _, _, err := parseAllowlistHost(value); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}
