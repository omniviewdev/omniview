package signals

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// FoundObject names something that was found in a connection, for a person to hide: the kind of source that it looks like, where in the connection it is and what
// its plugin knows it by. What has an ID is hidden by it, so that what is made again under its name is shown; one with none, by its place.
type FoundObject struct {
	Type  string `json:"type"`
	Where string `json:"where"`
	ID    string `json:"id,omitempty"`
}

// FoundSource is what was found, as a person may be told it. Inside says that the plugin's address is one that only the inside of a cluster reaches, which is
// never offered: an empty address without it is one that is not known.
type FoundSource struct {
	signals.FoundSource
	Inside bool
}

// FoundAnswer is what a connection holds that a window may be told. More says that it holds more than are said, Hidden is how many of them a person hid and
// ReadKinds are the kinds of object that were read for it: none says nothing of kinds.
type FoundAnswer struct {
	// Served says that the plugin looks for such things at all, and Known that it could say what it found. Only an answer with both says what is there, or that nothing is.
	Served, Known bool

	Sources   []FoundSource
	More      bool
	Hidden    int
	ReadKinds []string
}

// findDeadline is how long a plugin has to say what it found, which it reads from what it holds already.
const findDeadline = 5 * time.Second

var errHiddenUnreadable = errors.New("signals: what was hidden of what was found could not be read")

// hiddenDocument holds what a person hid of what was found. It is its own document, so that a build from before it reads the others as it wrote them.
const (
	hiddenDocument = "hidden"
	maxHidden      = 1024
	maxHiddenBytes = 1 << 20
)

type hiddenFound struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	FoundObject
}

type hiddenDocumentBody struct {
	Version int           `json:"version"`
	Hidden  []hiddenFound `json:"hidden"`
}

// FindSources answers what the connection's plugin says looks like a data source, less what a person hid, for a window that may read the connection: all that
// the plugin sent, which the page cuts to what it shows once it has left out what cannot be offered. The plugin
// answers from what it already reads and contacts nothing. Where it has read nothing yet the answer is not Known, which is not that there is none; a failure is an error. Every text is held to what a
// person may be shown, and an address is left out where a person has to type it to contact it ([foundAddress]). It takes no turn of the connection: a change of
// its settings does not wait for it.
func (h *Hub) FindSources(ctx context.Context, caller invocation.Principal, key access.Key) (FoundAnswer, error) {
	ctx, end := startOp(ctx, "signals.find")
	err := error(NewError(ClassFailed))
	defer end(&err)
	found, err := h.findSources(ctx, caller, key)
	return found, err
}

func (h *Hub) findSources(ctx context.Context, caller invocation.Principal, key access.Key) (FoundAnswer, error) {
	none := FoundAnswer{Served: false, Known: false, Sources: []FoundSource{}, More: false, Hidden: 0, ReadKinds: nil}
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return none, denied()
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	provider, ok := h.providers.Provider(key.Plugin)
	if !ok || provider == nil {
		return none, NewError(ClassUnavailable)
	}
	finder, ok := provider.(signals.SourceFinder)
	if !ok {
		return none, nil
	}
	asked, cancel := context.WithTimeout(ctx, findDeadline)
	defer cancel()
	answer, err := askFinder(asked, finder, key)
	// What was retired or taken away while the plugin answered is not told.
	if now, held := h.providers.Provider(key.Plugin); !held || now != provider {
		return none, NewError(ClassUnavailable)
	}
	if !h.policy.Permits(caller, key) {
		return none, denied()
	}
	if err != nil {
		class := ProviderClassOf(err)
		none.Served = class == ClassUnavailable
		if class == ClassUnsupported || class == ClassUnavailable {
			return none, nil
		}
		return none, NewError(class)
	}
	var hidden hiddenSet
	if h.saved != nil {
		hidden = h.saved.hiddenOf(key)
	}
	cleaned := answer.Cleaned()
	// In the plugin's order, which gives each type and namespace its turn: the first few that a page shows are then not all of one.
	out := FoundAnswer{Served: true, Known: true, Sources: []FoundSource{}, More: cleaned.More, Hidden: 0, ReadKinds: cleaned.ReadKinds}
	// The words of a kind are the plugin's: none that reads as a secret is told, and an answer cannot be told without one.
	if slices.ContainsFunc(out.ReadKinds, looksSecret) {
		return none, NewError(ClassFailed)
	}
	for _, one := range cleaned.Sources {
		// The SDK leaves out a text with a control or a format character, a secret as a whole, and what is no URL; the words of a text are the host's to look at.
		if looksSecret(one.Name) || looksSecret(one.Where) || looksSecret(one.Address) {
			out.More = true
			continue
		}
		if looksSecret(one.ID) {
			one.ID = ""
		}
		if hidden.holds(one) {
			out.Hidden++
			continue
		}
		// A plugin that says nothing of it names what is inside a cluster by its address there.
		inside := one.Reach == signals.ReachInside || one.Reach == signals.ReachUnknown && insideCluster(one.Address)
		if inside {
			one.Address = ""
		}
		one.Address = foundAddress(one.Address)
		out.Sources = append(out.Sources, FoundSource{FoundSource: one, Inside: inside})
	}
	return out, nil
}

// askFinder asks the plugin, in a span of its own: that it could not say is an answer to the window, and a failure in the trace. That it looks for no sources is none.
func askFinder(ctx context.Context, finder signals.SourceFinder, key access.Key) (signals.FoundSources, error) {
	ctx, end := startOp(ctx, "signals.find.call", attribute.String("signals.plugin", key.Plugin))
	failure := error(NewError(ClassFailed))
	defer end(&failure)
	answer, err := finder.FindSources(ctx, signals.FindSourcesRequest{Connection: key.Connection, Deadline: findDeadline})
	if failure = err; err != nil && ProviderClassOf(err) == ClassUnsupported {
		failure = nil
	}
	return answer, err
}

// HideFound remembers that a person hid these of what was found in the connection.
func (h *Hub) HideFound(_ context.Context, caller invocation.Principal, key access.Key, objects []FoundObject) error {
	if err := h.mayHide(caller, key); err != nil {
		return err
	}
	if len(objects) > signals.MaxFoundSources {
		return NewError(ClassTooLarge)
	}
	for _, object := range objects {
		if object.Type == "" || len(object.Type) > signals.MaxSettingNameBytes || len(object.Where) > signals.MaxFoundWhereBytes || len(object.ID) > signals.MaxFoundIDBytes {
			return NewError(ClassInvalid)
		}
	}
	if err := h.saved.hide(key, objects); err != nil {
		return NewError(ClassFailed)
	}
	return nil
}

// ShowFound brings back what a person hid of what was found in the connection.
func (h *Hub) ShowFound(_ context.Context, caller invocation.Principal, key access.Key) error {
	if err := h.mayHide(caller, key); err != nil {
		return err
	}
	if err := h.saved.forgetHidden(erasure{Plugin: key.Plugin, Connection: key.Connection}); err != nil {
		return NewError(ClassFailed)
	}
	return nil
}

// mayHide says why the caller may not change what is hidden of the connection, and nil where it may.
func (h *Hub) mayHide(caller invocation.Principal, key access.Key) error {
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return denied()
	}
	if err := checkKey(key); err != nil {
		return err
	}
	if h.saved == nil {
		return NewError(ClassUnsupported)
	}
	return nil
}

// insideCluster says whether an address names what only the inside of a cluster reaches: a Service by its name there.
func insideCluster(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".cluster.local")
}

// foundAddress is the address of a found source that a person may be offered to contact, and empty for one that they have to type: one that names this machine,
// a link or a metadata service, one that reads only inside a cluster, or one that is written so that it may be any of them. Nothing is resolved.
func foundAddress(address string) string {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery ||
		parsed.Fragment != "" || parsed.Opaque != "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if ip, bad := netip.ParseAddr(host); bad == nil {
		if ip.Zone() != "" || notOffered(ip.Unmap()) || notOffered(heldIn(ip)) || localTranslation(ip) {
			return ""
		}
		return address
	}
	// A name of one label is of the inside. A last label of digits is an address written another way, which a resolver reads and netip does not.
	dot := strings.LastIndexByte(host, '.')
	if dot < 0 || strings.ContainsFunc(host, notOfAName) || numeric(host[dot+1:]) || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".svc") ||
		strings.HasSuffix(host, ".cluster.local") || host == "metadata.google.internal" || host == "metadata.goog" {
		return ""
	}
	return address
}

// notOffered reports an IP address of this machine, of a link or of a metadata service.
func notOffered(ip netip.Addr) bool {
	// The last two hand a cloud's machine its own credentials, as a link-local address does.
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.String() == "100.100.100.200" || ip.String() == "fd00:ec2::254"
}

// heldIn is the IPv4 address that an IPv6 address holds and so may reach, and the address itself where it holds none: it stands after the prefix of 6to4, and
// else in the last four bytes, of an IPv4-compatible (::/96), an IPv4-translated (::ffff:0:0:0/96) or a NAT64 (64:ff9b::/96) address.
func heldIn(ip netip.Addr) netip.Addr {
	bytes := ip.As16()
	if bytes[0] == 0x20 && bytes[1] == 0x02 {
		return netip.AddrFrom4([4]byte(bytes[2:6]))
	}
	switch [12]byte(bytes[:12]) {
	case [12]byte{}, [12]byte{8: 0xff, 9: 0xff}, [12]byte{1: 0x64, 2: 0xff, 3: 0x9b}: //nolint:mnd // The bytes of a prefix.
		return netip.AddrFrom4([4]byte(bytes[12:]))
	}
	return ip.Unmap()
}

// localTranslation reports an address of 64:ff9b:1::/48, a network's own translation: where in it the address that it reaches stands is that network's to choose.
func localTranslation(ip netip.Addr) bool {
	bytes := ip.As16()
	return [6]byte(bytes[:6]) == [6]byte{1: 0x64, 2: 0xff, 3: 0x9b, 5: 0x01} //nolint:mnd // The bytes of a prefix.
}

func notOfAName(r rune) bool {
	return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
}

func numeric(label string) bool {
	return strings.HasPrefix(label, "0x") || strings.Trim(label, "0123456789") == ""
}

// hiddenSet is what a person hid of one connection, by what each was hidden by.
type hiddenSet struct {
	ids, places, placesWithoutID map[[2]string]bool
}

// holds reports whether the person hid the source: the object of its ID, or else what stands at its place.
func (h hiddenSet) holds(one signals.FoundSource) bool {
	at := [2]string{one.Type, one.Where}
	if one.ID == "" {
		return h.places[at]
	}
	return h.ids[[2]string{one.Type, one.ID}] || h.placesWithoutID[at]
}

func (s *Saved) hiddenOf(key access.Key) hiddenSet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := hiddenSet{ids: map[[2]string]bool{}, places: map[[2]string]bool{}, placesWithoutID: map[[2]string]bool{}}
	for _, one := range s.hidden {
		if one.Plugin != key.Plugin || one.Connection != key.Connection {
			continue
		}
		at := [2]string{one.Type, one.Where}
		out.places[at] = true
		if one.ID == "" {
			out.placesWithoutID[at] = true
		} else {
			out.ids[[2]string{one.Type, one.ID}] = true
		}
	}
	return out
}

func (s *Saved) hide(key access.Key, objects []FoundObject) error {
	defer s.lockWriting()()
	s.mu.Lock()
	for _, object := range objects {
		one := hiddenFound{Plugin: key.Plugin, Connection: key.Connection, FoundObject: object}
		if !slices.Contains(s.hidden, one) {
			s.hidden = append(s.hidden, one)
		}
	}
	// The oldest go first.
	if over := len(s.hidden) - maxHidden; over > 0 {
		s.hidden = slices.Delete(s.hidden, 0, over)
	}
	s.mu.Unlock()
	return s.saveHidden()
}

// forgetHidden takes out what was hidden of what is erased.
func (s *Saved) forgetHidden(erased erasure) error {
	defer s.lockWriting()()
	s.mu.Lock()
	before := len(s.hidden)
	s.hidden = slices.DeleteFunc(s.hidden, func(one hiddenFound) bool {
		return one.Plugin == erased.Plugin && (erased.Connection == "" || one.Connection == erased.Connection)
	})
	changed := len(s.hidden) != before
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.saveHidden()
}

// loadHidden reads what was hidden. A document that cannot be read hides nothing and is written anew by the next change; the error is the host's to report.
func (s *Saved) loadHidden() error {
	document, err := s.store.Load(hiddenDocument, maxHiddenBytes)
	if err != nil || document == nil {
		return err
	}
	var body hiddenDocumentBody
	if json.Unmarshal(document, &body) != nil || body.Version != savedVersion || len(body.Hidden) > maxHidden {
		return errHiddenUnreadable
	}
	s.hidden = body.Hidden
	return nil
}

// saveHidden is called with the writing lock held.
func (s *Saved) saveHidden() error {
	s.mu.RLock()
	body := hiddenDocumentBody{Version: savedVersion, Hidden: slices.Clone(s.hidden)}
	s.mu.RUnlock()
	document, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return s.store.Save(hiddenDocument, document)
}
