package plugin

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What lets a plugin read a credential is a grant: a person's yes, for one credential and one plugin. The host asks for one before it
// writes a record that lets the plugin read the credential, and writes it only on a yes: the binding that SetCredentialBinding makes, and
// the recipe that CreateIssuedCredential makes, whose inputs are credentials that the issuer's plugin reads (a grant for each).
//
// Why a person, and why from Go. The windows of the plugins run in the host's realm, so a plugin's own interface can call every method of
// the credential service that the host's can (docs/ui-next/decisions.md, R10), and nothing that a call says can stand for a yes: the
// service has no method and no argument that says a person agreed. The host puts the question itself, in a window that no page can draw or
// press (GrantApprover), and the call waits for the answer before anything is written. A page can make the host ask, and cannot answer.
//
// Which questions. A binding of a connection that does not name the credential yet, and an input of a recipe for a (credential, plugin) pair that has no grant on
// record. A grant is recorded by the record that it lets be written: the plugin's binding that names the credential, or the recipe whose input names it. Nothing
// else is kept. So another connection of the plugin is asked about before it is bound to the same credential, unless a yes named where it sends, and a grant ends
// when its record does: when the slot is cleared (a binding with no
// slot left is removed), when the connection is removed, when the recipe is deleted or its issuer's plugin is uninstalled, when the plugin
// is uninstalled, and when the store is reset. A credential that is deleted leaves its id in the bindings that named it, which dangle and
// are cleared as any are; the id is random, so they never come to name another credential.
//
// Without a yes nothing is written. A no, a host with no window to ask in, a question that nobody answers in time, and a caller that gives
// up are each a refusal (ErrCredentialGrantDenied, ErrCredentialGrantNoWindow, ErrCredentialGrantUnanswered, and the caller's own
// context), told by a code of its own; a refusal tells the windows nothing, because nothing changed.
//
// What keeps a page from asking without end. A page can make the host ask, so the approver that asks a person does not let it ask
// without end: one question stands at a time, and one that comes while another stands is refused, not queued (ErrCredentialGrantBusy); and
// a pair that the person did not allow is not put again for a while (ErrCredentialGrantRefusedRecently). Both are refusals that put no
// question and write nothing.
//
// Where the grants are looked up. A credential is the host's, and any plugin whose slot takes its type may be bound to one that was entered
// through another's page, so that every first grant of a pair is a person's to give, and is asked for before it is written: the service
// reads the plugin's bindings and the recipes whose issuer it is (recordedGrants), and puts a question for a pair that neither names. That a
// bind or a recipe would be admitted is checked first (Manager.CheckCredentialBinding, IssuedCredentials.CheckInputs), so that a person is
// asked only for what the host would write: a binding of a slot that does not take the credential's type is refused with no question.

var (
	// ErrCredentialGrantDenied: the person was asked, and did not allow the plugin to read the credential. Nothing was written.
	ErrCredentialGrantDenied = errors.New("plugin: the person did not allow the plugin to read the credential")
	// ErrCredentialGrantNoWindow: there was nobody to ask: the host has no window to put the question in, or has no approver. Nothing was
	// written, and nothing is taken for a yes.
	ErrCredentialGrantNoWindow = errors.New("plugin: there is no window to ask in whether the plugin may read the credential")
	// ErrCredentialGrantUnanswered: the question stood until its time was up, and nobody answered it. Nothing was written.
	ErrCredentialGrantUnanswered = errors.New("plugin: nobody answered whether the plugin may read the credential")
	// ErrCredentialGrantBusy: another question whether a plugin may read a credential stands and waits for a person, and a second is not put
	// over it, nor kept to be put behind it. Nothing was written.
	ErrCredentialGrantBusy = errors.New("plugin: another question whether a plugin may read a credential is waiting for an answer")
	// ErrCredentialGrantTargetUnknown: the data source that the binding is for is not one that the plugin has. Nobody is asked, and nothing was written.
	ErrCredentialGrantTargetUnknown = errors.New("plugin: there is no such data source to bind the credential for")
	// ErrCredentialGrantTargetUnread: what the binding is for cannot be read, so that a person could not be told what a yes allows. Nobody is asked, and
	// nothing was written.
	ErrCredentialGrantTargetUnread = errors.New("plugin: what the credential would be used for could not be read")
	// ErrCredentialGrantTargetChanged: what the binding is for was another once the person had said yes than what they were shown. Nothing was written.
	ErrCredentialGrantTargetChanged = errors.New("plugin: what the credential would be used for changed while the person was asked")
	// ErrCredentialGrantRefusedRecently: the question was refused, unanswered or taken back too often a moment ago, and is not put again yet. Nothing
	// was written.
	ErrCredentialGrantRefusedRecently = errors.New("plugin: the person did not allow the plugin to read the credential a moment ago")
)

// GrantPurpose says what the plugin would read the credential for.
type GrantPurpose uint8

const (
	// GrantToBind: a connection of the plugin is bound to the credential, and authenticates with it.
	GrantToBind GrantPurpose = iota + 1
	// GrantToIssue: the plugin is an issuer, and reads the credential as the input of a credential that it issues.
	GrantToIssue
)

// GrantRequest is the question that a person is asked: which plugin would read which credential. It holds the facts that the host knows,
// the ids, the names and the type, and no material. Plugin, PluginName, Label and the words of Recipe are text that a plugin and the user
// chose, and any of it may be long or odd: whoever shows a request to a person shows what Prompt makes of it, which cleans and bounds
// each of them.
type GrantRequest struct {
	Purpose GrantPurpose
	// Plugin is the id of the plugin that would read the credential, and PluginName the name that its manifest gives it, which is empty
	// when the host knows none.
	Plugin     string
	PluginName string
	// Credential is the id of the credential, which says nothing to a person and tells a window which one it is. Label is the user's name
	// for it, and Type the id of its type.
	Credential credentialhost.CredentialID
	Label      string
	Type       string
	// Datasources says that the plugin is a built-in, whose slots are bound for its datasources and not for connections.
	Datasources bool
	// Recipe is what a credential that a plugin issues does: of the credential that would be bound, or of the one being made that reads
	// this credential. It is nil for a binding of a credential that was entered.
	Recipe *GrantRecipe
	// Maker is who the plugin's manifest says made it, which nothing of the host's vouches for: empty when it says nobody.
	Maker string
	// ConnectionID is the connection, or of a built-in the data source, that the binding is for, and empty for an input of a recipe. ConnectionName is what a
	// person calls it, and SendsTo where a data source sends, by origin: whoever asks fills them where it can.
	ConnectionID   string
	ConnectionName string
	SendsTo        []string
	// Bound are the connections, or data sources, that the plugin has the credential bound to already, where the request is for one that is not among them.
	// Covered says that whoever asks found the yes of one of those to name this one too: a data source that sends only where they do. Nothing is asked then.
	Bound   []string
	Covered bool
	// MayName are the settings of a data source, by what its form calls them, that may also name an address that is not in SendsTo, as a proxy's does.
	MayName []access.FactValue
	// Other are its other settings, a switch or a word that is no address.
	Other []access.FactValue
}

// GrantRecipe is what an issuer is asked to make: the label of a credential is its page's to choose, and says nothing of this.
type GrantRecipe struct {
	// Plugin and PluginName are of the issuer's plugin, Issuer its id and Title its own name.
	Plugin     string
	PluginName string
	Issuer     string
	Title      string
	// Candidate is what the issuer signs in as, such as a profile.
	Candidate  string
	Parameters []GrantParameter
	// Inputs are the labels of the credentials that it is made from, told of a binding.
	Inputs []string
}

// CredentialGrantIssuerStoppedError: the question is of an issued credential and the plugin that issues it is not running, so
// that what the credential does cannot be said. Nobody is asked, and nothing was written.
type CredentialGrantIssuerStoppedError struct{ Plugin string }

func (e *CredentialGrantIssuerStoppedError) Error() string {
	return "plugin: the issuer of the credential is not running, so there is nothing to ask a person"
}

// GrantParameter is one value that the issuer is given, by the label that it declares. A secret one has no value here.
type GrantParameter struct {
	Label  string
	Value  string
	Secret bool
}

// GrantApprover puts a grant to a person. It is the host's own: a window that plugin code can reach cannot be one.
type GrantApprover interface {
	// ApproveGrant asks the person, and answers nil only when the person allowed it. Otherwise it answers ErrCredentialGrantDenied for a
	// no, ErrCredentialGrantNoWindow when it could not ask, ErrCredentialGrantUnanswered when nobody answered in time,
	// ErrCredentialGrantBusy when another question stands and ErrCredentialGrantRefusedRecently when the person did not allow the pair a
	// moment ago (neither of which puts a question), or the error of the context when the caller gave up; any other error is a refusal as
	// well, told in words that say nothing of it. It returns when the question is decided or given up, and holds nothing that the caller
	// needs afterwards. An approver that asks a person must not let a page make it ask without end: it puts at most one question at a
	// time, which stands until a person has answered it.
	ApproveGrant(ctx context.Context, request GrantRequest) error
}

// credentialGrants says whether a yes is on record, so that nobody is asked for it.
type credentialGrants interface {
	// recorded answers, for a binding of the connection, whether that connection has the credential bound, and else which connections of the plugin do, each once;
	// and for an input of a recipe, which names no connection, whether a recipe of the plugin reads the credential: a binding is no
	// yes to issue other credentials from it.
	recorded(ctx context.Context, pluginID, connectionID string, id credentialhost.CredentialID) (bool, []string, error)
}

// recordedGrants is the grants that the host's records hold: for a binding the plugin's bindings that name the credential, and for an input the recipes of an issuer
// whose inputs do. The records
// are read at each call, so that a grant ends with the record that made it, and a lookup that fails is the failure of the call.
type recordedGrants struct{ manager Manager }

func (g recordedGrants) recorded(ctx context.Context, pluginID, connectionID string, id credentialhost.CredentialID) (bool, []string, error) {
	bindings, err := g.manager.CredentialBindings(ctx, pluginID, "")
	if err != nil {
		return false, nil, err
	}
	var bound []string
	for _, binding := range bindings {
		if binding.Credential == id && !slices.Contains(bound, binding.Connection) {
			bound = append(bound, binding.Connection)
		}
	}
	if connectionID != "" {
		return slices.Contains(bound, connectionID), bound, nil
	}
	issued := g.manager.IssuedCredentials()
	if issued == nil {
		return false, nil, nil
	}
	recipes, err := issued.List(ctx)
	if err != nil {
		return false, nil, err
	}
	return slices.ContainsFunc(recipes, func(recipe IssuedCredentialInfo) bool {
		return recipe.IssuerPlugin == pluginID && slices.Contains(slices.Collect(maps.Values(recipe.Inputs)), id)
	}), nil, nil
}

// granted makes sure that a person let the plugin read the credential, before anything is written that lets it, and answers the refusal otherwise. For a binding a
// yes that is on record is the binding of that connection: another connection is asked about, unless whoever asks finds that a yes named it too
// (GrantRequest.Bound). For an input of a recipe only a recipe of the pair is one. It holds no lock of the store while it waits for the person, and reads the
// store for no more than what a person needs to be told: whose credential it is and what it is. A credential that the plugin cannot name is not asked about, and is
// refused as one that is not there, and one whose record cannot be read as one that is unreadable: there is nothing to tell a person of either.
// made is the recipe that reads the credential, for a question about an input, and nil for a binding.
func (s *CredentialService) granted(
	ctx context.Context, pluginID, connectionID string, id credentialhost.CredentialID, purpose GrantPurpose, made *GrantRecipe,
) error {
	recorded, bound, err := s.grants.recorded(ctx, pluginID, connectionID, id)
	if err != nil || recorded {
		return err
	}
	request, err := s.grantRequest(ctx, pluginID, id, purpose)
	if err != nil {
		return err
	}
	request.Recipe, request.ConnectionID, request.Bound = made, connectionID, bound
	if purpose == GrantToBind && isIssuedID(id) {
		if request.Recipe, err = s.boundRecipe(ctx, id); err != nil {
			return err
		}
	}
	if s.approver == nil {
		return ErrCredentialGrantNoWindow
	}
	return s.approver.ApproveGrant(ctx, request)
}

// grantedInputs makes sure that a person let the issuer's plugin read each credential that a recipe is given for its inputs: one question
// for each credential, in the order of the names of the inputs. An input that the plugin cannot name is refused as the recipe refuses it,
// and says no name, because the caller chose the name and the issuer may not declare it.
func (s *CredentialService) grantedInputs(ctx context.Context, recipe NewIssuedCredential, inputs map[string]string) error {
	asked := make(map[string]struct{}, len(inputs))
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		id := inputs[name]
		if _, done := asked[id]; done {
			continue
		}
		asked[id] = struct{}{}
		made, err := s.grantRecipe(recipe.IssuerPlugin, recipe.Issuer, recipe.Candidate, recipe.Parameters)
		if err != nil {
			return err
		}
		err = s.granted(ctx, recipe.IssuerPlugin, "", credentialhost.CredentialID(id), GrantToIssue, made)
		if errors.Is(err, ErrCredentialNotFound) {
			return invalidIssued(IssuedReasonInputCredential)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// grantRequest is what a person is told of the pair: the plugin by its id and its name, and the credential by its label and its type.
func (s *CredentialService) grantRequest(
	ctx context.Context, pluginID string, id credentialhost.CredentialID, purpose GrantPurpose,
) (GrantRequest, error) {
	held, err := s.credentialsByID(ctx)
	if err != nil {
		return GrantRequest{}, err
	}
	info, found := held[id]
	switch {
	case !found:
		return GrantRequest{}, ErrCredentialNotFound
	case info.Kind == "":
		return GrantRequest{}, &CredentialsUnavailableError{Reason: StoredReasonRecordUnreadable, Advice: ""}
	}
	meta, err := s.manager.GetPluginMeta(pluginID)
	if err != nil {
		return GrantRequest{}, ErrCredentialPluginNotBound
	}
	builtin, _ := s.manager.(interface{ takesBuiltinCredentials(pluginID string) bool })
	return GrantRequest{
		Purpose: purpose, Plugin: pluginID, PluginName: meta.Name, Credential: id, Label: info.Label, Type: info.Type,
		Datasources: builtin != nil && builtin.takesBuiltinCredentials(pluginID), Recipe: nil, Maker: makerOf(meta), ConnectionID: "", ConnectionName: "", SendsTo: nil,
	}, nil
}

// makerOf is who the manifest says made the plugin: its author, else the first of its maintainers.
func makerOf(meta config.PluginMeta) string {
	if meta.Author != nil && meta.Author.Name != "" {
		return meta.Author.Name
	}
	if len(meta.Maintainers) != 0 {
		return meta.Maintainers[0].Name
	}
	return ""
}

// boundRecipe is what the recipe of an issued credential does. A recipe that cannot be read is nothing to ask about.
func (s *CredentialService) boundRecipe(ctx context.Context, id credentialhost.CredentialID) (*GrantRecipe, error) {
	issued, err := s.issued()
	if err != nil {
		return nil, err
	}
	recipe, err := issued.Info(ctx, id)
	if err != nil {
		return nil, err
	}
	does, err := s.grantRecipe(recipe.IssuerPlugin, recipe.Issuer, recipe.Candidate, recipe.Parameters)
	if err != nil || len(recipe.Inputs) == 0 {
		return does, err
	}
	held, err := s.credentialsByID(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(recipe.Inputs)) {
		does.Inputs = append(does.Inputs, held[recipe.Inputs[name]].Label)
	}
	return does, nil
}

// grantRecipe is what a person is told of a recipe: its values by the labels that the issuer declares, in the order in which it declares
// them, and of a value that it declares secret only that it is set. A value that it does not declare, which no recipe that the host made
// of this declaration holds, is told as a secret one is. An issuer that is not running has declared nothing, and there is then
// no question to put: a plugin's page can have it reload, and a question that left the values out could still be allowed.
func (s *CredentialService) grantRecipe(plugin, issuer, candidate string, values map[string]string) (*GrantRecipe, error) {
	declarer, ok := s.manager.(interface {
		issuerDeclaration(plugin, issuer string) (credential.IssuerDeclaration, bool)
	})
	if !ok {
		return nil, &CredentialGrantIssuerStoppedError{Plugin: plugin}
	}
	declared, ok := declarer.issuerDeclaration(plugin, issuer)
	if !ok {
		return nil, &CredentialGrantIssuerStoppedError{Plugin: plugin}
	}
	recipe := &GrantRecipe{
		Plugin: plugin, PluginName: "", Issuer: issuer, Title: declared.Title, Candidate: candidate, Parameters: nil, Inputs: nil,
	}
	if meta, err := s.manager.GetPluginMeta(plugin); err == nil {
		recipe.PluginName = meta.Name
	}
	told := make(map[string]bool, len(values))
	for _, field := range declared.Parameters {
		value, set := values[field.Name]
		if !set {
			continue
		}
		told[field.Name] = true
		parameter := GrantParameter{Label: cmp.Or(field.Label, field.Name), Value: value, Secret: field.Secret}
		if field.Secret {
			parameter.Value = ""
		}
		recipe.Parameters = append(recipe.Parameters, parameter)
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if !told[name] {
			recipe.Parameters = append(recipe.Parameters, GrantParameter{Label: name, Value: "", Secret: true})
		}
	}
	return recipe, nil
}

// The bounds of what a question says of a plugin or a credential, in characters, and the words of it that are the host's own.
const (
	maxGrantPluginID   = 64
	maxGrantPluginName = 48
	maxGrantLabel      = 64
	maxGrantType       = 64
	// maxGrantParameters is the most that an issuer declares (the SDK's credentialwire.MaxParameters), so that all are shown.
	maxGrantParameters = 16
	maxGrantParameter  = 48
	// maxGrantValue keeps a role's ARN whole, maxGrantRead is what is read of a value to say how much of it is left out, and
	// maxGrantLine is the most that any line of a question holds.
	maxGrantValue = 160
	maxGrantRead  = 4096
	maxGrantLine  = 240
)

// Rows is the question as the window draws it: the title with its names as values, the rows, and the sentence of how far a yes reaches. The labels are the host's,
// and every value is drawn as a value; each is one line of printable text and bounded, as in [GrantRequest.Prompt], except an address, which is whole.
func (r GrantRequest) Rows() ([]access.TitlePart, []access.Fact, string) {
	plugin := grantText(r.Plugin, maxGrantPluginID)
	name := cmp.Or(grantText(r.PluginName, maxGrantPluginName), plugin)
	label := cmp.Or(grantText(r.Label, maxGrantLabel), "(no name)")
	title := []access.TitlePart{
		{Text: "Let ", Value: false, Name: ""}, {Text: name, Value: true, Name: ""}, {Text: " use ", Value: false, Name: ""},
		{Text: label, Value: true, Name: ""}, {Text: "?", Value: false, Name: ""},
	}
	rows := grantRows{facts: nil}
	rows.add("Credential", grantValue(label, grantText(grantTypeTitle(r.Type), maxGrantType)))
	r.targetRows(&rows)
	if r.Recipe != nil {
		r.Recipe.rows(&rows)
	}
	id := plugin
	if name == plugin {
		id = ""
	}
	rows.add("Asked by", grantValue(name, id))
	if maker := grantText(r.Maker, maxGrantPluginName); maker != "" {
		rows.add("Made by", access.FactValue{Text: maker, Was: "", Note: "", Help: "As the plugin says.", Warn: "", Address: false})
	}
	until, reach := r.howFar()
	rows.add("Until", grantValue(until, ""))
	return title, rows.facts, reach
}

// grantRows gathers the rows of a question, each with its values; a row with none is left out.
type grantRows struct{ facts []access.Fact }

func (g *grantRows) add(label string, values ...access.FactValue) {
	if len(values) != 0 {
		g.facts = append(g.facts, access.Fact{Label: label, Values: values})
	}
}

func grantValue(text, note string) access.FactValue {
	return access.FactValue{Text: text, Was: "", Note: note, Help: "", Warn: "", Address: false}
}

// targetRows are the connection that a binding is for, or the data source, where it sends and which other settings may name an address.
func (r GrantRequest) targetRows(rows *grantRows) {
	if r.ConnectionID == "" {
		return
	}
	name := cmp.Or(grantText(r.ConnectionName, maxGrantLabel), grantText(r.ConnectionID, maxGrantPluginID))
	if !r.Datasources {
		value := grantValue(name, "connection")
		value.Connection = access.ConnectionRef{Plugin: r.Plugin, Connection: r.ConnectionID}
		rows.add("For", value)
		rows.add("Address", grantValue("Not known to Omniview", ""))
		return
	}
	rows.add("For", grantValue(name, "data source"))
	sends := make([]access.FactValue, 0, len(r.SendsTo))
	for _, address := range r.SendsTo {
		warn := ""
		if strings.HasPrefix(address, "http://") {
			warn = "Not encrypted"
		}
		sends = append(sends, access.FactValue{Text: grantText(address, maxGrantRead), Was: "", Note: "", Help: "", Warn: warn, Address: true})
	}
	if len(sends) == 0 {
		sends = []access.FactValue{grantValue("No address in its settings", "")}
	}
	rows.add("Sends to", sends...)
	rows.add("May name an address", grantSettings(r.MayName)...)
	rows.add("Other settings", grantSettings(r.Other)...)
}

// grantSettings is settings of a data source as rows' values, escaped and cut.
func grantSettings(settings []access.FactValue) []access.FactValue {
	out := make([]access.FactValue, 0, len(settings))
	for _, setting := range settings {
		out = append(out, grantValue(grantText(setting.Text, maxGrantRead), grantText(setting.Note, maxGrantParameter)))
	}
	return out
}

// rows is what a recipe does, as [GrantRecipe.lines] says it.
func (r *GrantRecipe) rows(rows *grantRows) {
	id := grantText(r.Plugin, maxGrantPluginID)
	rows.add("Issued by", grantValue(cmp.Or(grantText(r.PluginName, maxGrantPluginName), id), id))
	rows.add("Issuer", grantValue(cmp.Or(grantText(r.Title, maxGrantLabel), grantText(r.Issuer, maxGrantLabel)), ""))
	rows.add("Signs in as", grantValue(grantText(r.Candidate, maxGrantValue), ""))
	inputs := make([]access.FactValue, 0, len(r.Inputs))
	for _, input := range r.Inputs {
		inputs = append(inputs, grantValue(cmp.Or(grantText(input, maxGrantLabel), "(no name)"), ""))
	}
	rows.add("Made from", inputs...)
	parameters := make([]access.FactValue, 0, len(r.Parameters))
	for i, parameter := range r.Parameters {
		if i == maxGrantParameters {
			parameters = append(parameters, grantValue("and "+strconv.Itoa(len(r.Parameters)-i)+" more", ""))
			break
		}
		shown := "(set, not shown)"
		if !parameter.Secret {
			shown = grantText(parameter.Value, maxGrantValue)
		}
		parameters = append(parameters, grantValue(shown, grantText(parameter.Label, maxGrantParameter)))
	}
	rows.add("Parameters", parameters...)
}

// howFar is until when the plugin may read the credential, and how far the yes reaches: another connection is asked about, and a data source that sends elsewhere.
func (r GrantRequest) howFar() (string, string) {
	if r.Purpose != GrantToBind {
		return "the credentials it issues from this one are deleted", "Also covers other credentials it issues from this one, now and later."
	}
	if !r.Datasources {
		return "no connection uses it any more", "Only for this connection."
	}
	const until = "no data source uses it any more"
	switch len(r.SendsTo) {
	case 0:
		return until, "Only for this data source."
	case 1:
		return until, "Only to this address."
	}
	return until, "Only to these addresses."
}

// Prompt is the question in words, as its title and its message: the plugin and the credential in the title, and in the message a line for each fact that decides
// the answer: the plugin and who made it, the credential and its type, where it would be used, what the plugin may then do and for how long, and a sentence of
// advice. Every part that a plugin or a user chose is one line of printable text and at most a few dozen characters (grantText), so that the message is short
// whatever it is made of, and none of it can pass for a line of the host's. It holds no material: there is none in the request.
func (r GrantRequest) Prompt() (string, string) {
	plugin := grantText(r.Plugin, maxGrantPluginID)
	// A name is the plugin's own word: it is quoted, so that it passes neither for the host's nor for the id beside it.
	title := plugin
	if name := grantText(r.PluginName, maxGrantPluginName); name != "" && name != plugin {
		title = grantQuoted(name, maxGrantPluginName)
		plugin = title + " (" + plugin + ")"
	}
	label := grantQuoted(cmp.Or(grantText(r.Label, maxGrantLabel), "(no name)"), maxGrantLabel)
	lines := []string{"Plugin: " + plugin}
	if said := grantText(r.Maker, maxGrantPluginName); said != "" {
		lines = append(lines, "Made by: "+grantQuoted(said, maxGrantPluginName)+", as the plugin says")
	}
	lines = append(lines, "Credential: "+label, "Type: "+grantText(grantTypeTitle(r.Type), maxGrantType))
	lines = append(lines, r.where()...)
	if r.Recipe != nil {
		lines = append(lines, r.Recipe.lines()...)
	}
	use := "It can read the secret values."
	switch {
	case r.Purpose == GrantToBind && r.Datasources:
		use = "It can read the secret values until no data source of it uses this credential."
	case r.Purpose == GrantToBind:
		use = "It can read the secret values until no connection of it uses this credential."
	case r.Purpose == GrantToIssue:
		use = "It can read the secret values to issue other credentials, until those are deleted."
	}
	_, only := r.howFar()
	return "Let " + title + " use " + label + "?", strings.Join(append(lines, use, only), "\n")
}

// where is the connection that a binding is for, or the data source and where it sends. Nothing is said for an input of a recipe.
func (r GrantRequest) where() []string {
	if r.ConnectionID == "" {
		return nil
	}
	name := grantQuoted(cmp.Or(grantText(r.ConnectionName, maxGrantLabel), grantText(r.ConnectionID, maxGrantPluginID)), maxGrantLabel)
	if !r.Datasources {
		return []string{"Connection: " + name, "Address: not known to Omniview"}
	}
	lines := []string{"Data source: " + name}
	if len(r.SendsTo) == 0 {
		lines = append(lines, "No address in its settings.")
	} else {
		// Every address whole: the end of a host says whose it is.
		lines = append(lines, "Sends to:")
		for _, address := range r.SendsTo {
			lines = append(lines, grantText(address, maxGrantRead))
		}
	}
	for _, said := range []struct {
		lead     string
		settings []access.FactValue
	}{{"May also name an address: ", r.MayName}, {"Other settings: ", r.Other}} {
		if len(said.settings) == 0 {
			continue
		}
		quoted := make([]string, len(said.settings))
		for i, setting := range said.settings {
			quoted[i] = grantQuoted(setting.Note, maxGrantParameter)
		}
		lines = append(lines, said.lead+strings.Join(quoted, ", "))
	}
	return lines
}

// lines is what the question says of a recipe. The values are indented under the host's own lines, so that none of them passes for one.
func (r *GrantRecipe) lines() []string {
	plugin := grantText(r.Plugin, maxGrantPluginID)
	if name := grantText(r.PluginName, maxGrantPluginName); name != "" && name != plugin {
		plugin += " (" + grantQuoted(name, maxGrantPluginName) + ")"
	}
	issuer := cmp.Or(grantText(r.Title, maxGrantLabel), grantText(r.Issuer, maxGrantLabel))
	lines := []string{
		"Issued by: " + plugin,
		"Issuer: " + grantQuoted(issuer, maxGrantLabel),
		"Signs in as: " + grantQuoted(r.Candidate, maxGrantValue),
	}
	for _, input := range r.Inputs {
		lines = append(lines, "Made from: "+grantQuoted(cmp.Or(grantText(input, maxGrantLabel), "(no name)"), maxGrantLabel))
	}
	for i, parameter := range r.Parameters {
		if i == maxGrantParameters {
			lines = append(lines, "  and "+strconv.Itoa(len(r.Parameters)-i)+" more")
			break
		}
		value := "(set, not shown)"
		if !parameter.Secret {
			value = grantQuoted(parameter.Value, maxGrantValue)
		}
		lines = append(lines, "  "+grantText(parameter.Label, maxGrantParameter)+": "+value)
	}
	return lines
}

// grantQuoted is a value that a plugin or its page chose, between quotation marks that it holds none of, so that where it
// wraps it is seen to be the value still. Its end matters, as the name of a role does: what does not fit is cut from the
// middle, and said how much.
func grantQuoted(text string, limit int) string {
	whole := []rune(strings.ReplaceAll(grantText(text, maxGrantRead), `"`, "'"))
	if len(whole) > limit {
		// Half of the room is for the head, and the tail has what the head and the count do not use.
		const half = 2
		note := " … (" + strconv.Itoa(len(whole)) + " more characters) … "
		keep := max(0, limit-utf8.RuneCountInString(note))
		head := keep / half
		tail := keep - head
		note = " … (" + strconv.Itoa(len(whole)-keep) + " more characters) … "
		whole = []rune(string(whole[:head]) + note + string(whole[len(whole)-tail:]))
	}
	// The marks around it keep letters written from right to left between the quotes (Unicode's first strong isolate); grantText left none in the text.
	return "\"\u2068" + string(whole) + "\u2069\""
}

// CredentialTypeTitle is the words for a type of credential in a question, as [grantTypeTitle] has them.
func CredentialTypeTitle(id string) string { return grantTypeTitle(id) }

// grantTypeTitle is the words for a type of credential: a type of the host's own by its name, as the SDK defines it, and any other by its
// id, which is all that the SDK says of a type that a plugin declares.
func grantTypeTitle(id string) string {
	switch id {
	case credential.TypeBearer:
		return "Bearer token"
	case credential.TypeBasic:
		return "Username and password"
	case credential.TypeX509:
		return "X.509 certificate"
	case credential.TypeSSHKey:
		return "SSH key"
	case credential.TypeSSHCert:
		return "SSH certificate"
	case credential.TypeOAuthTokenSet:
		return "OAuth tokens"
	case credential.TypeOpaque:
		return "Opaque value"
	case credential.TypeAWSCredentials:
		return "AWS credentials"
	default:
		return id
	}
}

// grantText is the text as one line that a person can read, in at most limit characters. Control and format characters (the marks that
// turn text around among them) are dropped, a run of space of any kind is one space, and what does not fit ends in an ellipsis. It reads no
// more of the text than the line needs.
func grantText(text string, limit int) string {
	line := make([]rune, 0, min(limit+1, len(text)))
	space := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			space = len(line) > 0
			continue
		// The Hangul fillers, the blank braille pattern and the rest that draw as nothing are no more shown than a control.
		case r == utf8.RuneError || !unicode.IsPrint(r) || r == '\u2800' || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
			continue
		}
		if space {
			line = append(line, ' ')
			space = false
		}
		line = append(line, r)
		if len(line) > limit {
			break
		}
	}
	if len(line) > limit {
		line = append(line[:limit-1], '…')
	}
	return string(line)
}
