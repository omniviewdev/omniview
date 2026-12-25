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
// Which pairs. Each (credential, plugin) pair that has no grant on record. A grant is recorded by the record that it lets be written: the
// plugin's binding that names the credential, or the recipe whose input names it. Nothing else is kept. So a second connection of the
// plugin bound to the same credential asks nothing, and a grant ends when its record does: when the slot is cleared (a binding with no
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

// credentialGrants says whether a (credential, plugin) pair has a grant on record, so that nobody is asked for it.
type credentialGrants interface {
	recorded(ctx context.Context, pluginID string, id credentialhost.CredentialID) (bool, error)
}

// recordedGrants is the grants that the host's records hold: a pair of a credential and a plugin has one when the plugin has a binding that
// names the credential, or is the issuer of a recipe that reads the credential as an input. The records are read at each call, so that a
// grant ends with the record that made it, and a lookup that fails is the failure of the call.
type recordedGrants struct{ manager Manager }

func (g recordedGrants) recorded(ctx context.Context, pluginID string, id credentialhost.CredentialID) (bool, error) {
	bindings, err := g.manager.CredentialBindings(ctx, pluginID, "")
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(bindings, func(binding CredentialBinding) bool { return binding.Credential == id }) {
		return true, nil
	}
	issued := g.manager.IssuedCredentials()
	if issued == nil {
		return false, nil
	}
	recipes, err := issued.List(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(recipes, func(recipe IssuedCredentialInfo) bool {
		return recipe.IssuerPlugin == pluginID && slices.Contains(slices.Collect(maps.Values(recipe.Inputs)), id)
	}), nil
}

// granted makes sure that a person let the plugin read the credential, before anything is written that lets it. It answers nil for a
// pair that has a grant on record and for one that a person allows now, and the refusal otherwise. It holds no lock of the store while it
// waits for the person, and reads the store for no more than what a person needs to be told: whose credential it is and what it is.
// A credential that the plugin cannot name is not asked about, and is refused as one that is not there, and one whose record cannot be read
// as one that is unreadable: there is nothing to tell a person of either.
// made is the recipe that reads the credential, for a question about an input, and nil for a binding.
func (s *CredentialService) granted(
	ctx context.Context, pluginID, connectionID string, id credentialhost.CredentialID, purpose GrantPurpose, made *GrantRecipe,
) error {
	recorded, err := s.grants.recorded(ctx, pluginID, id)
	if err != nil || recorded {
		return err
	}
	request, err := s.grantRequest(ctx, pluginID, id, purpose)
	if err != nil {
		return err
	}
	request.Recipe, request.ConnectionID = made, connectionID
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

	grantAdvice = "Allow it only if you asked for this."
	// maxGrantSends is the most places of a data source that a question names.
	maxGrantSends = 3
)

// Prompt is the question in words, as its title and its message: the plugin and the credential in the title, and in the message a line for each fact that decides
// the answer: the plugin and who made it, the credential and its type, where it would be used, what the plugin may then do and for how long, and a sentence of
// advice. Every part that a plugin or a user chose is one line of printable text and at most a few dozen characters (grantText), so that the message is short
// whatever it is made of, and none of it can pass for a line of the host's. It holds no material: there is none in the request.
func (r GrantRequest) Prompt() (string, string) {
	plugin := grantText(r.Plugin, maxGrantPluginID)
	title := cmp.Or(grantText(r.PluginName, maxGrantPluginName), plugin)
	if name := grantText(r.PluginName, maxGrantPluginName); name != "" && name != plugin {
		plugin = name + " (" + plugin + ")"
	}
	label := grantQuoted(cmp.Or(grantText(r.Label, maxGrantLabel), "(no name)"), maxGrantLabel)
	maker := "not stated"
	if said := grantText(r.Maker, maxGrantPluginName); said != "" {
		maker = grantQuoted(said, maxGrantPluginName) + ", as the plugin says"
	}
	lines := []string{
		"Plugin: " + plugin,
		"Made by: " + maker,
		"Credential: " + label,
		"Type: " + grantText(grantTypeTitle(r.Type), maxGrantType),
	}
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
	return "Let " + title + " use " + label + "?", strings.Join(append(lines, use, grantAdvice), "\n")
}

// where is the connection that a binding is for, or the data source and where it sends. Nothing is said for an input of a recipe.
func (r GrantRequest) where() []string {
	if r.ConnectionID == "" {
		return nil
	}
	name := grantQuoted(cmp.Or(grantText(r.ConnectionName, maxGrantLabel), grantText(r.ConnectionID, maxGrantPluginID)), maxGrantLabel)
	if !r.Datasources {
		return []string{"Connection: " + name}
	}
	if len(r.SendsTo) == 0 {
		return []string{"Data source: " + name, "Sends to: not known"}
	}
	lines := []string{"Data source: " + name, "Sends to:"}
	for i, address := range r.SendsTo {
		if i == maxGrantSends {
			return append(lines, "and "+strconv.Itoa(len(r.SendsTo)-i)+" more")
		}
		lines = append(lines, grantText(address, maxGrantValue))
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
