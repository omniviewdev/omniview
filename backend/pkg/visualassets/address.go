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
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// Where artwork may come from. The address is whatever a chart's author wrote, so it is hostile. canonicalArtwork makes the
// one form of it that is checked, asked for and dialled: before each request, a redirect's included. What the name leads
// to is checked once more when the connection is made.
//
// Behind a proxy that last check is not possible: the proxy looks the name up and connects. A name that this computer
// finds to be private is refused, and so is every name that is not under a public suffix. Where any other name leads is
// the proxy's decision.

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

// canonicalArtwork answers the one form of an artwork address, or nothing for an address that is never asked: only https
// at its usual port, no login, no fragment, and a host that is a name of the internet, never a number.
func canonicalArtwork(raw string) (*url.URL, bool) {
	if len(raw) > artworkMaxURLBytes || strings.ContainsAny(raw, "#\\") {
		return nil, false
	}
	u, err := url.Parse(fileOf(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || len(u.RawQuery) > artworkMaxQueryBytes || len(u.Path) < 2 {
		return nil, false
	}
	if port := u.Port(); port != "" && port != artworkPort {
		return nil, false
	}
	// The transport would turn other digits and letters into these itself, after every check of the name as it was written.
	name, err := idna.Lookup.ToASCII(u.Hostname())
	if err != nil {
		return nil, false
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if !publicName(name) {
		return nil, false
	}
	u.Host = name
	return u, true
}

func approvedArtworkURL(raw string) bool {
	_, approved := canonicalArtwork(raw)
	return approved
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

// publicName reports whether a canonical name is one below a public suffix: `harbor.corp`, `vault.internal`, a single
// word, a number and every other name that only a local network answers are under none.
func publicName(name string) bool {
	for i := range len(name) {
		if c := name[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return false
		}
	}
	// Every spelling of an IPv4 address ends with a number, and no name of the internet does.
	top := name[strings.LastIndexByte(name, '.')+1:]
	if top == "" || (top[0] >= '0' && top[0] <= '9') {
		return false
	}
	suffix, icann := publicsuffix.PublicSuffix(name)
	// A suffix of a company, as `s3.amazonaws.com`, is a server itself. One word that is on no list is no suffix.
	if private := !icann && strings.IndexByte(suffix, '.') > 0; !private && (!icann || suffix == name) {
		return false
	}
	// Two that are on the list and are not of the internet's servers: `home.arpa` is a home network, `onion` another network.
	return top != "arpa" && top != "onion"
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
	if err != nil || strconv.Itoa(int(at.Port())) != artworkPort || !publicIP(at.Addr().Unmap()) || ofThisNetwork(at.Addr().Unmap()) {
		return errArtworkDestination
	}
	return nil
}

// ofThisNetwork reports whether an address is in a network that this computer is in: at home and in an office those of
// IPv6 are public ones.
func ofThisNetwork(ip netip.Addr) bool {
	own, err := net.InterfaceAddrs()
	return err != nil || slices.ContainsFunc(own, func(address net.Addr) bool {
		network, unread := netip.ParsePrefix(address.String())
		return unread == nil && network.Contains(ip)
	})
}

type lookupFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

// chosenProxy is the key of the proxy that was chosen for a request. The transport asks for it again, and by then the
// settings can say another one, or none.
// A name server that is silent about names of the internet is usual behind a proxy, and must not use up the time of the request.
const proxiedLookup = 2 * time.Second

type chosenProxy struct{}

func proxyOf(request *http.Request) (*url.URL, error) {
	proxy, _ := request.Context().Value(chosenProxy{}).(*url.URL)
	if proxy == nil {
		return nil, errArtworkDestination // never direct from here
	}
	return proxy, nil
}

// artworkTransport sends each request, a redirect's included, the way the network settings say. Without a proxy the
// connection is made here and only to a public address. A proxy makes the connection itself, so a name that this machine
// knows to be private is refused before the proxy is asked; the proxy may well be private itself.
type artworkTransport struct {
	proxy           func(*http.Request) (*url.URL, error)
	lookup          lookupFunc
	direct, proxied http.RoundTripper
}

func (t artworkTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if canonical, approved := canonicalArtwork(request.URL.String()); !approved || canonical.String() != request.URL.String() {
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
	ctx, stop := context.WithTimeout(request.Context(), proxiedLookup)
	addresses, err := t.lookup(ctx, "ip", request.URL.Hostname())
	stop()
	if err == nil && slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !publicIP(ip.Unmap()) }) {
		return nil, errArtworkDestination
	}
	return t.proxied.RoundTrip(request.WithContext(context.WithValue(request.Context(), chosenProxy{}, proxy)))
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
		proxied.Proxy = proxyOf
	}
	return &http.Client{Timeout: remoteTimeout, Transport: way, CheckRedirect: followArtwork}
}

// followArtwork lets a redirect through when it is short, and asks the canonical form of the address it names.
func followArtwork(next *http.Request, via []*http.Request) error {
	canonical, approved := canonicalArtwork(next.URL.String())
	if len(via) > artworkMaxRedirects || !approved {
		return errArtworkDestination
	}
	next.URL, next.Host = canonical, ""
	next.Header.Del("Referer")
	return nil
}
