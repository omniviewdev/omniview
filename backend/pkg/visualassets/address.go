package visualassets

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Where artwork may come from. The address is whatever a chart's author wrote, so it is hostile until it has passed every
// check here: approvedArtworkURL before each request, a redirect's included, and the address of the server when it is dialled.

const (
	artworkMaxURLBytes = 512
	// artworkMaxQueryBytes admits the queries that public files carry (`?raw=true`, `?s=200&v=4`) and no login token.
	artworkMaxQueryBytes = 32
	artworkMaxRedirects  = 3
	artworkPort          = "443"

	artworkIdleTimeout = 30 * time.Second
	artworkIdleConns   = 4
	artworkHeaderBytes = 16 << 10
	artworkHeaderWait  = 5 * time.Second
)

var errArtworkDestination = errors.New("artwork destination is not permitted")

// approvedArtworkURL admits the https address of a file on a named host: no login, no port, no fragment, no bare address of
// a machine, and no name that only a local network answers.
func approvedArtworkURL(raw string) bool {
	if len(raw) > artworkMaxURLBytes || strings.ContainsAny(raw, "#\\") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && approvedArtwork(u)
}

// fileOf is the address of the file that a page of GitHub shows: charts often name the page.
func fileOf(raw string) string {
	rest, onGitHub := strings.CutPrefix(raw, "https://github.com/")
	const parts = 4 // owner, repository, "blob", the rest
	if path := strings.SplitN(rest, "/", parts); onGitHub && len(path) == parts && path[2] == "blob" {
		return "https://raw.githubusercontent.com/" + path[0] + "/" + path[1] + "/" + path[3]
	}
	return raw
}

func approvedArtwork(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" || len(u.RawQuery) > artworkMaxQueryBytes || len(u.Path) < 2 {
		return false
	}
	if port := u.Port(); port != "" && port != artworkPort {
		return false
	}
	return publicName(u.Hostname())
}

// publicName reports whether name can be a host of the internet: it has a dot, its last label is no number (which is how
// every spelling of an IPv4 address ends) and it is under no name that is reserved for a local network.
func publicName(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 || strings.ContainsAny(name, ":%") {
		return false
	}
	switch last := name[dot+1:]; last {
	case "local", "localhost", "internal", "lan", "home", "corp", "intranet", "test", "invalid", "example", "onion":
		return false
	default:
		return last[0] < '0' || last[0] > '9'
	}
}

//nolint:gochecknoglobals // Fixed address blocks, read only.
var (
	publicIPv6 = netip.MustParsePrefix("2000::/3")
	// Globally numbered ranges can still be non-public. Exclude shared, test,
	// protocol and transition networks in addition to private and local addresses.
	specialNetworks = [...]netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("168.63.129.16/32"), // a cloud answers here with the logins of its machine
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

func publicIP(ip netip.Addr) bool {
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || (!ip.Is4() && !publicIPv6.Contains(ip)) {
		return false
	}
	return !slices.ContainsFunc(specialNetworks[:], func(block netip.Prefix) bool { return block.Contains(ip) })
}

// publicOnly is the dialler's last word: it sees the address that is about to be connected to, after every lookup, so no
// answer of a name server leads around it.
func publicOnly(_, address string, _ syscall.RawConn) error {
	at, err := netip.ParseAddrPort(address)
	if err != nil || !publicIP(at.Addr().Unmap()) || at.Port() != 443 {
		return errArtworkDestination
	}
	return nil
}

type lookupFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

// artworkTransport sends each request, a redirect's included, the way the network settings say. Without a proxy the
// connection is made here and only to a public address. A proxy makes the connection itself, so a name that this machine
// knows to be private is refused before the proxy is asked; the proxy may well be private itself.
type artworkTransport struct {
	proxy           func(*http.Request) (*url.URL, error)
	lookup          lookupFunc
	direct, proxied http.RoundTripper
}

func (t artworkTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !approvedArtwork(request.URL) {
		return nil, errArtworkDestination
	}
	var proxy *url.URL
	if t.proxy != nil {
		var err error
		if proxy, err = t.proxy(request); err != nil {
			return nil, err
		}
	}
	if proxy == nil {
		return t.direct.RoundTrip(request)
	}
	addresses, err := t.lookup(request.Context(), "ip", request.URL.Hostname())
	if err == nil && slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !publicIP(ip.Unmap()) }) {
		return nil, errArtworkDestination
	}
	return t.proxied.RoundTrip(request)
}

// newArtworkClient takes the proxy and the certificate authorities of base (the host's own transport, which follows the
// network settings) and nothing else: no cookies, no login and no referrer.
func newArtworkClient(base *http.Transport) *http.Client {
	transport := func(dialer *net.Dialer) *http.Transport {
		made := new(http.Transport)
		made.DialContext = dialer.DialContext
		made.DisableCompression = true // a compressed answer could grow without a limit
		made.ForceAttemptHTTP2 = true
		made.IdleConnTimeout = artworkIdleTimeout
		made.MaxIdleConns = artworkIdleConns
		made.MaxResponseHeaderBytes = artworkHeaderBytes
		made.ResponseHeaderTimeout = artworkHeaderWait
		made.TLSHandshakeTimeout = artworkHeaderWait
		made.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		if base != nil && base.TLSClientConfig != nil {
			made.TLSClientConfig.RootCAs = base.TLSClientConfig.RootCAs
		}
		return made
	}
	checked, plain := new(net.Dialer), new(net.Dialer)
	checked.Timeout, plain.Timeout = remoteTimeout, remoteTimeout
	checked.Control = publicOnly
	direct, proxied := transport(checked), transport(plain)
	way := artworkTransport{proxy: nil, lookup: net.DefaultResolver.LookupNetIP, direct: direct, proxied: proxied}
	if base != nil {
		way.proxy = base.Proxy
		proxied.Proxy = base.Proxy
	}
	return &http.Client{Timeout: remoteTimeout, Transport: way, CheckRedirect: followArtwork}
}

// followArtwork lets a redirect through when it is short, and the address it names passes the check of a first address.
func followArtwork(next *http.Request, via []*http.Request) error {
	if len(via) > artworkMaxRedirects || !approvedArtwork(next.URL) {
		return errArtworkDestination
	}
	next.Header.Del("Referer")
	return nil
}
