package signals

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// FoundObject names something that was found in a connection, for a person to hide: the kind of source that it looks like and where in the connection it is.
type FoundObject struct {
	Type  string `json:"type"`
	Where string `json:"where"`
}

// FoundSource is what was found, as a person may be told it. Inside says that the plugin's address is one that only the inside of a cluster reaches, which is
// never offered: an empty address without it is one that is not known.
type FoundSource struct {
	signals.FoundSource
	Inside bool
}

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

// FindSources answers what the connection's plugin says looks like a data source, less what a person hid, for a window that may read the connection. The plugin
// answers from what it already reads and contacts nothing; an error says that it is not known, which is not that there is none. Every text is held to what a
// person may be shown, and an address is left out where a person has to type it to contact it ([foundAddress]).
func (h *Hub) FindSources(ctx context.Context, caller invocation.Principal, key access.Key) ([]FoundSource, error) {
	ctx, end := startOp(ctx, "signals.find")
	err := error(NewError(ClassFailed))
	defer end(&err)
	found, err := h.findSources(ctx, caller, key)
	return found, err
}

func (h *Hub) findSources(ctx context.Context, caller invocation.Principal, key access.Key) ([]FoundSource, error) {
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return nil, denied()
	}
	if err := checkKey(key); err != nil {
		return nil, err
	}
	// The connection is taken as for its settings, so that a retirement ends what is asked of it.
	op, err := h.beginConfig(ctx, key)
	if err != nil {
		return nil, err
	}
	defer h.endConfig(op)
	provider, ok := h.providers.Provider(key.Plugin)
	if !ok || provider == nil {
		return nil, NewError(ClassUnavailable)
	}
	finder, ok := provider.(signals.SourceFinder)
	if !ok {
		return nil, NewError(ClassUnsupported)
	}
	asked, cancel := context.WithTimeout(op.ctx, RowsDeadline+DeadlineGrace)
	defer cancel()
	answer, err := finder.FindSources(asked, signals.FindSourcesRequest{Connection: key.Connection, Deadline: RowsDeadline})
	if gone := h.configGone(op); gone != nil {
		return nil, gone
	}
	if err != nil {
		return nil, NewError(ProviderClassOf(err))
	}
	if !h.policy.Permits(caller, key) {
		return nil, denied()
	}
	var hidden map[FoundObject]bool
	if h.saved != nil {
		hidden = h.saved.hiddenOf(key)
	}
	out := []FoundSource{}
	for _, one := range answer.Cleaned().Sources {
		// The SDK leaves out a text with a control or a format character, a secret as a whole, and what is no URL; the words of a text are the host's to look at.
		if looksSecret(one.Name) || looksSecret(one.Where) || looksSecret(one.Address) || hidden[FoundObject{Type: one.Type, Where: one.Where}] {
			continue
		}
		inside := insideCluster(one.Address)
		one.Address = foundAddress(one.Address)
		out = append(out, FoundSource{FoundSource: one, Inside: inside})
	}
	return out, nil
}

// HideFound remembers that a person hid these of what was found in the connection.
func (h *Hub) HideFound(_ context.Context, caller invocation.Principal, key access.Key, objects []FoundObject) error {
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return denied()
	}
	if err := checkKey(key); err != nil {
		return err
	}
	if len(objects) > signals.MaxFoundSources {
		return NewError(ClassTooLarge)
	}
	for _, object := range objects {
		if object.Type == "" || len(object.Type) > signals.MaxSettingNameBytes || len(object.Where) > signals.MaxFoundWhereBytes {
			return NewError(ClassInvalid)
		}
	}
	if h.saved == nil {
		return NewError(ClassUnsupported)
	}
	if err := h.saved.hide(key, objects); err != nil {
		return NewError(ClassFailed)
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
		ip = ip.Unmap()
		// The last two hand a cloud's machine its own credentials, as a link-local address does.
		if ip.Zone() != "" || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.String() == "100.100.100.200" || ip.String() == "fd00:ec2::254" {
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

func notOfAName(r rune) bool {
	return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
}

func numeric(label string) bool {
	return strings.HasPrefix(label, "0x") || strings.Trim(label, "0123456789") == ""
}

func (s *Saved) hiddenOf(key access.Key) map[FoundObject]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[FoundObject]bool{}
	for _, one := range s.hidden {
		if one.Plugin == key.Plugin && one.Connection == key.Connection {
			out[one.FoundObject] = true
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

func (s *Saved) loadHidden() {
	document, err := s.store.Load(hiddenDocument, maxHiddenBytes)
	var body hiddenDocumentBody
	switch {
	case err != nil:
	case document == nil:
		return
	default:
		if err = json.Unmarshal(document, &body); err == nil && body.Version == savedVersion && len(body.Hidden) <= maxHidden {
			s.hidden = body.Hidden
			return
		}
	}
	// What cannot be read hides nothing and is left as it is.
	s.hiddenDamaged = true
}

// saveHidden is called with the writing lock held.
func (s *Saved) saveHidden() error {
	s.mu.RLock()
	body := hiddenDocumentBody{Version: savedVersion, Hidden: slices.Clone(s.hidden)}
	damaged := s.hiddenDamaged
	s.mu.RUnlock()
	if damaged {
		return nil
	}
	document, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return s.store.Save(hiddenDocument, document)
}
