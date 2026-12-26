package mcprelay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ResourceCollection deliberately retains each source page's claims separately.
// Returned cardinality is not represented as source cardinality or query coverage.
type ResourceCollection struct {
	Records      []ResourceRecord              `json:"records"`
	Target       resourcev2.ReadTarget         `json:"target"`
	Operation    string                        `json:"operation"`
	SourcePages  []resource.SourcePageMetadata `json:"sourcePages"`
	Returned     int                           `json:"returned"`
	Truncated    bool                          `json:"truncated"`
	Continuation *string                       `json:"continuation,omitempty"`
	// Cut says that the reply left records out because they did not fit the size of a reply. Such a reply has no continuation.
	Cut *cutNotice `json:"cut,omitempty"`
	// giveBack makes the continuation that this page was read by good again; nil for a first page.
	giveBack func()
}
type resourceContinuation struct {
	expires     time.Time
	binding     [32]byte
	observation resource.Observation
	pending     []viewdata.HostRecord
	next        *string
	metadata    resource.SourcePageMetadata
	size        int
	// owner is the session whose read it is the rest of, and lifetime is that session's; nil where there is none.
	owner    string
	lifetime context.Context //nolint:containedctx // Asked at the save, under the lock of the store: see saveResourceCursor.
}

// continuationGone answers a continuation that is not held, or is not of the read that brings it: one sentence, which says
// nothing of the continuations of others.
const continuationGone = "This page is gone, or is not of this read. Read it again from the start, without a cursor."

var errContinuationGone = errors.New("the continuation is gone")

const codeContinuationExpired = "CONTINUATION_EXPIRED"

// What is kept of pages that were not read to their end: of at most this many reads, and at most this many bytes. Where a
// new one does not fit, the session that holds the most gives up its oldest, so that a session that holds no more than an
// equal share of the two keeps what it holds, whatever another reads.
const (
	maxResourceCursors     = 128
	maxResourceCursorBytes = 8 << 20
)

var resourceCursors = struct {
	sync.Mutex
	entries map[string]resourceContinuation
	bytes   int
}{entries: make(map[string]resourceContinuation)}

func collectionBinding(ctx context.Context, tool ToolInfo, args resourceArguments, target resourcev2.ReadTarget) [32]byte {
	var query *resourcev2.Value
	if args.Query.Kind != "" {
		query = &args.Query
	}
	encoded, _ := json.Marshal(struct {
		Name     string
		Target   resourcev2.ReadTarget
		Query    *resourcev2.Value
		Language string
		Owner    string
	}{tool.MCPName, target, query, tool.Resource.Language, AuthorityCursorOwner(ctx)})
	return sha256.Sum256(encoded)
}
func saveResourceCursor(state resourceContinuation) (*string, error) {
	encoded, err := json.Marshal(state.pending)
	if err != nil {
		return nil, err
	}
	state.size = len(encoded)
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(random[:])
	state.expires = time.Now().Add(5 * time.Minute)
	if !keepResourceCursor(token, state) {
		// Nothing follows it: the records of this page are given, with no continuation.
		return nil, nil //nolint:nilnil // No continuation is no failure: the records that were read are given.
	}
	return &token, nil
}

// keepResourceCursor holds state under token, and says whether it does: not for a session that ended, nor for a rest that
// is more than all that may be kept.
func keepResourceCursor(token string, state resourceContinuation) bool {
	resourceCursors.Lock()
	defer resourceCursors.Unlock()
	// The pages of a session go when it ends (dropSessionCursors). A read that outlives it keeps none: the context is ended
	// before the pages are dropped, so one of the two sees this one.
	if state.lifetime != nil && state.lifetime.Err() != nil {
		return false
	}
	for key, value := range resourceCursors.entries {
		if time.Now().After(value.expires) {
			dropResourceCursorLocked(key)
		}
	}
	if state.size > maxResourceCursorBytes {
		return false
	}
	for len(resourceCursors.entries) >= maxResourceCursors || resourceCursors.bytes+state.size > maxResourceCursorBytes {
		dropResourceCursorLocked(resourceCursorToDropLocked(state.owner, state.size))
	}
	resourceCursors.entries[token] = state
	resourceCursors.bytes += state.size
	return true
}

// resourceCursorToDropLocked is the continuation that makes room for one of size bytes of owner: the oldest of the session
// that would hold the most with it, by pages where the pages are full and by bytes otherwise. Of two that hold as much,
// owner gives up its own.
func resourceCursorToDropLocked(owner string, size int) string {
	full := len(resourceCursors.entries) >= maxResourceCursors
	weight := func(size int) int {
		if full {
			return 1
		}
		return size
	}
	held := map[string]int{owner: weight(size)}
	for _, state := range resourceCursors.entries {
		held[state.owner] += weight(state.size)
	}
	var drop string
	var most int
	var own bool
	var expires time.Time
	for token, state := range resourceCursors.entries {
		holds, mine := held[state.owner], state.owner == owner
		if drop == "" || holds > most || holds == most && (mine && !own || mine == own && state.expires.Before(expires)) {
			drop, most, own, expires = token, holds, mine, state.expires
		}
	}
	return drop
}

// forgetResourceCursor drops a continuation that no reply carries.
func forgetResourceCursor(token string) {
	resourceCursors.Lock()
	defer resourceCursors.Unlock()
	dropResourceCursorLocked(token)
}

// dropSessionCursors forgets the pages of a session that ended: they hold what the plugin answered.
func dropSessionCursors(session string) {
	resourceCursors.Lock()
	defer resourceCursors.Unlock()
	for token, state := range resourceCursors.entries {
		if strings.HasSuffix(state.owner, cursorOwnerSeparator+session) {
			dropResourceCursorLocked(token)
		}
	}
}

func dropResourceCursorLocked(token string) {
	if state, ok := resourceCursors.entries[token]; ok {
		delete(resourceCursors.entries, token)
		resourceCursors.bytes -= state.size
	}
}

func loadResourceCursor(token string, binding [32]byte, observation resource.Observation) (resourceContinuation, error) {
	resourceCursors.Lock()
	defer resourceCursors.Unlock()
	state, ok := resourceCursors.entries[token]
	if !ok || time.Now().After(state.expires) || state.binding != binding || !state.observation.Same(observation) {
		return resourceContinuation{}, errContinuationGone
	}
	dropResourceCursorLocked(token)
	return state, nil
}

func collectResources(ctx context.Context, service resource.Service, tool ToolInfo, args resourceArguments, target resourcev2.ReadTarget) (ResourceCollection, error) {
	result := ResourceCollection{Records: []ResourceRecord{}, Target: target, Operation: tool.Resource.Operation, SourcePages: []resource.SourcePageMetadata{},
		Returned: 0, Truncated: false, Continuation: nil, Cut: nil, giveBack: nil}
	limit := args.Limit
	if limit == 0 {
		limit = agentout.ListDefault
	}
	if limit > agentout.ListMax {
		return result, fmt.Errorf("resource limit exceeds %d", agentout.ListMax)
	}
	binding := collectionBinding(ctx, tool, args, target)
	if args.Cursor == nil {
		state := resourceContinuation{binding: binding, observation: tool.Resource.Observation, owner: AuthorityCursorOwner(ctx), lifetime: sessionLifetimeOf(ctx)} //nolint:exhaustruct // The pages fill the rest.
		return collectPages(ctx, service, tool, args, target, result, int(limit), state)
	}
	held, err := loadResourceCursor(*args.Cursor, binding, tool.Resource.Observation)
	if err != nil {
		return result, err
	}
	collected, err := collectPages(ctx, service, tool, args, target, result, int(limit), held)
	// A read that fails gave out nothing: its place is kept for another try, as it is where the reply cannot show the page
	// whole. One whose source cannot go on keeps none.
	giveBack := func() { keepResourceCursor(*args.Cursor, held) }
	if err == nil {
		collected.giveBack = giveBack
	} else if !errors.Is(err, errContinuationGone) {
		giveBack()
	}
	return collected, err
}

// collectPages fills result with up to limit records, from what state holds and then from the source.
//
//nolint:gocognit // One pass over the pages of a source, with what is left over kept at its end.
func collectPages(
	ctx context.Context, service resource.Service, tool ToolInfo, args resourceArguments, target resourcev2.ReadTarget,
	result ResourceCollection, limit int, state resourceContinuation,
) (ResourceCollection, error) {
	var records []viewdata.HostRecord
	// expired says that the rest of a list is gone at its source too, where this read followed it: the catalog moved, or the
	// source's own token ran out.
	expired := func(err error) error {
		if code := resourcev2.ErrorCode(err); args.Cursor != nil && (code == codeResetRequired || code == codeContinuationExpired) {
			return errContinuationGone
		}
		return err
	}
	// Even buffered records require fresh native admission against retained discovery.
	if len(state.pending) != 0 {
		admission, ok := service.(interface {
			AdmitObservation(context.Context, string, resourcev2.AccessRoute, string, resourcev2.ReadTarget) error
		})
		if !ok {
			return result, errors.New("resource observation admission unavailable")
		}
		if err := admission.AdmitObservation(ctx, tool.PluginID, tool.Resource.Route, tool.Resource.Operation, target); err != nil {
			return result, expired(err)
		}
		result.SourcePages = append(result.SourcePages, state.metadata)
	}
	pages := 0
	for {
		remaining := limit - len(records)
		if len(state.pending) > remaining {
			records = append(records, state.pending[:remaining]...)
			state.pending = state.pending[remaining:]
			break
		}
		records = append(records, state.pending...)
		state.pending = nil
		if len(records) == limit || (pages > 0 && state.next == nil) || (args.Cursor != nil && pages == 0 && state.next == nil) {
			break
		}
		if pages == 256 {
			break
		}
		var page resource.HostSourcePage
		var err error
		if tool.Resource.Operation == "resource.NativeQuery" {
			page, err = service.NativeQuery(ctx, tool.PluginID, resource.HostNativeQueryRequest{TargetID: tool.MCPName, Request: resourcev2.NativeQueryRequest{Target: target, Language: tool.Resource.Language, Query: args.Query, PageSize: 256, Cursor: state.next}})
		} else {
			page, err = service.Enumerate(ctx, tool.PluginID, resource.HostEnumerateRequest{TargetID: tool.MCPName, Request: resourcev2.EnumerateRequest{Target: target, PageSize: 256, Cursor: state.next}})
		}
		if err != nil {
			return ResourceCollection{}, expired(err)
		}
		pages++
		result.SourcePages = append(result.SourcePages, page.SourcePage)
		state.pending = page.Records
		state.next = page.SourcePage.NextCursor
		state.metadata = page.SourcePage
	}
	result.Records = describeRecords(tool.Resource.Facts, tool.Resource.Descriptor, records)
	result.Returned = len(result.Records)
	result.Truncated = len(state.pending) > 0 || state.next != nil
	if result.Truncated {
		cursor, err := saveResourceCursor(state)
		if err != nil {
			return ResourceCollection{}, err
		}
		result.Continuation = cursor
	}
	return result, nil
}
