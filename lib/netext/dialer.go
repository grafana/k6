package netext

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"go.k6.io/k6/v2/lib"
	"go.k6.io/k6/v2/lib/types"
	"go.k6.io/k6/v2/metrics"
)

// Dialer wraps net.Dialer and provides k6 specific functionality -
// tracing, blacklists and DNS cache and aliases.
type Dialer struct {
	net.Dialer

	Resolver         Resolver
	Blacklist        []*lib.IPNet
	BlockedHostnames *types.HostnameTrie
	Hosts            *types.Hosts

	BytesRead    int64
	BytesWritten int64
}

// NewDialer constructs a new Dialer with the given DNS resolver.
func NewDialer(dialer net.Dialer, resolver Resolver) *Dialer {
	return &Dialer{
		Dialer:   dialer,
		Resolver: resolver,
	}
}

// BlackListedIPError is an error that is returned when a given IP is blacklisted
type BlackListedIPError struct {
	ip  net.IP
	net *lib.IPNet
}

func (b BlackListedIPError) Error() string {
	return fmt.Sprintf("IP (%s) is in a blacklisted range (%s)", b.ip, b.net)
}

// BlockedHostError is returned when a given hostname is blocked
type BlockedHostError struct {
	hostname string
	match    string
}

func (b BlockedHostError) Error() string {
	return fmt.Sprintf("hostname (%s) is in a blocked pattern (%s)", b.hostname, b.match)
}

// DialContext wraps the net.Dialer.DialContext and handles the k6 specifics
func (d *Dialer) DialContext(ctx context.Context, proto, addr string) (net.Conn, error) {
	dialAddr, err := d.getDialAddr(addr)
	if err != nil {
		return nil, err
	}
	conn, err := d.Dialer.DialContext(ctx, proto, dialAddr.String())
	if err != nil {
		return nil, err
	}
	conn = &Conn{conn, &d.BytesRead, &d.BytesWritten}
	return conn, err
}

// ResolveAddr looks up the IP address for the given host and optionally port.
// The address is expected in the form "host:port" or just "host".
// It returns the resolved IP, and an error if any.
func (d *Dialer) ResolveAddr(addr string) (net.IP, int, error) {
	// Check if the address has a port, if not add a dummy port for parsing
	if _, _, err := net.SplitHostPort(addr); err != nil {
		// Address doesn't have a port, add a dummy one
		addr = net.JoinHostPort(addr, "0")
	}

	remote, err := d.getDialAddr(addr)
	if err != nil {
		return nil, 0, err
	}

	return remote.IP, remote.Port, nil
}

// IOSamples returns samples for data send and received since it last call and zeros out.
// It uses the provided time as the sample time and tags and builtinMetrics to build the samples.
func (d *Dialer) IOSamples(
	sampleTime time.Time, ctm metrics.TagsAndMeta, builtinMetrics *metrics.BuiltinMetrics,
) metrics.SampleContainer {
	bytesWritten := atomic.SwapInt64(&d.BytesWritten, 0)
	bytesRead := atomic.SwapInt64(&d.BytesRead, 0)
	return metrics.Samples([]metrics.Sample{
		{
			TimeSeries: metrics.TimeSeries{
				Metric: builtinMetrics.DataSent,
				Tags:   ctm.Tags,
			},
			Time:     sampleTime,
			Metadata: ctm.Metadata,
			Value:    float64(bytesWritten),
		},
		{
			TimeSeries: metrics.TimeSeries{
				Metric: builtinMetrics.DataReceived,
				Tags:   ctm.Tags,
			},
			Time:     sampleTime,
			Metadata: ctm.Metadata,
			Value:    float64(bytesRead),
		},
	})
}

func (d *Dialer) getDialAddr(addr string) (*types.Host, error) {
	remote, err := d.findRemote(addr)
	if err != nil {
		return nil, err
	}

	if err := d.checkBlacklist(remote.IP); err != nil {
		return nil, err
	}

	return remote, nil
}

func (d *Dialer) checkBlacklist(ip net.IP) error {
	for _, ipnet := range d.Blacklist {
		if ipnet.Contains(ip) {
			return BlackListedIPError{ip: ip, net: ipnet}
		}
	}
	return nil
}

// CheckTargetAddr applies blockHostnames, blacklistIPs and hosts to addr ("host:port") without
// resolving it through DNS. It is meant for connections that go through a proxy: the dialer then
// only dials the proxy, and the target is resolved by the proxy, not by k6.
//
// A hostname is checked against blockHostnames, and an IP literal, or the IP that hosts maps the
// address to, is checked against blacklistIPs. A hostname that only resolves to a blacklisted IP
// on the proxy side is not caught, because resolving it locally would break targets that only
// the proxy can resolve.
func (d *Dialer) CheckTargetAddr(addr string) error {
	remote, _, _, err := d.findLocalRemote(addr)
	if err != nil || remote == nil {
		return err
	}
	return d.checkBlacklist(remote.IP)
}

func (d *Dialer) findRemote(addr string) (*types.Host, error) {
	remote, host, port, err := d.findLocalRemote(addr)
	if err != nil || remote != nil {
		return remote, err
	}

	ip, err := d.Resolver.LookupIP(host)
	if err != nil {
		return nil, err
	}

	if ip == nil {
		return nil, fmt.Errorf("lookup %s: no such host", host)
	}

	return types.NewHost(ip, port)
}

// findLocalRemote applies blockHostnames and hosts to addr ("host:port") without DNS. It returns
// the remote from a hosts entry or an IP literal, or a nil remote with the split host and port
// when addr is a hostname that still has to be resolved. findRemote and CheckTargetAddr share it,
// so direct and proxied connections apply the same rules in the same order.
func (d *Dialer) findLocalRemote(addr string) (remote *types.Host, host, port string, err error) {
	host, port, err = net.SplitHostPort(addr)
	if err != nil {
		return nil, "", "", err
	}

	ip := net.ParseIP(host)
	if d.BlockedHostnames != nil && ip == nil {
		if match, blocked := d.BlockedHostnames.Contains(host); blocked {
			return nil, "", "", BlockedHostError{hostname: host, match: match}
		}
	}

	if d.Hosts != nil {
		remote, err = d.getConfiguredHost(addr, host, port)
		if err != nil || remote != nil {
			return remote, host, port, err
		}
	}

	if ip != nil {
		remote, err = types.NewHost(ip, port)
		return remote, host, port, err
	}

	return nil, host, port, nil
}

func (d *Dialer) getConfiguredHost(addr, host, port string) (*types.Host, error) {
	if remote := d.Hosts.Match(addr); remote != nil {
		return remote, nil
	}

	if remote := d.Hosts.Match(host); remote != nil {
		if remote.Port != 0 || port == "" {
			return remote, nil
		}

		newPort, err := strconv.Atoi(port)
		if err != nil {
			return nil, err
		}

		newRemote := *remote
		newRemote.Port = newPort

		return &newRemote, nil
	}

	return nil, nil //nolint:nilnil
}

// Conn wraps net.Conn and keeps track of sent and received data size
type Conn struct {
	net.Conn

	BytesRead, BytesWritten *int64
}

func (c *Conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		atomic.AddInt64(c.BytesRead, int64(n))
	}
	return n, err
}

func (c *Conn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		atomic.AddInt64(c.BytesWritten, int64(n))
	}
	return n, err
}
