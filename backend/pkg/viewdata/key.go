package viewdata

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Key is what two readers have in common when they may share one upstream: the audience that both are of, and a digest of the binding's source fields. It is a
// comparable value, so it keys a map, and two audiences never have one key.
//
// The digest is of the fields that name the upstream and of no other. The projection of a reader, whether the reader is shown, and the member of a binding that a
// reader chooses for itself ([ResourcesBinding].First) are left out: two panels that draw other columns, or ask for an early page, of one source share its upstream.
type Key struct {
	audience access.Audience
	digest   [sha256.Size]byte
}

// KeyOf makes the key of a binding for the audience of the caller that reads it, as [access.AudienceOf] says it. It refuses an audience that names nobody: nothing is
// shared with it and nothing is read for it. It refuses a binding that [Decode] would refuse.
//
// The digest is SHA-256 over the canonical JSON of the binding's source fields: the keys of every object sorted, the entries of a scope in the order the resource
// package gives them (by dimension, and the values of a selection sorted and without repeats), and a number written as its text. Two spellings of one binding make
// one key; a number written as 1 and as 1.0 in the opaque request of a graph binding, or in the params of a read binding, make two.
func KeyOf(audience access.Audience, binding Binding) (Key, error) {
	var none Key
	if audience.None() {
		return none, resourcev2.NewError(codeForbidden, "Bindings are not opened for this caller.")
	}
	if binding == nil {
		return none, resourcev2.NewError(codeInvalid, "A binding is required.")
	}
	canonical, err := binding.canonical()
	if err != nil {
		return none, err
	}
	return Key{audience: audience, digest: sha256.Sum256(canonical)}, nil
}

// Audience is the audience of the readers that share the key.
func (k Key) Audience() access.Audience { return k.audience }

// String writes the key as text that no two keys write alike: the audience as it writes itself, a slash and the digest in hex. The zero key writes nothing.
func (k Key) String() string {
	if k.audience.None() {
		return ""
	}
	return k.audience.String() + "/" + hex.EncodeToString(k.digest[:])
}

// canonicalOf writes one wire form of a binding as canonical JSON.
func canonicalOf(wire any) ([]byte, error) {
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, refuse("binding", reasonInvalid)
	}
	canonical, err := canonicalJSON(data)
	if err != nil {
		return nil, refuse("binding", reasonInvalid)
	}
	return canonical, nil
}

// canonicalJSON rewrites one JSON value with the keys of its objects sorted at every level, with no space, and with every number as the text it had. The text that it
// returns is the same for the same value however the object keys were ordered. It reads one value: the caller has checked that no text follows it.
func canonicalJSON(data []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var tree any
	if err := decoder.Decode(&tree); err != nil {
		return nil, err
	}
	return json.Marshal(tree)
}
