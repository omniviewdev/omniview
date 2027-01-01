package signals

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	// CursorTTL bounds how long a caller may continue a page, independently of catalog refresh.
	CursorTTL   = 5 * time.Minute
	keyBytes    = 32
	expiryBytes = 8
)

// A hub owns one process-local key, not a table of abandoned pages. Every seal uses a fresh
// random nonce. Provider text never leaves this boundary.
type cursors struct {
	cipher cipher.AEAD
}

func newCursors() cursors {
	var key [keyBytes]byte
	_, _ = rand.Read(key[:])
	// AES-256 and its standard block size satisfy both constructors by construction.
	block, _ := aes.NewCipher(key[:])
	gcm, _ := cipher.NewGCM(block)
	return cursors{cipher: gcm}
}

type cursorBinding [sha256.Size]byte

// Each text is length-prefixed and each optional field has a presence bit. A row request
// has exactly one subject and signal. No delimiter in a name can move a field boundary.
type cursorData []byte

func (d *cursorData) text(values ...string) {
	for _, value := range values {
		*d = binary.AppendVarint(*d, int64(len(value)))
		*d = append(*d, value...)
	}
}

func (d *cursorData) present(yes bool) {
	if yes {
		*d = append(*d, 1)
	} else {
		*d = append(*d, 0)
	}
}

// Bind the original validated request (including explicit versus default limits), not the
// normalized provider query. Principal owner is unique even across scopes of the same session.
func bindCursor(caller invocation.Principal, request ReadRequest) cursorBinding {
	var data cursorData
	data.text(string(caller.Kind()), caller.Owner(), caller.Generation(), string(request.Mode))
	item, rows := request.Subjects[0], request.Window.Rows
	data.text(request.Signals[0], item.PluginID, item.Subject.Route.Connection, string(rows.Order), selectionText(rows.Selection))
	for _, v := range [...]int64{int64(request.MaxRows), int64(request.MaxBytes), rows.Since, rows.Until, int64(rows.Limit)} {
		data = binary.AppendVarint(data, v)
	}
	data.present(item.Subject.Reference != nil)
	if ref := item.Subject.Reference; ref != nil {
		addr := &ref.Address
		data.text(addr.Provider, addr.Authority, addr.Type, addr.ID)
		data = binary.AppendVarint(data, int64(len(addr.Scope)))
		for _, entry := range addr.Scope {
			data.text(entry.Dimension, entry.Value)
		}
		data.present(ref.Incarnation != nil)
		if ref.Incarnation != nil {
			data.text(*ref.Incarnation)
		}
	}
	data.present(item.Subject.Part != nil)
	if part := item.Subject.Part; part != nil {
		data.text(part.Kind, part.Name)
	}
	return sha256.Sum256(data)
}

// Never forward a continuation after a change of source, an epoch change, or retirement.
// Generation numbers are hub-unique, including across eviction and Retire.
func pageRoute(r *reader, key access.Key, slot *pairSlot) [sha256.Size]byte {
	var data cursorData
	owner, provider := r.catalogs[key], r.catalogs[slot.provider]
	data = binary.AppendUvarint(data, owner.generation)
	data = binary.AppendUvarint(data, provider.generation)
	data.text(owner.catalog.Epoch, provider.catalog.Epoch)
	source := slot.desc.Source
	data.text(source.PluginID, source.ConnectionID, source.ProviderID, source.DatasourceUID, source.DatasourceKind)
	data.present(source.Native)
	return sha256.Sum256(data)
}

type page struct {
	bound cursorBinding
	route [sha256.Size]byte
	next  string
}

const pageHeader = expiryBytes + sha256.Size

func (c cursors) seal(p *page, next string) string {
	n := c.cipher.NonceSize()
	token := make([]byte, n, n+c.cipher.Overhead()+pageHeader+len(next))
	_, _ = rand.Read(token)
	nonce := token[:n:n]
	token = binary.BigEndian.AppendUint64(token, uint64(time.Now().Add(CursorTTL).UnixMicro()))
	token = append(token, p.route[:]...)
	token = append(token, next...)
	token = c.cipher.Seal(token[:n], nonce, token[n:], p.bound[:])
	return base64.RawURLEncoding.EncodeToString(token)
}

func (c cursors) size(n int) int {
	return base64.RawURLEncoding.EncodedLen(c.cipher.NonceSize() + c.cipher.Overhead() + pageHeader + n)
}

func (c cursors) open(p *page, token string) error {
	if len(token) > c.size(signals.MaxCursorBytes) || strings.ContainsAny(token, "\r\n") {
		return NewError(ClassInvalid)
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	n := c.cipher.NonceSize()
	if err != nil || len(data) < n+c.cipher.Overhead()+pageHeader {
		return NewError(ClassInvalid)
	}
	plain, err := c.cipher.Open(data[n:n], data[:n], data[n:], p.bound[:])
	if err != nil || len(plain) <= pageHeader || binary.BigEndian.Uint64(plain) <= uint64(time.Now().UnixMicro()) {
		return NewError(ClassInvalid)
	}
	copy(p.route[:], plain[expiryBytes:pageHeader])
	p.next = string(plain[pageHeader:])
	return nil
}
