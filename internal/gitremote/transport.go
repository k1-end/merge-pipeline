package gitremote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/k1-end/merge-pipeline/internal/platform/limits"
)

var (
	errEndpoint   = errors.New("use an HTTPS URL without credentials, query, or fragment")
	errUnapproved = errors.New("Git host resolved to an unapproved address")
	hostName      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
	basePath      = regexp.MustCompile(`^(?:/[A-Za-z0-9._~-]+)*$`)
)

// Endpoint normalizes the credential binding. The API base path, not just the
// host, is part of the binding (for example, a GitLab subpath installation).
func Endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.ForceQuery ||
		u.RawQuery != "" || strings.Contains(raw, "#") || u.RawPath != "" || len(raw) > 2048 {
		return nil, errEndpoint
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		host = ip.Unmap().String()
	} else if len(host) > 253 || !hostName.MatchString(host) {
		return nil, errEndpoint
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errEndpoint
		}
		port = strconv.FormatUint(n, 10)
	}
	u.Host = host
	if port != "" && port != "443" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if !basePath.MatchString(u.Path) || u.Path != "" && path.Clean(u.Path) != u.Path {
		return nil, errEndpoint
	}
	return u, nil
}

// Transport allows explicitly approved non-public addresses only for their
// configured HTTPS origin. Every new connection resolves and dials a checked
// address directly; TLS still verifies the configured hostname.
type Transport struct {
	private map[string][]netip.Prefix
}

func NewTransport(approvals string) (*Transport, error) {
	t := &Transport{private: make(map[string][]netip.Prefix)}
	if strings.TrimSpace(approvals) == "" {
		return t, nil
	}
	for entry := range strings.SplitSeq(approvals, ",") {
		rawOrigin, rawNetwork, _ := strings.Cut(strings.TrimSpace(entry), "=")
		origin, err := Endpoint(rawOrigin)
		network, prefixErr := netip.ParsePrefix(rawNetwork)
		if err != nil || origin.Path != "" || prefixErr != nil || network.Bits() == 0 {
			return nil, errors.New("MERGE_PIPELINE_GIT_PRIVATE_ENDPOINTS must contain HTTPS origin=CIDR entries")
		}
		t.private[origin.Host] = append(t.private[origin.Host], network.Masked())
	}
	return t, nil
}

// BoundHTTPClient validates the configured HTTPS base and binds all dials to
// its exact origin. Callers use the returned base when building requests.
func (t *Transport) BoundHTTPClient(base string) (*url.URL, *http.Client, error) {
	origin, err := Endpoint(base)
	if err != nil {
		return nil, nil, err
	}
	return origin, t.httpClient(origin), nil
}

func (t *Transport) httpClient(origin *url.URL) *http.Client {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		TLSHandshakeTimeout:    5 * time.Second,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || host != origin.Hostname() || port != originPort(origin) {
				return nil, errUnapproved
			}
			ips, err := t.resolve(ctx, origin)
			if err != nil {
				return nil, err
			}
			lastErr := errUnapproved
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
	return limits.ProviderClient(transport)
}

func (t *Transport) resolve(ctx context.Context, origin *url.URL) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", origin.Hostname())
	if err != nil {
		return nil, err
	}
	approved := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if t.allowed(origin.Host, ip.Unmap()) {
			approved = append(approved, ip.Unmap())
		}
	}
	if len(approved) == 0 {
		return nil, errUnapproved
	}
	return approved, nil
}

func originPort(origin *url.URL) string {
	if origin.Port() == "" {
		return "443"
	}
	return origin.Port()
}

var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

func (t *Transport) allowed(origin string, ip netip.Addr) bool {
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	approved := t.private[origin]
	for _, prefix := range approved {
		if prefix.Contains(ip) {
			return true
		}
	}
	if len(approved) != 0 || !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, network := range specialNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}
