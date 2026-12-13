package plugin

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// CredentialService is what the frontend reaches of the credential broker: the Wails service through which a user keeps the
// credentials of the host, which the connections of any plugin authenticate with, and binds them to the slots of those connections. A
// credential is the host's and no plugin's, and a binding is the grant that lets a plugin read it. Material goes in
// through it (CreateCredential, ReplaceCredentialMaterial) and never comes out: every answer is metadata, ids and fixed codes, and
// the one type that holds material (CredentialMaterial) renders as a fixed word whatever prints it. The service decides nothing that the
// manager's API does not: it checks nothing of its own, except that it asks a person before a plugin is let to read a credential that it
// has no grant of (credential_grant.go), and it tells each refusal of that API as a typed apperror.AppError with a stable code and a
// sentence that says what to do next (credential_service_errors.go).
//
// The calls that name a plugin are, until the host-wide calls replace them, a filter: they show and make the part of the host's credentials
// that the forms of that plugin are for, which is the types that its slots and its issuers' inputs take (credentialRegistry). The plugin
// is the way into the host's credentials from a page that shows one plugin, and no owner of what it shows: any plugin's page reaches a
// credential of a type that both take, because the credential is the host's.
//
// What it is given to know, and how a form is built from it:
//
//  1. GetCredentialDeclarations says what a plugin lets a user enter, with the fields of each type and the words that a form shows for them,
//     and the slots of its connections.
//     A plugin that is not loaded, or declares nothing, has none, and says why: that is not an error.
//  2. GetCredentialStoreStatus says whether a credential can be entered at all, and if it cannot why, and whether that clears by
//     itself. A production instance on a build with no keychain says so, which is every build but a macOS one with cgo.
//  3. CreateCredential, ReplaceCredentialMaterial, RenameCredential and DeleteCredential change what is stored, ListCredentials says
//     what is.
//  4. SetCredentialBinding and ClearCredentialBinding bind a connection's slot to a credential, and say when the connection takes
//     it; ListCredentialBindings says what is bound, and which bindings name a credential that is gone. A bind that lets a plugin
//     read a credential that it has no grant of is put to a person first, in a dialog of the host's own (credential_grant.go).
//  5. ResetCredentialStore erases every stored credential and binding of every plugin on this installation, the way out of a store
//     that cannot be used for a reason that only a person ends. It must be asked for by name.
//  6. ListCredentialIssuers, ListCredentialCandidates, CreateIssuedCredential and ResetIssuedCredential keep the credentials that a
//     plugin issues (credential_service_issued.go), which ListCredentials lists beside the ones that were entered, and which are bound
//     to a slot and deleted as those are. The credentials that an issuer reads for one are put to a person as a bind is.
//
// Events (credential_service_events.go) say when to read again.
//
// On a build with no keychain, with nothing stored and no store file, every list is empty, the status says that there is no keychain,
// CreateCredential is refused with the code of that, and nothing is written to the disk by any of it.
//
// What the service is not: a surface for the plugins (they read their credentials as leases, through the registry that the bind
// serves).
//
// Wails binds every exported method of this type, and the audit allowlist (internal/auditgate/policy.json) classifies each: the ones
// that take material or change what a connection authenticates with are denied to a remote audit browser.
type CredentialService struct {
	manager Manager
	emitter resource.EventEmitter
	// approver is who a grant is put to when the plugin has none on record (credential_grant.go). Nil is a host with nobody to ask, which
	// refuses what needs a person's yes.
	approver GrantApprover
	// grants says which (credential, plugin) pairs have a grant on record, and so need no question.
	grants credentialGrants

	mu sync.Mutex
	// told is the status of the store that the service last observed, which it tells again when it changes. It is nil before the first.
	told *CredentialStoreStatus
	// published is the number of the latest read of the status that was told (CredentialRecords.status numbers the reads in the order in
	// which the store was looked at), so that a read that was made earlier never replaces one that was made later.
	published uint64
}

// NewCredentialService returns the service over the manager, which tells the windows its events through emitter, and puts to approver
// what a person has to allow: a plugin that is to read a credential that it has no grant of (credential_grant.go). A nil approver has
// nobody to ask, and refuses it. The manager's credential records must be wired (SetCredentialRecords) before the service is made: it is
// told there of each change to a stored credential, whoever makes it, and of each change of where the lease of an issued credential
// stands.
func NewCredentialService(manager Manager, emitter resource.EventEmitter, approver GrantApprover) *CredentialService {
	s := &CredentialService{
		manager: manager, emitter: emitter, approver: approver, grants: recordedGrants{manager: manager}, mu: sync.Mutex{}, told: nil,
		published: 0,
	}
	if stored := manager.StoredCredentials(); stored != nil {
		stored.observe(s.credentialChanged)
		stored.observeRejections(s.leaseChanged)
		if issued := manager.IssuedCredentials(); issued != nil {
			issued.Cache().Observe(s.leaseChanged)
		}
	}
	return s
}

// GetCredentialDeclarations says what the plugin lets a user enter for its connections to authenticate with, and the slots of those
// connections, from what its credential bind pinned: for each credential type, its ID and the fields of its schema (name, whether it is
// secret, required, its format, whether a form takes several lines, and the most bytes the host keeps of it), and for each slot its
// name and the IDs of the types it takes. A plugin that is not loaded, or declares nothing, has no declarations: the answer says why.
// Each type, field and slot also says how a person should see it (title, description, category, glyph, label, help, example, group,
// default, choices and order): the SDK's own English for a canonical type, and for a type that the plugin declares its words, which a
// type that extends another has from it where it states none, and which a plugin built before the presentation of declarations has
// none of. Whose words they are is told by the type's origin and owner. They are plain text, for a form to show and never to read as markup.
func (s *CredentialService) GetCredentialDeclarations(pluginID string) CredentialDeclarations {
	return s.manager.CredentialDeclarations(pluginID)
}

// GetCredentialStoreStatus says whether a credential can be entered now: usable, or not with a fixed reason and whether it clears by
// itself (retry) or needs a person (user). It creates no file. The store is read as every use of it reads it, and the answer is the
// state that the host sees now; a change of it is told by EventCredentialStoreStatusChanged.
func (s *CredentialService) GetCredentialStoreStatus(ctx context.Context) CredentialStoreStatus {
	status, ok := s.refreshStatus(ctx)
	if !ok {
		// The caller gave up before the host could tell: what it is given is of no use to it, and says nothing of the store.
		return CredentialStoreStatus{Usable: false, Reason: StoredReasonUnavailable, Recovery: StoreRecoveryRetry}
	}
	return status
}

// ListCredentials lists the credentials that the plugin's forms are for, the ones that a user entered and the ones that plugins issue,
// oldest first, without their material: the ID, type, label, the time that it was made and last changed, the revision, the status
// ("ready", "needs-attention", "unreadable" for a record that this host cannot read and "damaged" for one that fails authentication, each
// of which can be deleted) and the kind (CredentialKindStored, CredentialKindIssued). They are the host's credentials of the types that a
// slot of the plugin, or an input of one of its issuers, takes; a record that cannot be read has no type to place, and is listed for every
// plugin, so that it can be deleted. A credential that a plugin issues also says which issuer makes it, what the issuer is asked for and
// where its lease stands for this plugin (CredentialInfo.Issued); a credential that needs attention is one that the host stopped asking the
// issuer for (ResetIssuedCredential). A plugin that has none has an empty list.
func (s *CredentialService) ListCredentials(ctx context.Context, pluginID string) ([]CredentialInfo, error) {
	stored, err := s.stored()
	if err != nil {
		return nil, err
	}
	infos, err := s.listed(ctx, stored, pluginID)
	s.refreshStatus(ctx)
	if err != nil {
		return nil, s.failure(err)
	}
	return infos, nil
}

// GetCredentialPlainFields answers the values of the fields of the credential that its type declares to be no secret (a server, a user
// name, a region), by name, so that the form that replaces the credential's material starts from them. No secret field is in it: a field
// that the type declares a secret now is not, whatever it was when the credential was made, and the value of a field that the type does
// not declare is not. It is read from the record, which a list is not, so it is asked for one credential at a time, by a person who is about
// to replace its material. The credential must be one that the plugin's list shows, and the plugin that declares or takes its type must
// run, because what it declares says which fields are no secret (a credential whose type the host does not know now is refused as a type
// that is not accepted), and a credential that a plugin issues has none.
func (s *CredentialService) GetCredentialPlainFields(ctx context.Context, pluginID, credentialID string) (map[string]string, error) {
	stored, err := s.stored()
	if err != nil {
		return nil, err
	}
	id := credentialhost.CredentialID(credentialID)
	if err = s.shown(ctx, stored, pluginID, id); err != nil {
		return nil, s.failure(err)
	}
	plain, err := stored.PlainFields(ctx, id)
	s.refreshStatus(ctx)
	if err != nil {
		return nil, s.failure(err)
	}
	return plain, nil
}

// CreateCredential keeps a credential that a user entered, which is the host's and which the plugin's forms are for, and answers what is
// known of it without its material. The type must be one that GetCredentialDeclarations lists for the plugin, the label 1 to 256 bytes of
// printable text, and the material the text of the fields of the type, each of which is required unless the type says that it is not. The
// plugin must be running, because what it declares is what the credential is checked against. A store that cannot be used (no keychain, a
// keychain that is locked) refuses it with the code of its reason, and nothing is written.
func (s *CredentialService) CreateCredential(
	ctx context.Context, pluginID string, request CreateCredentialRequest,
) (CredentialInfo, error) {
	stored, err := s.stored()
	if err != nil {
		return CredentialInfo{}, err
	}
	if err = s.offered(pluginID, request.Type); err != nil {
		return CredentialInfo{}, s.failure(err)
	}
	material, wipe := request.Material.copies()
	defer wipe()
	id, err := stored.Create(ctx, NewCredential{Type: request.Type, Label: request.Label, Material: material})
	s.refreshStatus(ctx)
	if !made(err) {
		return CredentialInfo{}, s.failure(err)
	}
	now := time.Now().UTC()
	return s.readBack(ctx, stored, pluginID, id, CredentialInfo{
		ID: id, Plugin: pluginID, Type: request.Type, Label: request.Label, Created: now, Updated: now, Revision: 1, Status: CredentialReady,
		Kind: CredentialKindStored, Issued: nil,
	}), nil
}

// ReplaceCredentialMaterial replaces what a credential holds with the text that a user entered, and answers what is known of the
// credential without its material, at its new revision. The credential must be one that the plugin's list shows, and the plugin must be
// running with credential support, because what it declares is what the material is checked against (CREDENTIAL_PLUGIN_NOT_BOUND). It keeps
// its type, and the material is checked against it as a new credential's is. Every connection of every plugin that a target rejected it for
// is served it again. A connection that runs on it reads the replacement without a restart. A credential that a plugin issues holds no
// material, and is not found here.
func (s *CredentialService) ReplaceCredentialMaterial(
	ctx context.Context, pluginID, credentialID string, material CredentialMaterial,
) (CredentialInfo, error) {
	stored, err := s.stored()
	if err != nil {
		return CredentialInfo{}, err
	}
	values, wipe := material.copies()
	defer wipe()
	id := credentialhost.CredentialID(credentialID)
	if s.manager.CredentialDeclarations(pluginID).Reason != DeclarationsKnown {
		return CredentialInfo{}, s.failure(ErrCredentialPluginNotBound)
	}
	if err = s.shown(ctx, stored, pluginID, id); err != nil {
		return CredentialInfo{}, s.failure(err)
	}
	known, _ := stored.Info(ctx, id)
	revision, err := stored.Replace(ctx, id, values)
	s.refreshStatus(ctx)
	if !made(err) {
		return CredentialInfo{}, s.failure(err)
	}
	known.ID, known.Plugin, known.Updated, known.Revision, known.Status = id, pluginID, time.Now().UTC(), revision, CredentialReady
	known.Kind = CredentialKindStored
	return s.readBack(ctx, stored, pluginID, id, known), nil
}

// RenameCredential gives a credential that the plugin's list shows another label, and answers what is known of it. It changes nothing that
// a connection that runs on the credential is told, and the revision stays. A credential that a plugin issues is not renamed, and is not
// found here.
func (s *CredentialService) RenameCredential(ctx context.Context, pluginID, credentialID, label string) (CredentialInfo, error) {
	stored, err := s.stored()
	if err != nil {
		return CredentialInfo{}, err
	}
	id := credentialhost.CredentialID(credentialID)
	if err = s.shown(ctx, stored, pluginID, id); err != nil {
		return CredentialInfo{}, s.failure(err)
	}
	known, _ := stored.Info(ctx, id)
	err = stored.Rename(ctx, id, label)
	s.refreshStatus(ctx)
	if !made(err) {
		return CredentialInfo{}, s.failure(err)
	}
	known.ID, known.Plugin, known.Label, known.Updated = id, pluginID, label, time.Now().UTC()
	known.Kind = CredentialKindStored
	return s.readBack(ctx, stored, pluginID, id, known), nil
}

// DeleteCredential removes a credential that the plugin's list shows, including one that the host cannot read. A connection that is bound
// to it, of any plugin, is refused its next start until its slot is bound to another credential or cleared: ListCredentialBindings says
// which bindings are dangling. Deleting it does not revoke it at the service that issued it. It deletes a credential that a plugin issues
// as well: the host drops the lease that it holds of it, and the lease ends of itself.
func (s *CredentialService) DeleteCredential(ctx context.Context, pluginID, credentialID string) error {
	stored, err := s.stored()
	if err != nil {
		return err
	}
	id := credentialhost.CredentialID(credentialID)
	if err = s.shown(ctx, stored, pluginID, id); err != nil {
		return s.failure(err)
	}
	err = stored.Delete(ctx, id)
	s.refreshStatus(ctx)
	if !made(err) {
		return s.failure(err)
	}
	return nil
}

// ResetCredentialStore erases every stored credential and every binding of every plugin on this installation, with the files that the
// host keeps beside the store, and leaves the credential store as a first run finds it. It is the way out of a store that cannot be
// used for a reason that only a person ends (the key is gone from the keychain, the file is damaged, was made by another kind of
// keychain or by a newer version, the list of erasures owed cannot be read), and a way to start again from one that works; it needs no
// answer of the keychain, and a keychain that is locked or fails is no obstacle to it. erase must be CredentialStoreEraseEverything,
// which names what is erased: anything else is refused with CREDENTIAL_RESET_NOT_CONFIRMED, and nothing is erased.
//
// Nothing is stopped. A connection that runs on a stored credential keeps what its plugin holds and the set that was attached to it;
// once the reset has finished, its plugin's next lease of the credential finds it not configured, and the next start of the connection
// finds nothing bound to it: bind credentials that are entered again. A reset that failed may have left the store file, and a store that
// can be read again can still supply what it holds until the reset is made again. The credential and binding lists of the windows are
// stale from the moment it begins, and every window is told (EventCredentialStoreReset) once it has begun, whether it finished or not.
// The answer is the status of the store as GetCredentialStoreStatus says it afterwards, which is told too when it moved: a Go caller gets
// it with the error of a reset that failed, and a Wails binding rejects its promise with the error alone, so a window that needs the
// status after a failed reset reads GetCredentialStoreStatus. The empty status that comes with CREDENTIAL_RESET_NOT_CONFIRMED observes
// nothing of the store. A build with no keychain has nothing to enter
// credentials into afterwards: the reset erases what a store file or a list made elsewhere left there, and the status stays that there
// is no keychain; the sentences that offer the reset in such a build say that it cannot store credentials.
//
// A reset that failed is told as the store's own failures are (CREDENTIAL_STORE_IO for a failure of the file system, the caller's own
// error when it gave up), and is made again, which finishes it. What a failure leaves is in credential_reset.go: the files that the
// store erased are gone, oldest first, the list of erasures owed stays until the store's files are gone, and what the host held in
// memory is forgotten. It is the one call of this service that erases what the user did not choose one by one, so a person who is
// offered it must be told what it erases.
func (s *CredentialService) ResetCredentialStore(ctx context.Context, erase CredentialStoreErasure) (CredentialStoreStatus, error) {
	if erase != CredentialStoreEraseEverything {
		return CredentialStoreStatus{Usable: false, Reason: "", Recovery: ""}, frontendError(ErrCredentialResetNotConfirmed)
	}
	began, err := s.manager.ResetCredentialStore(ctx)
	if began {
		s.emitter.Emit(EventCredentialStoreReset)
	}
	status, ok := s.refreshStatus(ctx)
	if !ok {
		// The caller gave up before the host could tell: what it is given says nothing of the store, as the status does for it.
		status = CredentialStoreStatus{Usable: false, Reason: StoredReasonUnavailable, Recovery: StoreRecoveryRetry}
	}
	return status, s.failure(err)
}

// ListCredentialBindings lists the bindings of the plugin, or of one of its connections when connectionID is not empty, by connection
// and slot: the IDs of the connection, the slot and the credential, whether the plugin still has that credential, and its status. A
// binding whose credential is gone is dangling, and is listed all the same, so that it can be seen and cleared. A connection whose record
// of bindings is damaged is listed as one entry with Damaged set, and no slot and no credential; clearing its binding removes the record.
// A list of every connection cannot name the connection of such an entry, so that only a list for the connection gives one that clears.
func (s *CredentialService) ListCredentialBindings(ctx context.Context, pluginID, connectionID string) ([]CredentialBindingView, error) {
	listed, err := s.manager.CredentialBindings(ctx, pluginID, connectionID)
	var held map[credentialhost.CredentialID]CredentialInfo
	if err == nil && len(listed) != 0 {
		held, err = s.credentialsByID(ctx, pluginID)
	}
	s.refreshStatus(ctx)
	if err != nil {
		return nil, s.failure(err)
	}
	views := make([]CredentialBindingView, 0, len(listed))
	for _, binding := range listed {
		if binding.Damaged {
			views = append(views, CredentialBindingView{
				Plugin: binding.Plugin, Connection: binding.Connection, Slot: "", Credential: "", Exists: false, Status: "", Damaged: true,
			})
			continue
		}
		info, exists := held[binding.Credential]
		view := CredentialBindingView{
			Plugin: binding.Plugin, Connection: binding.Connection, Slot: binding.Slot, Credential: binding.Credential,
			Exists: exists, Status: "", Damaged: false,
		}
		if exists {
			view.Status = info.Status
		}
		views = append(views, view)
	}
	return views, nil
}

// SetCredentialBinding binds the host's credential to the slot of the plugin's connection, in place of the one the slot was bound to, and
// says what became of the connection. The slot must be one that GetCredentialDeclarations lists and the credential one of a type that the
// slot takes. apply is "next-start", which leaves a connection that runs as it is until it is started again, or "now", which stops a
// connection that runs and starts it on the binding at once, unless it has stopped by then, for whatever reason (the result says so:
// stoppedMeanwhile). A binding that was saved as it is asked already is applied to a connection that runs on another set all the same
// (the result is then "restarted"). The binding is saved whatever the restart comes to. A plugin that is not running with credential
// support has its bindings changed by neither this nor ClearCredentialBinding (CREDENTIAL_PLUGIN_NOT_BOUND). A plugin that has no grant
// of the credential yet, which is no binding of its own that names it and no recipe that it issues that reads it, is not bound to it until
// a person allows it, in a dialog that the host shows and no page can answer: the call waits for the answer, and a no, a host with no
// window to ask in, a question that nobody answers in time, a question that is not put because another stands, and one that is not put
// because the person said no to the pair a moment ago are refused (CREDENTIAL_GRANT_DENIED, CREDENTIAL_GRANT_NO_WINDOW,
// CREDENTIAL_GRANT_UNANSWERED, CREDENTIAL_GRANT_BUSY, CREDENTIAL_GRANT_REFUSED_RECENTLY) with nothing changed. Nobody is asked for a
// binding that the host would refuse (a slot that does not take the credential's type, a credential that is not there).
func (s *CredentialService) SetCredentialBinding(
	ctx context.Context, pluginID, connectionID, slot, credentialID string, apply BindingApplyMode,
) (CredentialBindingResult, error) {
	mode, ok := apply.applied()
	if !ok {
		return CredentialBindingResult{}, credentialAppError(nil, otherWords("CREDENTIAL_BINDING_APPLY_INVALID"), "")
	}
	id := credentialhost.CredentialID(credentialID)
	if err := s.manager.CheckCredentialBinding(ctx, pluginID, slot, id); err != nil {
		return CredentialBindingResult{}, s.failure(err)
	}
	if err := s.granted(ctx, pluginID, id, GrantToBind); err != nil {
		return CredentialBindingResult{}, s.failure(err)
	}
	outcome, err := s.manager.SetCredentialBinding(ctx, pluginID, connectionID, slot, id, mode)
	return s.bound(ctx, CredentialBindingChangedPayload{
		PluginID: pluginID, ConnectionID: connectionID, Slot: slot, Change: BindingChangeSet,
	}, outcome, err)
}

// ClearCredentialBinding binds the slot of the plugin's connection to nothing, and says what became of the connection, as
// SetCredentialBinding does. A slot that is bound to nothing is left as it is, and so is one that the plugin no longer declares: it can
// be cleared whatever the plugin declares, while it runs with credential support. Clearing the slot of a connection that runs on it,
// applied now, ends in a start that fails for want of a credential.
func (s *CredentialService) ClearCredentialBinding(
	ctx context.Context, pluginID, connectionID, slot string, apply BindingApplyMode,
) (CredentialBindingResult, error) {
	mode, ok := apply.applied()
	if !ok {
		return CredentialBindingResult{}, credentialAppError(nil, otherWords("CREDENTIAL_BINDING_APPLY_INVALID"), "")
	}
	outcome, err := s.manager.ClearCredentialBinding(ctx, pluginID, connectionID, slot, mode)
	return s.bound(ctx, CredentialBindingChangedPayload{
		PluginID: pluginID, ConnectionID: connectionID, Slot: slot, Change: BindingChangeCleared,
	}, outcome, err)
}

// applied is the manager's choice of when a binding applies, and whether the text is one of the two.
func (m BindingApplyMode) applied() (BindingApply, bool) {
	switch m {
	case BindingApplyModeNextStart:
		return BindingApplyAtNextStart, true
	case BindingApplyModeNow:
		return BindingApplyNow, true
	}
	return BindingApplyAtNextStart, false
}

// bound is what a change of a binding comes to for the frontend: the result when the manager accepted the change, whatever else came of
// it, the event that tells the windows when the change was made, and the error when the change was refused or the caller's context ended.
// A change that the store made and owes its last steps for is made, and no error.
func (s *CredentialService) bound(
	ctx context.Context, change CredentialBindingChangedPayload, outcome BindingOutcome, err error,
) (CredentialBindingResult, error) {
	s.refreshStatus(ctx)
	result := CredentialBindingResult{Result: "", StoppedMeanwhile: false, Restart: nil}
	switch outcome.Applied {
	case BindingUnchanged:
		result.Result = BindingResultUnchanged
	case BindingSavedForNextStart:
		result.Result, result.StoppedMeanwhile = BindingResultNextStart, outcome.StoppedMeanwhile
	case BindingRestarted:
		result.Result = BindingResultRestarted
	}
	if outcome.Restart != nil {
		result.Restart = restartFailure(outcome.Restart)
	}
	if outcome.Applied == BindingSavedForNextStart || outcome.Applied == BindingRestarted {
		s.emitter.Emit(EventCredentialBindingChanged, change)
	}
	if err != nil && !errors.Is(err, ErrCredentialCommitIncomplete) {
		return result, s.failure(err)
	}
	return result, nil
}

// credentialsByID is every credential of the host, by ID: the ones that a person entered and the recipes of the ones that plugins issue,
// which a binding names alike, with where the lease of a recipe stands for the plugin.
func (s *CredentialService) credentialsByID(ctx context.Context, pluginID string) (map[credentialhost.CredentialID]CredentialInfo, error) {
	stored, err := s.stored()
	if err != nil {
		return nil, err
	}
	infos, err := s.hostCredentials(ctx, stored, pluginID)
	if err != nil {
		return nil, err
	}
	held := make(map[credentialhost.CredentialID]CredentialInfo, len(infos))
	for _, info := range infos {
		held[info.ID] = info
	}
	return held, nil
}

// shown refuses a credential that the plugin's list does not show as one that is not there: the plugin's page is for the types that it takes or
// declares (shownTo), and a record that cannot be read has no type to place, which every plugin's list shows.
func (s *CredentialService) shown(ctx context.Context, stored *StoredCredentials, pluginID string, id credentialhost.CredentialID) error {
	held, err := s.credentialsByID(ctx, pluginID)
	if err != nil {
		return err
	}
	info, found := held[id]
	if !found || (info.Type != "" && !stored.types().shownTo(pluginID, info.Type)) {
		return ErrCredentialNotFound
	}
	return nil
}

// offered refuses a credential of a type that the plugin's forms do not offer, and a plugin that is not running with credential support:
// what its declarations say is what a credential is entered of.
func (s *CredentialService) offered(pluginID, typeID string) error {
	declarations := s.manager.CredentialDeclarations(pluginID)
	switch {
	case declarations.Reason != DeclarationsKnown:
		return ErrCredentialPluginNotBound
	case !slices.ContainsFunc(declarations.Types, func(declared CredentialTypeDeclaration) bool { return declared.ID == typeID }):
		return invalidCredential(StoredReasonType, "")
	}
	return nil
}

// stored is the manager's stored credentials, or the refusal of a host that has not wired its credential records, which no host the
// application starts is.
func (s *CredentialService) stored() (*StoredCredentials, error) {
	if stored := s.manager.StoredCredentials(); stored != nil {
		return stored, nil
	}
	return nil, frontendError(&CredentialsUnavailableError{Reason: StoredReasonUnavailable})
}

// failure is the error that the frontend is given for a failure of the API, in the words of the host's keychain: a build that has none
// keeps no credential after a reset, and its sentences say that, and not that credentials can be entered again (frontendErrorFor).
func (s *CredentialService) failure(err error) error {
	stored := s.manager.StoredCredentials()
	return frontendErrorFor(err, stored == nil || stored.records.custody != keycustody.KindUnavailable)
}

// readBack is what the store says of the credential just after a change of it that was made, or, when it cannot say (the store was
// locked in between, another window deleted it, the caller gave up), what the host knew of it before the change with the change
// applied; a field that it did not know is left empty. The windows are told of the change
// by event all the same, and read it again.
func (s *CredentialService) readBack(
	ctx context.Context, stored *StoredCredentials, pluginID string, id credentialhost.CredentialID, known CredentialInfo,
) CredentialInfo {
	if info, err := stored.Info(ctx, id); err == nil {
		info.Plugin = pluginID
		return info
	}
	return known
}

// credentialChanged tells the windows that a credential was changed: ids and the kind of change. The windows read the credentials of one
// plugin at a time (the calls that name a plugin are a filter, ListCredentials), and a credential belongs to no plugin, so every plugin that
// runs with credential support is told, and each window reads again the plugins that it shows.
func (s *CredentialService) credentialChanged(change CredentialChangedPayload) {
	stored := s.manager.StoredCredentials()
	if stored == nil {
		return
	}
	for _, pluginID := range stored.types().plugins() {
		change.PluginID = pluginID
		s.emitter.Emit(EventCredentialChanged, change)
	}
}

// refreshStatus reads the state of the credential store, and tells the windows when it is not what the service last said of it. It
// answers false when the caller's context ended before the host could tell.
func (s *CredentialService) refreshStatus(ctx context.Context) (CredentialStoreStatus, bool) {
	stored := s.manager.StoredCredentials()
	if stored == nil {
		return CredentialStoreStatus{Usable: false, Reason: StoredReasonUnavailable, Recovery: StoreRecoveryUser}, true
	}
	status, read, ok := stored.records.status(ctx)
	if !ok {
		return status, false
	}
	s.publishStatus(status, read)
	return status, true
}

// publishStatus tells the windows of a status that was read, when it is not what the service last said of the store. The first read is
// not a change. The reads are numbered in the order in which the store was looked at, and a read that was made earlier than one that
// was already told says nothing new and is not told, whichever of the two callers got here first.
func (s *CredentialService) publishStatus(status CredentialStoreStatus, read uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if read < s.published {
		return
	}
	s.published = read
	changed := s.told != nil && *s.told != status
	seen := status
	s.told = &seen
	if changed {
		s.emitter.Emit(EventCredentialStoreStatusChanged, status)
	}
}
