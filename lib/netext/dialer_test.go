package netext

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/lib/testutils/mockresolver"
	"go.k6.io/k6/v2/lib"
	"go.k6.io/k6/v2/lib/types"
)

func TestDialerAddr(t *testing.T) {
	t.Parallel()
	dialer := NewDialer(net.Dialer{}, newResolver())
	hosts, err := types.NewHosts(
		map[string]types.Host{
			"example.com":                {IP: net.ParseIP("3.4.5.6")},
			"example.com:443":            {IP: net.ParseIP("3.4.5.6"), Port: 8443},
			"example.com:8080":           {IP: net.ParseIP("3.4.5.6"), Port: 9090},
			"example-deny-host.com":      {IP: net.ParseIP("8.9.10.11")},
			"example-ipv6.com":           {IP: net.ParseIP("2001:db8::68")},
			"example-ipv6.com:443":       {IP: net.ParseIP("2001:db8::68"), Port: 8443},
			"example-ipv6-deny-host.com": {IP: net.ParseIP("::1")},
		})
	require.NoError(t, err)
	dialer.Hosts = hosts
	ipNet, err := lib.ParseCIDR("8.9.10.0/24")
	require.NoError(t, err)

	ipV6Net, err := lib.ParseCIDR("::1/24")
	require.NoError(t, err)

	dialer.Blacklist = []*lib.IPNet{ipNet, ipV6Net}

	testCases := []struct {
		address, expAddress, expErr string
	}{
		// IPv4
		{"example-resolver.com:80", "1.2.3.4:80", ""},
		{"example.com:80", "3.4.5.6:80", ""},
		{"example.com:443", "3.4.5.6:8443", ""},
		{"example.com:8080", "3.4.5.6:9090", ""},
		{"1.2.3.4:80", "1.2.3.4:80", ""},
		{"1.2.3.4", "", "address 1.2.3.4: missing port in address"},
		{"example-deny-resolver.com:80", "", "IP (8.9.10.11) is in a blacklisted range (8.9.10.0/24)"},
		{"example-deny-host.com:80", "", "IP (8.9.10.11) is in a blacklisted range (8.9.10.0/24)"},
		{"no-such-host.com:80", "", "lookup no-such-host.com: no such host"},

		// IPv6
		{"example-ipv6.com:443", "[2001:db8::68]:8443", ""},
		{"[2001:db8:aaaa:1::100]:443", "[2001:db8:aaaa:1::100]:443", ""},
		{"[::1.2.3.4]", "", "address [::1.2.3.4]: missing port in address"},
		{"example-ipv6-deny-resolver.com:80", "", "IP (::1) is in a blacklisted range (::/24)"},
		{"example-ipv6-deny-host.com:80", "", "IP (::1) is in a blacklisted range (::/24)"},
		{"example-ipv6-deny-host.com:80", "", "IP (::1) is in a blacklisted range (::/24)"},
	}

	for _, tc := range testCases {
		t.Run(tc.address, func(t *testing.T) {
			t.Parallel()
			addr, err := dialer.getDialAddr(tc.address)

			if tc.expErr != "" {
				require.EqualError(t, err, tc.expErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expAddress, addr.String())
			}
		})
	}
}

func TestDialerAddrBlockHostnamesStar(t *testing.T) {
	t.Parallel()
	dialer := NewDialer(net.Dialer{}, newResolver())
	hosts, err := types.NewHosts(map[string]types.Host{
		"example.com": {IP: net.ParseIP("3.4.5.6")},
	})
	require.NoError(t, err)
	dialer.Hosts = hosts

	blocked, err := types.NewHostnameTrie([]string{"*"})
	require.NoError(t, err)
	dialer.BlockedHostnames = blocked
	testCases := []struct {
		address, expAddress, expErr string
	}{
		// IPv4
		{"example.com:80", "", "hostname (example.com) is in a blocked pattern (*)"},
		{"example.com:443", "", "hostname (example.com) is in a blocked pattern (*)"},
		{"not.com:30", "", "hostname (not.com) is in a blocked pattern (*)"},
		{"1.2.3.4:80", "1.2.3.4:80", ""},
	}

	for _, tc := range testCases {
		t.Run(tc.address, func(t *testing.T) {
			t.Parallel()
			addr, err := dialer.getDialAddr(tc.address)

			if tc.expErr != "" {
				require.EqualError(t, err, tc.expErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expAddress, addr.String())
			}
		})
	}
}

// Benchmarks /etc/hosts like hostname mapping
func BenchmarkDialerHosts(b *testing.B) {
	hosts, err := types.NewHosts(map[string]types.Host{
		"k6.io":                {IP: []byte("192.168.1.1"), Port: 80},
		"specific.k6.io":       {IP: []byte("192.168.1.2"), Port: 80},
		"grafana.com":          {IP: []byte("aa::ff"), Port: 80},
		"specific.grafana.com": {IP: []byte("aa:bb:::ff"), Port: 80},
	})
	require.NoError(b, err)

	dialer := Dialer{
		Dialer: net.Dialer{},
		Hosts:  hosts,
	}

	tcs := []string{"k6.io", "specific.k6.io", "grafana.com", "specific.grafana.com", "not.exists.com"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, tc := range tcs {
			//nolint:errcheck
			dialer.getDialAddr(tc)
		}
	}
}

func TestDialerResolveAddr(t *testing.T) {
	t.Parallel()
	dialer := NewDialer(net.Dialer{}, newResolver())
	hosts, err := types.NewHosts(
		map[string]types.Host{
			"example.com":                {IP: net.ParseIP("3.4.5.6")},
			"example.com:443":            {IP: net.ParseIP("3.4.5.6"), Port: 8443},
			"example.com:8080":           {IP: net.ParseIP("3.4.5.6"), Port: 9090},
			"example-deny-host.com":      {IP: net.ParseIP("8.9.10.11")},
			"example-ipv6.com":           {IP: net.ParseIP("2001:db8::68")},
			"example-ipv6.com:443":       {IP: net.ParseIP("2001:db8::68"), Port: 8443},
			"example-ipv6-deny-host.com": {IP: net.ParseIP("::1")},
		})
	require.NoError(t, err)
	dialer.Hosts = hosts
	ipNet, err := lib.ParseCIDR("8.9.10.0/24")
	require.NoError(t, err)

	ipV6Net, err := lib.ParseCIDR("::1/24")
	require.NoError(t, err)

	dialer.Blacklist = []*lib.IPNet{ipNet, ipV6Net}

	testCases := []struct {
		name          string
		address       string
		expectedIP    string
		expectedPort  int
		expectedError string
	}{
		// IPv4 with port
		{"IPv4_with_resolver", "example-resolver.com:80", "1.2.3.4", 80, ""},
		{"IPv4_with_hosts_mapping", "example.com:80", "3.4.5.6", 80, ""},
		{"IPv4_with_custom_port_in_hosts", "example.com:443", "3.4.5.6", 8443, ""},
		{"IPv4_with_different_custom_port", "example.com:8080", "3.4.5.6", 9090, ""},
		{"IPv4_direct_IP", "1.2.3.4:80", "1.2.3.4", 80, ""},
		{"IPv4_blacklisted_via_resolver", "example-deny-resolver.com:80", "", 0, "IP (8.9.10.11) is in a blacklisted range (8.9.10.0/24)"},
		{"IPv4_blacklisted_via_hosts", "example-deny-host.com:80", "", 0, "IP (8.9.10.11) is in a blacklisted range (8.9.10.0/24)"},
		{"IPv4_non-existent_host", "no-such-host.com:80", "", 0, "lookup no-such-host.com: no such host"},

		// IPv4 without port
		{"IPv4_without_port", "example-resolver.com", "1.2.3.4", 0, ""},
		{"IPv4_hosts_mapping_without_port", "example.com", "3.4.5.6", 0, ""},
		{"IPv4_direct_IP_without_port", "1.2.3.4", "1.2.3.4", 0, ""},

		// IPv6 with port
		{"IPv6_with_hosts_mapping", "example-ipv6.com:443", "2001:db8::68", 8443, ""},
		{"IPv6_direct_IP", "[2001:db8:aaaa:1::100]:443", "2001:db8:aaaa:1::100", 443, ""},
		{"IPv6_blacklisted_via_resolver", "example-ipv6-deny-resolver.com:80", "", 0, "IP (::1) is in a blacklisted range (::/24)"},
		{"IPv6_blacklisted_via_hosts", "example-ipv6-deny-host.com:80", "", 0, "IP (::1) is in a blacklisted range (::/24)"},

		// IPv6 without port
		{"IPv6_without_port", "example-ipv6.com", "2001:db8::68", 0, ""},
		{"IPv6_direct_IP_without_port", "2001:db8:aaaa:1::100", "2001:db8:aaaa:1::100", 0, ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ip, port, err := dialer.ResolveAddr(tc.address)

			if tc.expectedError != "" {
				require.EqualError(t, err, tc.expectedError)
				require.Nil(t, ip)
				require.Equal(t, 0, port)
			} else {
				require.NoError(t, err)
				require.Equal(t, net.ParseIP(tc.expectedIP), ip)
				require.Equal(t, tc.expectedPort, port)
			}
		})
	}
}

func newResolver() *mockresolver.MockResolver {
	return mockresolver.New(
		map[string][]net.IP{
			"example-resolver.com":           {net.ParseIP("1.2.3.4")},
			"example-deny-resolver.com":      {net.ParseIP("8.9.10.11")},
			"example-ipv6-deny-resolver.com": {net.ParseIP("::1")},
		},
	)
}

func TestCheckTargetAddr(t *testing.T) {
	t.Parallel()
	dialer := NewDialer(net.Dialer{}, newResolver())
	hosts, err := types.NewHosts(map[string]types.Host{
		"mapped.example": {IP: net.ParseIP("10.1.2.3")},
		"10.1.2.3":       {IP: net.ParseIP("203.0.113.1")},
	})
	require.NoError(t, err)
	dialer.Hosts = hosts
	blocked, err := types.NewHostnameTrie([]string{"blocked.example"})
	require.NoError(t, err)
	dialer.BlockedHostnames = blocked
	ipNet, err := lib.ParseCIDR("10.0.0.0/8")
	require.NoError(t, err)
	ipV6Net, err := lib.ParseCIDR("fe80::/10")
	require.NoError(t, err)
	dialer.Blacklist = []*lib.IPNet{ipNet, ipV6Net}

	testCases := []struct {
		address, expErr string
	}{
		{"blocked.example:443", "hostname (blocked.example) is in a blocked pattern (blocked.example)"},
		{"10.1.2.3:80", "IP (10.1.2.3) is in a blacklisted range (10.0.0.0/8)"},
		{"mapped.example:80", "IP (10.1.2.3) is in a blacklisted range (10.0.0.0/8)"},
		{"10.1.2.3:80", "IP (10.1.2.3) is in a blacklisted range (10.0.0.0/8)"},
		{"[fe80::1%eth0]:80", "IP (fe80::1) is in a blacklisted range (fe80::/10)"},
		{"allowed.example:80", ""},
	}

	for _, tc := range testCases {
		t.Run(tc.address, func(t *testing.T) {
			t.Parallel()
			err := dialer.CheckTargetAddr(tc.address)
			if tc.expErr != "" {
				require.EqualError(t, err, tc.expErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestProxyWithHostCheck(t *testing.T) {
	t.Parallel()
	dialer := NewDialer(net.Dialer{}, newResolver())
	blocked, err := types.NewHostnameTrie([]string{"blocked.example"})
	require.NoError(t, err)
	dialer.BlockedHostnames = blocked
	ipNet, err := lib.ParseCIDR("10.0.0.0/8")
	require.NoError(t, err)
	dialer.Blacklist = []*lib.IPNet{ipNet}

	proxyURL, err := url.Parse("http://proxy.example:3128")
	require.NoError(t, err)
	proxyFunc := http.ProxyURL(proxyURL)

	tests := []struct {
		name        string
		url         string
		host        string
		checkHost   bool
		expectProxy bool
	}{
		{"allowed", "https://allowed.example/path", "", true, true},
		{"blocked hostname", "https://blocked.example/path", "", true, false},
		{"blocked ip", "http://10.1.2.3/path", "", true, false},
		{"blocked host override", "http://allowed.example/path", "blocked.example", true, false},
		{"url-only ignores host override", "http://allowed.example/path", "blocked.example", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.url, nil)
			req.Host = tc.host
			got, err := dialer.proxyWithHostCheck(req, tc.checkHost, proxyFunc)
			if !tc.expectProxy {
				require.Error(t, err)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, proxyURL, got)
		})
	}
}

func TestProxyTargetAddr(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		raw, want string
	}{
		{"http://example.com/", "example.com:80"},
		{"https://example.com/", "example.com:443"},
		{"https://example.com:8443/", "example.com:8443"},
		{"wss://example.com/", "example.com:443"},
	} {
		u, err := url.Parse(tc.raw)
		require.NoError(t, err)
		addr := proxyTargetAddr(u)
		require.Equal(t, tc.want, addr)
	}
}

func TestProxyBlocksTargetBeforeReachingProxy(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(proxy.Close)

	proxyURL, err := url.Parse(proxy.URL)
	require.NoError(t, err)

	hosts, err := types.NewHosts(map[string]types.Host{
		"mapped.example": {IP: net.ParseIP("10.1.2.3")},
	})
	require.NoError(t, err)
	blocked, err := types.NewHostnameTrie([]string{"blocked.example"})
	require.NoError(t, err)
	ipNet, err := lib.ParseCIDR("10.0.0.0/8")
	require.NoError(t, err)

	dialer := NewDialer(net.Dialer{}, newResolver())
	dialer.proxyFunc = http.ProxyURL(proxyURL)
	dialer.BlockedHostnames = blocked
	dialer.Hosts = hosts
	dialer.Blacklist = []*lib.IPNet{ipNet}

	transport := &http.Transport{
		Proxy:       dialer.ProxyFromEnvironment,
		DialContext: dialer.DialContext,
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport}

	for _, target := range []string{
		"http://blocked.example/",
		"http://10.1.2.3/",
		"http://mapped.example/",
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Error(t, err)
	}

	override, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://allowed.example/", nil)
	require.NoError(t, err)
	override.Host = "blocked.example"
	resp, err := client.Do(override)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://allowed.example/", nil)
	require.NoError(t, err)
	resp, err = client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"http://allowed.example/"}, seen)
}

func TestProxyFromEnvironmentURLOnlyBlocksTarget(t *testing.T) {
	t.Parallel()

	proxyURL, err := url.Parse("http://proxy.example:3128")
	require.NoError(t, err)

	dialer := NewDialer(net.Dialer{}, newResolver())
	dialer.proxyFunc = http.ProxyURL(proxyURL)
	blocked, err := types.NewHostnameTrie([]string{"blocked.example"})
	require.NoError(t, err)
	dialer.BlockedHostnames = blocked

	proxyFunc := ProxyFromEnvironmentURLOnly(dialer)

	allowedReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://allowed.example/", nil)
	got, err := proxyFunc(allowedReq)
	require.NoError(t, err)
	require.Equal(t, proxyURL, got)

	blockedReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://blocked.example/", nil)
	got, err = proxyFunc(blockedReq)
	require.Error(t, err)
	require.Nil(t, got)
}
