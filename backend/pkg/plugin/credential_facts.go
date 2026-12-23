package plugin

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The value-free facts of the credentials, and the hook that tells of their changes (resource.CredentialFactsSource).

// credentialFactsTimeout bounds one read of the facts: a store that is being reset, or does not answer, leaves them unknown.
const credentialFactsTimeout = 2 * time.Second

var _ resource.CredentialFactsSource = (*pluginManager)(nil)

// CredentialFacts reads what the host holds of credentials. It reads the list of the records, the records of recipes and
// of bindings, and never the record of a credential that was entered, which holds material. Any read that fails leaves
// the whole unknown: a part would close what it does not hold.
func (pm *pluginManager) CredentialFacts(ctx context.Context) resource.CredentialFacts {
	stored := pm.credentialBinds.stored
	if stored == nil {
		return unknownFacts()
	}
	ctx, cancel := context.WithTimeout(keycustody.WithoutPrompts(ctx), credentialFactsTimeout)
	defer cancel()
	// The store takes its own mutex with no context, and a keychain dialog can hold it, so the read is made on a goroutine that
	// the caller stops waiting for.
	if err := pm.credentialBinds.facting.enter(ctx); err != nil {
		return unknownFacts()
	}
	read := make(chan resource.CredentialFacts, 1)
	go func() {
		defer pm.credentialBinds.facting.leave()
		read <- pm.readCredentialFacts(ctx, stored)
	}()
	select {
	case facts := <-read:
		return facts
	case <-ctx.Done():
		return unknownFacts()
	}
}

func unknownFacts() resource.CredentialFacts {
	return resource.CredentialFacts{
		Known: false, Credentials: nil, Bindings: nil, Issuers: nil, BoundPlugins: nil,
		Damaged: func(string, string) bool { return false },
	}
}

func (pm *pluginManager) readCredentialFacts(ctx context.Context, stored *StoredCredentials) resource.CredentialFacts {
	facts := resource.CredentialFacts{Known: true, Credentials: nil, Bindings: nil, Issuers: nil, BoundPlugins: nil, Damaged: nil}
	var err error
	if facts.Credentials, err = stored.records.credentialFacts(ctx); err != nil {
		return unknownFacts()
	}
	var damaged map[string]bool
	if facts.Bindings, damaged, err = stored.records.bindingFacts(ctx); err != nil {
		return unknownFacts()
	}
	facts.Damaged = func(plugin, connection string) bool { return damaged[bindingRecordID(plugin, connection)] }

	b := &pm.credentialBinds
	b.mu.Lock()
	for _, plugin := range slices.Sorted(maps.Keys(b.processes)) {
		facts.BoundPlugins = append(facts.BoundPlugins, plugin)
		for _, declared := range b.processes[plugin].declarations.Issuers {
			facts.Issuers = append(facts.Issuers, resource.CredentialIssuerFact{Plugin: plugin, Issuer: declared.ID})
		}
	}
	b.mu.Unlock()
	return facts
}

// credentialFacts is the credentials of the host, in order of id.
func (c *CredentialRecords) credentialFacts(ctx context.Context) ([]resource.CredentialFact, error) {
	view, err := c.HostView(ctx)
	if err != nil {
		return nil, err
	}
	summaries, err := view.ListWithDamaged(ctx)
	if err != nil {
		return nil, err
	}
	facts := make([]resource.CredentialFact, 0, len(summaries))
	for _, summary := range summaries {
		if isJournalSummary(summary) {
			continue
		}
		fact := resource.CredentialFact{ID: summary.ID, Issued: false, Unreadable: false, IssuerPlugin: "", Issuer: "", Inputs: nil}
		switch _, entered := decodeStoredMeta(summary.Kind, summary.Meta); {
		case summary.Damaged:
			fact.Unreadable = true
		case entered:
		case isIssuedSummary(summary):
			there, readErr := recipeFact(ctx, view, &fact)
			switch {
			case readErr != nil:
				return nil, readErr
			case !there:
				continue
			}
		default:
			fact.Unreadable = true
		}
		facts = append(facts, fact)
	}
	return facts, nil
}

// recipeFact fills the fact of a recipe, and says whether its record is still there. The names of its inputs are in its
// secret, which holds no material, so the record is read. A record that cannot be decoded is there and unreadable.
func recipeFact(ctx context.Context, view *OwnerRecords, fact *resource.CredentialFact) (bool, error) {
	record, err := view.Get(ctx, fact.ID)
	switch {
	case errors.Is(err, credentialstore.ErrNotFound):
		return false, nil
	case errors.Is(err, credentialstore.ErrRecordDamaged):
		fact.Unreadable = true
		return true, nil
	case err != nil:
		return false, err
	}
	defer record.Wipe()
	recipe, issued := decodeIssuedMeta(record.Kind, record.Meta)
	var inputs map[string]credentialhost.CredentialID
	if issued {
		_, inputs, issued = decodeIssuedSecret(record.Secret(), recipe.parameterCount, recipe.inputCount)
	}
	if !issued {
		fact.Unreadable = true
		return true, nil
	}
	fact.Issued, fact.IssuerPlugin, fact.Issuer = true, recipe.issuerPlugin, recipe.issuer
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		fact.Inputs = append(fact.Inputs, string(inputs[name]))
	}
	return true, nil
}

// bindingFacts is the bound slots of every connection, in order of plugin, connection and slot, and the ids of the records
// of bindings that cannot be read.
func (c *CredentialRecords) bindingFacts(ctx context.Context) ([]resource.CredentialBindingFact, map[string]bool, error) {
	store, err := c.storeFor(ctx)
	if err != nil {
		return nil, nil, err
	}
	// Only the owners are taken from this listing: each owner's records are read through its own view, which settles what
	// an uninstall of it left owed.
	listed, err := store.ListWithDamaged(ctx, "", credentialstore.KindBinding)
	if err != nil {
		return nil, nil, err
	}
	owners := make([]string, 0, len(listed))
	for _, summary := range listed {
		owners = append(owners, summary.Owner)
	}
	slices.Sort(owners)

	var facts []resource.CredentialBindingFact
	damaged := make(map[string]bool)
	for _, owner := range slices.Compact(owners) {
		view, viewErr := c.OwnerView(ctx, owner)
		if viewErr != nil {
			return nil, nil, viewErr
		}
		records, listErr := view.ListWithDamaged(ctx)
		if listErr != nil {
			return nil, nil, listErr
		}
		for _, summary := range records {
			held, found, readErr := readBinding(ctx, view, owner, summary.ID)
			switch {
			case readErr != nil:
				return nil, nil, readErr
			case found == bindingRecordGone:
			case found != bindingRecordRead:
				damaged[summary.ID] = true
			default:
				for _, slot := range slices.Sorted(maps.Keys(held.slots)) {
					facts = append(facts, resource.CredentialBindingFact{
						Plugin: owner, Connection: held.connection, Slot: slot, Credential: string(held.slots[slot]),
					})
				}
			}
		}
	}
	slices.SortFunc(facts, func(a, b resource.CredentialBindingFact) int {
		return cmp.Or(strings.Compare(a.Plugin, b.Plugin), strings.Compare(a.Connection, b.Connection), strings.Compare(a.Slot, b.Slot))
	})
	return facts, damaged, nil
}
