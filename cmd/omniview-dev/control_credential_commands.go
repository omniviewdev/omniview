package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

// The credentials commands drive the host's credential service through the development control endpoint, as every other control command
// reaches the host: the target is selected and authenticated the same way, and only a development instance has the endpoint. Their answers
// are for people unless --json asks for the response envelope. Material is read from a file or from standard input and from nowhere else,
// and is never printed: no flag, positional argument or environment variable takes it. The parameters of an issued credential are read the
// same way, and a refusal of what is read never quotes it.

const (
	// maxCredentialMaterialBytes bounds what is read as material, or as the parameters of an issued credential, as the control protocol
	// bounds a request.
	maxCredentialMaterialBytes = 1 << 20
	// credentialInputExit is the exit status of input that a command cannot use, as a usage error is.
	credentialInputExit = 2
	// credentialResponseExit is the exit status of an answer of the host that a command cannot read, or cannot write.
	credentialResponseExit = 5
	// credentialTablePadding is the space between the columns of a table.
	credentialTablePadding = 2
)

// The credential operations of the control protocol, which also name the commands.
const (
	credentialsGroup        = "credentials"
	credentialsStatus       = "credentials.status"
	credentialsDeclarations = "credentials.declarations"
	credentialsList         = "credentials.list"
	credentialsTypes        = "credentials.types"
	credentialsUses         = "credentials.uses"
	credentialsRevocations  = "credentials.revocations"
	credentialsCreate       = "credentials.create"
	credentialsReplace      = "credentials.replace"
	credentialsRename       = "credentials.rename"
	credentialsDelete       = "credentials.delete"
	credentialsBindings     = "credentials.bindings"
	credentialsBind         = "credentials.bind"
	credentialsUnbind       = "credentials.unbind"
	credentialsReset        = "credentials.reset"
	credentialsIssuers      = "credentials.issuers"
	credentialsCandidates   = "credentials.candidates"
	credentialsCreateIssued = "credentials.create-issued"
	credentialsResetRecipe  = "credentials.reset-recipe"
	// operationAccepted and operationRunning are the statuses of an operation that has not ended.
	operationAccepted = "accepted"
	operationRunning  = "running"
)

// credentialMaterialHelp is what the help of a command that takes material says of where it comes from.
const credentialMaterialHelp = "Material is the text of each field of the credential type, as one JSON object read from the file named by\n" +
	"--material-file, or from standard input when that is -, for example {\"token\":\"...\"}. It is never taken from an argument or from\n" +
	"the environment, so it is in neither the arguments nor the environment of this command, and it is never printed or logged. Do not\n" +
	"type it into a shell command to supply the standard input, which the shell keeps in its history: use a file that only you can read,\n" +
	"or a command that prints it."

// issuedParametersHelp is what the help of the command that takes the parameters of an issued credential says of them.
const issuedParametersHelp = "The parameters are what the issuer is asked for with every lease, as one JSON object of text values read from the file\n" +
	"named by --parameters-file, or from standard input when that is -, for example {\"candidate\":\"KEY\",\"maxLeaseSeconds\":\"3600\"}.\n" +
	"candidate is the key of one of the candidates that credentials candidates lists. maxLeaseSeconds is the longest that a lease may live,\n" +
	"from 2 to 86400, and is the host's default of an hour when it is left out or 0. They are read as material is, from a file or from\n" +
	"standard input and from nowhere else, and a refusal of what is read never quotes it."

// issuerParametersHelp is what the help of the command that makes an issued credential says of the typed parameters of an issuer.
const issuerParametersHelp = "An issuer may declare typed parameters, which credentials issuers lists, such as a role or a mount: the host gives their values to\n" +
	"the issuer with every lease that it asks for. The values are one JSON object of text values read from the file named by\n" +
	"--issuer-parameters-file, or from standard input when that is -, for example {\"role\":\"view\"}; leave the flag out for an issuer that\n" +
	"declares none. A parameter that is required must be given, and a value is 1 to 2048 bytes of printable text on one line. They are\n" +
	"settings and no secret, and credentials list shows them. An issuer has them when it makes a lease and not when it renews one: what a\n" +
	"renewal needs, it keeps in the lease. Only one of --parameters-file and --issuer-parameters-file can be - for standard input."

// issuerInputsHelp is what the help of the command that makes an issued credential says of the inputs of an issuer.
const issuerInputsHelp = "An issuer may declare inputs, which credentials issuers lists: credentials that the host reads for it when it asks for a lease, such\n" +
	"as the login that a vault issuer signs in with. Give one with --input NAME=CREDENTIAL_ID for each input, where the ID is that of a credential\n" +
	"that credentials list shows, which a person entered and whose type the input takes. The host gives the issuer a reference to each that works\n" +
	"for that one call, and the issuer reads the material of the credential through it, as it must to sign in with it; it is never given the\n" +
	"credential's ID or a handle that outlives the call. credentials list shows which credentials a credential reads, credentials uses says what\n" +
	"reads one, and deleting one that another reads withdraws the lease of the other and leaves it needing attention."

// credentialFlags are the values of the flags of one credentials command.
type credentialFlags struct {
	plugin, credential, connection, slot, kind, label, apply, erase, materialFile string
	issuerPlugin, issuer, parametersFile, issuerParametersFile                    string
	inputs                                                                        []string
	confirmed                                                                     bool
}

// describeCredentialCommand gives a credentials command its usage and its help.
func describeCredentialCommand(leaf *cobra.Command, operation string) {
	leaf.Use = strings.TrimPrefix(operation, credentialsGroup+".")
	switch operation {
	case credentialsStatus:
		leaf.Short = "Say whether a credential can be stored now"
	case credentialsDeclarations:
		leaf.Short = "Show the credential types a plugin accepts and the slots of its connections"
	case credentialsList:
		leaf.Short = "List the credentials of the host, stored and issued, without their material"
	case credentialsRevocations:
		leaf.Short = "List the leases of issuers that revoke: where each stands, why, and how many times the issuer was asked"
		leaf.Long = leaf.Short + ".\n\nA lease that an issuer makes and that only a revocation ends is revoked when the host stops using it. " +
			"It is owed until the issuer confirms that it ended; the reason says what it waits for. Newest first. Nothing that the issuer gave is shown."
	case credentialsTypes:
		leaf.Short = "List the credential types that a credential can be stored of now, with their fields"
		leaf.Long = leaf.Short + ".\n\nThey are the types that the plugins that run declare and take, whichever plugin declares each."
	case credentialsUses:
		leaf.Short = "List where a credential is used: the bindings that name it and the issued credentials that read it"
		leaf.Long = leaf.Short + ".\n\nA binding is by plugin, connection and slot; an issued credential that reads it as an input is by the " +
			"plugin that issues it and the name of the input. A credential that nothing uses has no rows."
	case credentialsCreate:
		leaf.Short = "Store a credential"
		leaf.Long = leaf.Short + ".\n\n" + credentialMaterialHelp +
			"\nThe type must be one that credentials types lists, which a plugin that runs takes."
	case credentialsReplace:
		leaf.Short = "Replace the material of a stored credential"
		leaf.Long = leaf.Short + ".\n\n" + credentialMaterialHelp +
			"\nA connection that runs on the credential reads the replacement without a restart."
	case credentialsRename:
		leaf.Short = "Give a stored credential another label"
	case credentialsDelete:
		leaf.Short = "Delete a credential, stored or issued"
		leaf.Long = leaf.Short + ".\n\nA connection bound to it is refused its next start until its slot is bound to another credential " +
			"or cleared. Deleting a credential that was entered does not revoke it at the service that issued it; deleting a recipe of an issuer " +
			"that revokes makes the host ask that issuer to revoke the lease that it made."
	case credentialsBindings:
		leaf.Short = "List the credential bindings of a plugin, or of one of its connections"
	case credentialsBind:
		leaf.Short = "Bind a credential, stored or issued, to a slot of a connection"
		leaf.Long = leaf.Short + ".\n\n--apply " + devcontrol.CredentialApplyNow + " restarts a connection that runs, on the binding, at once. --apply " +
			devcontrol.CredentialApplyNextStart + " leaves it as it is until it is started again. The binding is saved whatever the restart comes to."
	case credentialsUnbind:
		leaf.Short = "Bind a slot of a connection to nothing"
		leaf.Long = leaf.Short + ".\n\n--apply works as it does for bind. A connection that runs on the slot and is restarted now starts without it, " +
			"and one whose plugin needs a credential fails to start."
	case credentialsReset:
		leaf.Short = "Erase every stored credential and binding of every plugin"
		leaf.Long = leaf.Short + " in this development instance, and the files that the host keeps beside the store. It is the way out of a store " +
			"that cannot be used for a reason that only a person ends. It cannot be undone, so it must be confirmed twice: --erase names what is " +
			"erased, exactly " + devcontrol.CredentialEraseEverything + ", and --yes confirms it."
	case credentialsIssuers:
		leaf.Short = "List the issuers that plugins declare, and whether the host serves them"
		leaf.Long = leaf.Short + ".\n\nAn issuer makes the short-lived credentials of its plugin. Only a plugin that runs with credential support is " +
			"listed. The host serves an issuer that takes no other credential as input, asks no person and makes leases that end of themselves; " +
			"for any other the reason is shown, and no credential can be made of it. Use candidates to see what an issuer that is served offers."
	case credentialsCandidates:
		leaf.Short = "List what an issuer offers to make a credential of"
		leaf.Long = leaf.Short + ".\n\nNothing is issued by it. The key of a candidate is the candidate that create-issued names in its parameters. " +
			"The issuer's plugin must be running, and the issuer one that credentials issuers lists as served."
	case credentialsCreateIssued:
		leaf.Short = "Make a credential that a plugin issues"
		leaf.Long = leaf.Short + ".\n\n" + issuedParametersHelp + "\n" + issuerParametersHelp + "\n" + issuerInputsHelp +
			"\nNothing is issued by it: it keeps a recipe, and the host asks the issuer for a lease " +
			"when a connection that is bound to the credential starts, and renews the lease before it ends. A plugin that runs must have a slot " +
			"that takes the type that the issuer makes; --issuer-plugin and --issuer name the issuer, as credentials issuers lists it. Bind the " +
			"credential to a slot with bind, as one that was entered: each plugin that reads it holds a lease of its own."
	case credentialsResetRecipe:
		leaf.Short = "Make the host ask the issuer again for a credential that it stopped asking for"
		leaf.Long = leaf.Short + ".\n\nThe host stops asking when the issuer needs a person or refuses what it was asked, or when the target " +
			"rejected a lease and then its replacement: list shows such a credential as needs-attention. Deal with the cause first. This only " +
			"tells the host to try again, and it stops again if the same thing happens. A credential that the host had not stopped asking for " +
			"is left as it is, and the command says so."
	}
}

// bindCredentialControlCommand binds the flags of a credentials command and returns what makes its parameters from them.
func bindCredentialControlCommand(command *controlCommand, flags *pflag.FlagSet, in io.Reader) func([]string) error {
	var f credentialFlags
	registerCredentialFlags(command.operation, flags, &f)
	command.answer = func(cmd *cobra.Command, response devcontract.Response) error {
		return answerCredentialCommand(cmd, command.operation, command.params, response)
	}
	return func(positionals []string) error {
		if len(positionals) != 0 {
			return controlUsage("credentials commands take flags, not positional arguments")
		}
		params, err := credentialParams(command.operation, &f, in)
		if err != nil {
			return err
		}
		command.params = params
		return nil
	}
}

func registerCredentialFlags(operation string, flags *pflag.FlagSet, f *credentialFlags) {
	if operation == credentialsDeclarations || operation == credentialsBindings || operation == credentialsBind || operation == credentialsUnbind {
		flags.StringVar(&f.plugin, "plugin", "", "plugin ID")
	}
	applyUsage := devcontrol.CredentialApplyNow + " or " + devcontrol.CredentialApplyNextStart + ": when a connection that runs takes the change"
	materialUsage := "JSON object of the field values: a file, or - for standard input"
	issuerPluginUsage := "ID of the plugin whose issuer is used"
	issuerUsage := "issuer within that plugin, as credentials issuers lists it"
	switch operation {
	case credentialsCreate:
		flags.StringVar(&f.kind, "type", "", "credential type ID, as credentials types lists it")
		flags.StringVar(&f.label, "label", "", "label of the credential")
		flags.StringVar(&f.materialFile, "material-file", "", materialUsage)
	case credentialsReplace:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
		flags.StringVar(&f.materialFile, "material-file", "", materialUsage)
	case credentialsRename:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
		flags.StringVar(&f.label, "label", "", "new label")
	case credentialsDelete, credentialsUses:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
	case credentialsBindings:
		flags.StringVar(&f.connection, "connection", "", "list only the bindings of this connection")
	case credentialsBind:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
		flags.StringVar(&f.connection, "connection", "", "connection ID")
		flags.StringVar(&f.slot, "slot", "", "slot of the connection, as credentials declarations lists it")
		flags.StringVar(&f.apply, "apply", "", applyUsage)
	case credentialsUnbind:
		flags.StringVar(&f.connection, "connection", "", "connection ID")
		flags.StringVar(&f.slot, "slot", "", "slot of the connection")
		flags.StringVar(&f.apply, "apply", "", applyUsage)
	case credentialsReset:
		flags.StringVar(&f.erase, "erase", "", "name what is erased: "+devcontrol.CredentialEraseEverything)
		flags.BoolVar(&f.confirmed, "yes", false, "confirm the reset")
	case credentialsCandidates:
		flags.StringVar(&f.issuerPlugin, "issuer-plugin", "", issuerPluginUsage)
		flags.StringVar(&f.issuer, "issuer", "", issuerUsage)
	case credentialsCreateIssued:
		flags.StringVar(&f.issuerPlugin, "issuer-plugin", "", issuerPluginUsage)
		flags.StringVar(&f.issuer, "issuer", "", issuerUsage)
		flags.StringVar(&f.label, "label", "", "label of the credential")
		flags.StringVar(&f.parametersFile, "parameters-file", "", "JSON object of the parameters: a file, or - for standard input")
		flags.StringVar(&f.issuerParametersFile, "issuer-parameters-file", "",
			"JSON object of the values of the typed parameters that the issuer declares, if it declares any: a file, or - for standard input")
		flags.StringArrayVar(&f.inputs, "input", nil,
			"NAME=CREDENTIAL_ID: the credential that fills an input that the issuer declares; repeat it for each input")
	case credentialsResetRecipe:
		flags.StringVar(&f.credential, "credential", "", "ID of the issued credential")
	}
}

// credentialParams makes the typed parameters of a credentials operation from its flags. It checks that what the operation cannot be
// addressed without is there, and nothing else: the credential service validates every value in its own words.
func credentialParams(operation string, f *credentialFlags, in io.Reader) (any, error) {
	switch operation {
	case credentialsStatus, credentialsIssuers, credentialsList, credentialsTypes, credentialsRevocations:
		return devcontrol.EmptyParams{}, nil
	case credentialsUses:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialUsesParams{CredentialID: f.credential}, nil
	case credentialsCreate:
		return createCredentialParams(f, in)
	case credentialsReplace:
		return replaceCredentialParams(f, in)
	case credentialsRename:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialRenameParams{CredentialID: f.credential, Label: f.label}, nil
	case credentialsDelete:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialDeleteParams{CredentialID: f.credential}, nil
	case credentialsCreateIssued:
		return createIssuedCredentialParams(f, in)
	case credentialsResetRecipe:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialResetRecipeParams{CredentialID: f.credential}, nil
	case credentialsCandidates:
		if err := requireIssuer(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialCandidatesParams{IssuerPlugin: f.issuerPlugin, Issuer: f.issuer}, nil
	case credentialsReset:
		if !f.confirmed {
			return nil, controlUsage("credentials reset erases every stored credential and binding of every plugin in this development " +
				"instance and cannot be undone; repeat it with --yes and --erase " + devcontrol.CredentialEraseEverything)
		}
		return devcontrol.CredentialResetParams{Erase: f.erase}, nil
	}
	if requireControlID(f.plugin) != nil {
		return nil, controlUsage("--plugin requires a plugin ID")
	}
	switch operation {
	case credentialsDeclarations:
		return devcontrol.CredentialPluginParams{PluginID: f.plugin}, nil
	case credentialsBindings:
		return devcontrol.CredentialBindingsParams{PluginID: f.plugin, ConnectionID: f.connection}, nil
	case credentialsBind:
		return bindCredentialParams(f)
	}
	return unbindCredentialParams(f)
}

func requireCredentialID(f *credentialFlags) error {
	if requireControlID(f.credential) != nil {
		return controlUsage("--credential requires a credential ID")
	}
	return nil
}

// requireSlot checks what a change of a binding cannot be addressed without. A connection ID may hold a slash, so only its presence is checked.
func requireSlot(f *credentialFlags) error {
	if f.connection == "" || f.slot == "" {
		return controlUsage("--connection and --slot are required")
	}
	return nil
}

func createCredentialParams(f *credentialFlags, in io.Reader) (any, error) {
	if f.kind == "" || f.label == "" {
		return nil, controlUsage("--type and --label are required")
	}
	material, err := readCredentialMaterial(f.materialFile, in)
	if err != nil {
		return nil, err
	}
	return devcontrol.CredentialCreateParams{Type: f.kind, Label: f.label, Material: material}, nil
}

func replaceCredentialParams(f *credentialFlags, in io.Reader) (any, error) {
	if err := requireCredentialID(f); err != nil {
		return nil, err
	}
	material, err := readCredentialMaterial(f.materialFile, in)
	if err != nil {
		return nil, err
	}
	return devcontrol.CredentialReplaceParams{CredentialID: f.credential, Material: material}, nil
}

func bindCredentialParams(f *credentialFlags) (any, error) {
	if err := requireSlot(f); err != nil {
		return nil, err
	}
	if err := requireCredentialID(f); err != nil {
		return nil, err
	}
	return devcontrol.CredentialBindParams{
		PluginID: f.plugin, ConnectionID: f.connection, Slot: f.slot, CredentialID: f.credential, Apply: f.apply,
	}, nil
}

func unbindCredentialParams(f *credentialFlags) (any, error) {
	if err := requireSlot(f); err != nil {
		return nil, err
	}
	return devcontrol.CredentialUnbindParams{PluginID: f.plugin, ConnectionID: f.connection, Slot: f.slot, Apply: f.apply}, nil
}

// requireIssuer checks what an issuer cannot be addressed without: the ID of its plugin, and its name, which is the plugin's own text, so
// that only its presence is checked.
func requireIssuer(f *credentialFlags) error {
	if requireControlID(f.issuerPlugin) != nil {
		return controlUsage("--issuer-plugin requires a plugin ID")
	}
	if f.issuer == "" {
		return controlUsage("--issuer is required")
	}
	return nil
}

func createIssuedCredentialParams(f *credentialFlags, in io.Reader) (any, error) {
	if err := requireIssuer(f); err != nil {
		return nil, err
	}
	if f.label == "" {
		return nil, controlUsage("--label is required")
	}
	parameters, err := readIssuedParameters(f.parametersFile, in)
	if err != nil {
		return nil, err
	}
	issuerParameters, err := readIssuerParameters(f.issuerParametersFile, in)
	if err != nil {
		return nil, err
	}
	inputs, err := readInputs(f.inputs)
	if err != nil {
		return nil, err
	}
	return devcontrol.CredentialCreateIssuedParams{
		IssuerPlugin: f.issuerPlugin, Issuer: f.issuer, Parameters: parameters, IssuerParameters: issuerParameters, Inputs: inputs, Label: f.label,
	}, nil
}

// readInputs reads what --input names: the credential that fills each input of the issuer, as NAME=CREDENTIAL_ID. A pair that has no name
// or no ID, and a name that is given twice, are refused here; whether the issuer declares the input, and takes the credential, is for the
// credential service to say. An issuer that declares no input is given none: the map is empty, and is not sent.
func readInputs(pairs []string) (map[string]string, error) {
	inputs := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		name, id, found := strings.Cut(pair, "=")
		if !found || name == "" || id == "" {
			return nil, controlUsage("--input takes NAME=CREDENTIAL_ID: the name of an input of the issuer and the ID of the credential that fills it")
		}
		if _, repeated := inputs[name]; repeated {
			return nil, controlUsage("--input names an input more than once")
		}
		inputs[name] = id
	}
	return inputs, nil
}

// readIssuedParameters reads what an issuer is asked for: the candidate, and the longest lease as a whole number of seconds. What they may
// be is for the credential service to say. The names are the two that it takes, and text that is not a number cannot be sent as one.
func readIssuedParameters(path string, in io.Reader) (devcontrol.CredentialIssuedParameters, error) {
	var parameters devcontrol.CredentialIssuedParameters
	input := parametersInput()
	values, err := input.read(path, in)
	if err != nil {
		return parameters, err
	}
	for name, value := range values {
		switch name {
		case "candidate":
			parameters.Candidate = value
		case "maxLeaseSeconds":
			if parameters.MaxLeaseSeconds, err = strconv.ParseInt(value, 10, 64); err != nil {
				return parameters, input.refuse(input.shape)
			}
		default:
			return parameters, input.refuse(input.shape)
		}
	}
	return parameters, nil
}

// objectInput is one JSON object of text values that a command reads from the file named by a flag, or from standard input when that is -,
// and the words of its refusals. Whatever is wrong with what it reads, it says in words that hold none of it: the error of a JSON decoder
// names the character that it found where it expected another, which is the material, and the path may be the material too, for a person
// who put it where the path goes.
type objectInput struct {
	flag    string // the flag that names the file
	holds   string // what the file holds, as the refusal of a missing flag says it
	subject string // what the input is, as the refusal of a missing standard input says it
	size    string // the refusal of an input that cannot be read, or is too large
	shape   string // the refusal of an input that is not one JSON object of text values
}

// materialInput is the material of a credential, as create and replace read it.
func materialInput() objectInput {
	return objectInput{
		flag:    "--material-file",
		holds:   "a JSON object of the credential's field values",
		subject: "the credential material",
		size:    "the credential material cannot be read, or is larger than 1 MiB",
		shape:   "the credential material must be one JSON object of text values, for example {\"token\":\"...\"}",
	}
}

// parametersInput is what an issuer is asked for, as create-issued reads it. It is settings and no secret, and it comes in as material
// does, so that there is one way in for both: with the same bound, and the same silence about what was read.
func parametersInput() objectInput {
	return objectInput{
		flag:    "--parameters-file",
		holds:   "a JSON object of the parameters that the issuer is asked for",
		subject: "the issuer parameters",
		size:    "the issuer parameters cannot be read, or are larger than 1 MiB",
		shape: "the issuer parameters must be one JSON object of text values that names only candidate and maxLeaseSeconds, the second a " +
			"whole number of seconds, for example {\"candidate\":\"KEY\",\"maxLeaseSeconds\":\"3600\"}",
	}
}

// issuerParametersInput is the values of the typed parameters that an issuer declares, as create-issued reads them: settings and no secret,
// which come in as material does, with the same bound and the same silence about what was read.
func issuerParametersInput() objectInput {
	return objectInput{
		flag:    "--issuer-parameters-file",
		holds:   "a JSON object of the values of the issuer's parameters",
		subject: "the values of the issuer's parameters",
		size:    "the values of the issuer's parameters cannot be read, or are larger than 1 MiB",
		shape:   "the values of the issuer's parameters must be one JSON object of text values, for example {\"role\":\"view\"}",
	}
}

// readIssuerParameters reads the values of the typed parameters of an issuer, when a file names them: an issuer that declares none is given
// none. Which names the issuer declares, and which values it takes, is for the credential service to say.
func readIssuerParameters(path string, in io.Reader) (map[string]string, error) {
	var values map[string]string
	if path == "" {
		return values, nil
	}
	return issuerParametersInput().read(path, in)
}

func (i objectInput) refuse(message string) error {
	return devcontract.Fail(credentialInputExit, "invalid_params", message)
}

// readCredentialMaterial reads the material of a credential from the file named by path, or from standard input when path is -.
func readCredentialMaterial(path string, in io.Reader) (devcontrol.CredentialMaterial, error) {
	fields, err := materialInput().read(path, in)
	return devcontrol.CredentialMaterial(fields), err
}

// read reads the object from the file named by path, or from standard input when path is -.
func (i objectInput) read(path string, in io.Reader) (map[string]string, error) {
	if path == "" {
		return nil, controlUsage(i.flag + " is required: a file holding " + i.holds + ", or - for standard input")
	}
	data, err := i.readBytes(path, in, maxCredentialMaterialBytes)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	var fields map[string]*string
	decoder := json.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&fields) != nil || fields == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, i.refuse(i.shape)
	}
	values := make(map[string]string, len(fields))
	for name, value := range fields {
		if value == nil { // A JSON null is no text.
			return nil, i.refuse(i.shape)
		}
		values[name] = *value
	}
	return values, nil
}

// readBytes reads at most limit bytes of the input from the file named by path, or from in when path is -.
func (i objectInput) readBytes(path string, in io.Reader, limit int64) ([]byte, error) {
	source := in
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, i.refuse("cannot read the " + i.flag)
		}
		defer file.Close()
		source = file
	}
	if source == nil {
		return nil, i.refuse("standard input is not available for " + i.subject)
	}
	data, err := io.ReadAll(io.LimitReader(source, limit+1))
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, i.refuse(i.size)
	}
	return data, nil
}

// answerCredentialCommand prints the answer of a credentials command for a person, and returns the status that the command exits with. It
// is given the answer after the call and the wait are over. A refusal is its code and its sentence, as the service gave them.
func answerCredentialCommand(cmd *cobra.Command, operation string, params any, response devcontract.Response) error {
	out, diagnostics := &answerWriter{out: cmd.OutOrStdout(), err: nil}, cmd.ErrOrStderr()
	pending := response.OperationID != "" && (response.Status == operationAccepted || response.Status == operationRunning)
	if response.Error != nil {
		fmt.Fprintf(diagnostics, "%s: %s\n", printable(response.Error.Code), printable(response.Error.Message))
		if pending {
			fmt.Fprintf(diagnostics, "operation %s may still be running; follow it with: omniview-dev operation wait %s (and the same --workspace)\n",
				response.OperationID, response.OperationID)
		}
		return commandExit(devcontract.ExitCode(response.Error))
	}
	if pending {
		fmt.Fprintf(out, "accepted: operation %s; follow it with: omniview-dev operation wait %s (and the same --workspace)\n",
			response.OperationID, response.OperationID)
		return out.status(diagnostics)
	}
	if err := renderCredentialResult(out, operation, params, response); err != nil {
		var typed *devcontract.Error
		if errors.As(err, &typed) {
			fmt.Fprintf(diagnostics, "%s: %s\n", typed.Code, typed.Message)
		}
		return commandExit(devcontract.ExitCode(err))
	}
	return out.status(diagnostics)
}

// answerWriter remembers the first failure to write the answer of a command. The printers of a table, or of several lines, do not report
// each write, and a command that cannot deliver its answer must not exit as if it had.
type answerWriter struct {
	out io.Writer
	err error
}

func (w *answerWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.out.Write(p)
	w.err = err
	return n, err
}

// status is the exit status of a command whose answer was printed to w: a failure when the answer could not be written. The host has
// handled the request by then, and the diagnostic says so, so that a change is not repeated on that account.
func (w *answerWriter) status(diagnostics io.Writer) error {
	if w.err == nil {
		return nil
	}
	fmt.Fprintln(diagnostics, "output_failed: the answer could not be written to standard output; the host has handled the request")
	return commandExit(credentialResponseExit)
}

// renderResult reads the result of a response as the type that its operation answers with, and prints it.
func renderResult[T any](response devcontract.Response, show func(T)) error {
	var value T
	if err := json.Unmarshal(response.Result, &value); err != nil {
		return devcontract.Fail(credentialResponseExit, "invalid_response", "the host answered with a result that this command cannot read")
	}
	show(value)
	return nil
}

// renderCredentialResult prints the result of a credentials operation that succeeded.
func renderCredentialResult(out io.Writer, operation string, params any, response devcontract.Response) error {
	switch operation {
	case credentialsStatus, credentialsReset:
		return renderResult(response, func(status devcontrol.CredentialStoreStatus) {
			printStoreStatus(out, operation == credentialsReset, status)
		})
	case credentialsDeclarations:
		return renderResult(response, func(declarations devcontrol.CredentialDeclarations) { printDeclarations(out, declarations) })
	case credentialsList:
		return renderResult(response, func(infos []devcontrol.CredentialInfo) { printCredentialList(out, infos) })
	case credentialsRevocations:
		return renderResult(response, func(revocations []devcontrol.CredentialRevocation) { printCredentialRevocations(out, revocations) })
	case credentialsTypes:
		return renderResult(response, func(types []devcontrol.CredentialTypeDeclaration) { printCredentialTypes(out, types) })
	case credentialsUses:
		return renderResult(response, func(uses []devcontrol.CredentialUse) { printCredentialUses(out, params, uses) })
	case credentialsIssuers:
		return renderResult(response, func(issuers []devcontrol.CredentialIssuer) { printIssuers(out, issuers) })
	case credentialsCandidates:
		return renderResult(response, func(candidates []devcontrol.CredentialCandidate) { printCandidates(out, params, candidates) })
	case credentialsResetRecipe:
		return renderResult(response, func(reset devcontrol.CredentialRecipeReset) { printRecipeReset(out, params, reset) })
	case credentialsBindings:
		return renderResult(response, func(bindings []devcontrol.CredentialBinding) { printBindings(out, params, bindings) })
	case credentialsBind, credentialsUnbind:
		return renderResult(response, func(result devcontrol.CredentialBindingResult) {
			printBindingResult(out, operation == credentialsUnbind, params, result)
		})
	case credentialsDelete:
		if deleted, ok := params.(devcontrol.CredentialDeleteParams); ok {
			fmt.Fprintf(out, "deleted credential %s\nnote: a credential that was entered is not revoked at the service that issued it; a lease of an issuer that revokes is revoked by the host\n", printable(deleted.CredentialID))
		}
		return nil
	}
	return renderResult(response, func(info devcontrol.CredentialInfo) { printCredential(out, credentialChangeWords(operation), info) })
}

// credentialChangeWords is what a change of a credential says that it did.
func credentialChangeWords(operation string) string {
	switch operation {
	case credentialsCreate:
		return "created"
	case credentialsCreateIssued:
		return "created issued"
	case credentialsReplace:
		return "replaced the material of"
	}
	return "renamed"
}

func printStoreStatus(out io.Writer, afterReset bool, status devcontrol.CredentialStoreStatus) {
	if afterReset {
		fmt.Fprintln(out, "credential store reset: every stored credential and binding of every plugin was erased")
		printUnrevoked(out, status)
	}
	if status.Usable {
		fmt.Fprintln(out, "credential store: usable")
		return
	}
	recovery := printable(status.Recovery)
	switch status.Recovery {
	case "retry":
		recovery += " (it can end by itself; try again later)"
	case "user":
		recovery += " (only a person ends it; trying again does not help)"
	}
	fmt.Fprintf(out, "credential store: not usable\n  reason:   %s\n  recovery: %s\n", printable(status.Reason), recovery)
	if status.Advice != "" {
		fmt.Fprintf(out, "  %s\n", printable(status.Advice))
	}
}

// printUnrevoked says what a reset left of the leases of the issuers that revoke: the host asked each issuer to revoke what it held before it
// erased the store, and those that the issuers did not confirm are not recorded any more, so the person is told of them once. The leases that
// could never be revoked are not among them (nobody was to revoke them), and are told apart, so that a reset that lost no revocation is not
// read as one that left nothing that can be valid.
func printUnrevoked(out io.Writer, status devcontrol.CredentialStoreStatus) {
	if status.Unrevoked == 1 {
		fmt.Fprint(out, "1 lease of an issuer that revokes could not be confirmed revoked before the store was erased, and nothing records it any more")
	} else if status.Unrevoked > 1 {
		fmt.Fprintf(out, "%d leases of issuers that revoke could not be confirmed revoked before the store was erased, and nothing records them any more", status.Unrevoked)
	}
	if status.Unrevoked > 0 {
		printUntil(out, status.UnrevokedUntil)
	}
	if status.Unrevocable == 1 {
		fmt.Fprint(out, "1 lease that could never be revoked (the issuer cannot revoke it, or the host gave up on it) is not counted as lost, and can be valid until it expires")
	} else if status.Unrevocable > 1 {
		fmt.Fprintf(out, "%d leases that could never be revoked (the issuer cannot revoke them, or the host gave up on them) are not counted as lost, and can be valid until they expire", status.Unrevocable)
	}
	if status.Unrevocable > 0 {
		printUntil(out, status.UnrevocableUntil)
	}
}

// printUntil ends the line that says leases, with the instant that the last of them can be valid, where it is known.
func printUntil(out io.Writer, until *time.Time) {
	if until != nil {
		fmt.Fprintf(out, "; the last can be valid until %s", until.UTC().Format(time.RFC3339))
	}
	fmt.Fprintln(out)
}

func printDeclarations(out io.Writer, declarations devcontrol.CredentialDeclarations) {
	fmt.Fprintf(out, "plugin %s\n", printable(declarations.Plugin))
	switch declarations.Reason {
	case "":
	case "not-loaded":
		fmt.Fprintln(out, "no declarations: the plugin is not running with credential support (not installed, not loaded, or its credential bind was lost)")
		return
	case "declares-nothing":
		fmt.Fprintln(out, "no declarations: the plugin declares no credential type to enter and no slot")
		return
	default:
		fmt.Fprintf(out, "no declarations: %s\n", printable(declarations.Reason))
		return
	}
	fmt.Fprintf(out, "labels: at most %d bytes\ntypes:\n", declarations.MaxLabelBytes)
	for _, kind := range declarations.Types {
		fmt.Fprintf(out, "  %s\n", printable(kind.ID))
		for _, field := range kind.Fields {
			fmt.Fprintf(out, "    %s (%s)\n", printable(field.Name), fieldWords(field))
		}
	}
	fmt.Fprintln(out, "slots:")
	for _, slot := range declarations.Slots {
		accepts := make([]string, 0, len(slot.Accepts))
		for _, accepted := range slot.Accepts {
			accepts = append(accepts, printable(accepted))
		}
		fmt.Fprintf(out, "  %s  takes %s\n", printable(slot.Name), strings.Join(accepts, ", "))
	}
}

func fieldWords(field devcontrol.CredentialFieldDeclaration) string {
	words := []string{"plain text", "optional"}
	if field.Secret {
		words[0] = "secret"
	}
	if field.Required {
		words[1] = "required"
	}
	if field.Format != "" {
		words = append(words, "format "+printable(field.Format))
	}
	if field.Multiline {
		words = append(words, "several lines")
	}
	return strings.Join(append(words, fmt.Sprintf("at most %d bytes", field.MaxBytes)), ", ")
}

func printCredentialList(out io.Writer, infos []devcontrol.CredentialInfo) {
	if len(infos) == 0 {
		fmt.Fprintln(out, "no credentials, stored or issued")
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "ID\tKIND\tTYPE\tLABEL\tSTATUS\tISSUER\tLEASE\tEXPIRES\tREVISION\tUPDATED\tPARAMETERS\tINPUTS\tREAD BY")
	for _, info := range infos {
		issuer, lease, expires, revision, parameters, inputs, readers := "-", "-", "-", strconv.FormatUint(info.Revision, 10), "-", "-", "-"
		if issued := info.Issued; issued != nil {
			issuer = printable(issued.IssuerPlugin) + "/" + printable(issued.Issuer)
			lease, revision, parameters = leaseState(issued.Lease), "-", issuerParameterValueWords(issued.IssuerParameters)
			inputs, readers = issuerParameterValueWords(issued.Inputs), readersWords(issued.Leases)
			if issued.Lease.Expires != nil {
				expires = issued.Lease.Expires.UTC().Format(time.RFC3339)
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", printable(info.ID), kindWords(info.Kind), printable(info.Type),
			printable(info.Label), printable(info.Status), issuer, lease, expires, revision, info.Updated.UTC().Format(time.RFC3339), parameters, inputs,
			readers)
	}
	_ = table.Flush()
}

// readersWords is where the lease of an issued credential stands for each plugin that reads it, and a dash for one that no plugin reads.
func readersWords(leases []devcontrol.CredentialConsumerLease) string {
	if len(leases) == 0 {
		return "-"
	}
	words := make([]string, 0, len(leases))
	for _, held := range leases {
		words = append(words, printable(held.Plugin)+"="+leaseState(held.Lease))
	}
	return strings.Join(words, ", ")
}

// kindWords is how a credential comes to be, in words: a record that cannot be read has no kind that is known.
func kindWords(kind string) string {
	if kind == "" {
		return "unknown"
	}
	return printable(kind)
}

// leaseState is the state of a lease in words, with how the last attempt to make or renew it failed when it did, and the input that the
// wait is for when there is one: needs-attention (input-gone: vault) is a credential that the issuer reads, as the input vault, that is gone.
func leaseState(lease devcontrol.CredentialLease) string {
	if lease.Failure == "" {
		return printable(lease.State)
	}
	if lease.Input == "" {
		return printable(lease.State) + " (" + printable(lease.Failure) + ")"
	}
	return printable(lease.State) + " (" + printable(lease.Failure) + ": " + printable(lease.Input) + ")"
}

func printCredential(out io.Writer, did string, info devcontrol.CredentialInfo) {
	if info.Issued != nil {
		printIssuedCredential(out, did, info, *info.Issued)
		return
	}
	fmt.Fprintf(out, "%s credential %s\n  type:     %s\n  label:    %s\n  status:   %s\n  revision: %d\n",
		did, printable(info.ID), printable(info.Type), printable(info.Label), printable(info.Status), info.Revision)
}

// printIssuedCredential says what is known of a credential that a plugin issues. A lease that is not held yet is the state of one that was
// just made, so it says that nothing is issued when it is made: a person who has just made one looks for a lease.
func printIssuedCredential(out io.Writer, did string, info devcontrol.CredentialInfo, issued devcontrol.CredentialIssuance) {
	longest := "the host's default"
	if issued.Parameters.MaxLeaseSeconds != 0 {
		longest = strconv.FormatInt(issued.Parameters.MaxLeaseSeconds, 10) + " seconds"
	}
	fmt.Fprintf(out, "%s credential %s\n  type:      %s\n  label:     %s\n  status:    %s\n  issuer:    %s/%s\n  candidate: %s\n"+
		"  max lease: %s\n  lease:     %s\n", did, printable(info.ID), printable(info.Type), printable(info.Label),
		printable(info.Status), printable(issued.IssuerPlugin), printable(issued.Issuer), printable(issued.Parameters.Candidate), longest,
		leaseState(issued.Lease))
	for _, held := range issued.Leases {
		fmt.Fprintf(out, "  read by %s: %s\n", printable(held.Plugin), leaseState(held.Lease))
	}
	if len(issued.IssuerParameters) > 0 {
		fmt.Fprintln(out, "  issuer parameters:")
		for _, name := range slices.Sorted(maps.Keys(issued.IssuerParameters)) {
			fmt.Fprintf(out, "    %s = %s\n", printable(name), printable(issued.IssuerParameters[name]))
		}
	}
	if len(issued.Inputs) > 0 {
		fmt.Fprintln(out, "  inputs:")
		for _, name := range slices.Sorted(maps.Keys(issued.Inputs)) {
			fmt.Fprintf(out, "    %s = credential %s\n", printable(name), printable(issued.Inputs[name]))
		}
	}
	if issued.Lease.State == "idle" {
		fmt.Fprintln(out, "nothing is issued yet: the issuer is asked for a lease when a connection that is bound to the credential starts")
	}
}

// printCredentialTypes lists the types that a credential can be stored of, each with its fields.
func printCredentialTypes(out io.Writer, types []devcontrol.CredentialTypeDeclaration) {
	if len(types) == 0 {
		fmt.Fprintln(out, "no types: no plugin that runs with credential support takes a type that a credential can be stored of")
		return
	}
	for _, kind := range types {
		fmt.Fprintf(out, "%s\n", printable(kind.ID))
		for _, field := range kind.Fields {
			fmt.Fprintf(out, "  %s (%s)\n", printable(field.Name), fieldWords(field))
		}
	}
}

// printCredentialUses lists where a credential is used, by plugin: a binding by connection and slot, an input by the recipe that reads it.
func printCredentialUses(out io.Writer, params any, uses []devcontrol.CredentialUse) {
	if len(uses) == 0 {
		if asked, ok := params.(devcontrol.CredentialUsesParams); ok {
			fmt.Fprintf(out, "credential %s is used by nothing\n", printable(asked.CredentialID))
		}
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "PLUGIN\tKIND\tCONNECTION\tSLOT\tRECIPE\tSTATUS")
	for _, use := range uses {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", printable(use.Plugin), printable(use.Kind), dash(printable(use.Connection)), printable(use.Slot),
			dash(printable(use.Recipe)), printable(use.Status))
	}
	_ = table.Flush()
}

// revocationTime is the instant that a lease is next asked for, or a dash for one that is not: it is settled, or waits for a wake.
func revocationTime(at time.Time) string {
	if at.IsZero() {
		return "-"
	}
	return at.UTC().Format(time.RFC3339)
}

// printCredentialRevocations prints the leases of the issuers that revoke, newest first.
func printCredentialRevocations(out io.Writer, revocations []devcontrol.CredentialRevocation) {
	if len(revocations) == 0 {
		fmt.Fprintln(out, "no leases of issuers that revoke")
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "ID\tISSUER\tFOR\tLABEL\tSTATE\tWHY\tASKED\tNEXT")
	for _, revocation := range revocations {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", printable(revocation.ID), printable(revocation.IssuerPlugin+"/"+revocation.Issuer),
			printable(revocation.Consumer), printable(revocation.Label), printable(revocation.State), dash(printable(revocation.Reason)),
			revocation.Attempts, revocationTime(revocation.Next))
	}
	_ = table.Flush()
}

func printIssuers(out io.Writer, issuers []devcontrol.CredentialIssuer) {
	if len(issuers) == 0 {
		fmt.Fprintln(out, "no issuers: no plugin that runs with credential support declares one")
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "PLUGIN\tISSUER\tPRODUCES\tSERVED\tPARAMETERS\tWHY NOT\tINPUTS")
	for _, issuer := range issuers {
		served, why := "yes", "-"
		if !issuer.Serving {
			served, why = "no", issuerReasonWords(issuer.Reason)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", printable(issuer.Plugin), printable(issuer.Issuer), printable(issuer.Produces), served,
			issuerParameterWords(issuer.Parameters), why, issuerInputWords(issuer.Inputs))
	}
	_ = table.Flush()
}

// issuerParameterWords is the typed parameters that an issuer declares, as one cell of a table: each by name, with whether it is required
// and the issuer's hint of its format when there is one.
func issuerParameterWords(parameters []devcontrol.CredentialIssuerParameter) string {
	words := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		var notes []string
		if parameter.Required {
			notes = append(notes, "required")
		}
		if parameter.Format != "" {
			notes = append(notes, "format "+printable(parameter.Format))
		}
		word := printable(parameter.Name)
		if len(notes) > 0 {
			word += " (" + strings.Join(notes, ", ") + ")"
		}
		words = append(words, word)
	}
	return dash(strings.Join(words, ", "))
}

// issuerInputWords is the inputs that an issuer declares, as one cell of a table: each by name, with the types that it takes.
func issuerInputWords(inputs []devcontrol.CredentialIssuerInput) string {
	words := make([]string, 0, len(inputs))
	for _, input := range inputs {
		accepts := make([]string, 0, len(input.Accepts))
		for _, accepted := range input.Accepts {
			accepts = append(accepts, printable(accepted))
		}
		words = append(words, printable(input.Name)+" ("+strings.Join(accepts, " or ")+")")
	}
	return dash(strings.Join(words, ", "))
}

// issuerParameterValueWords is the values that an issued credential was made with, as one cell of a table: name=value, by name.
func issuerParameterValueWords(values map[string]string) string {
	pairs := make([]string, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		pairs = append(pairs, printable(name)+"="+printable(values[name]))
	}
	return dash(strings.Join(pairs, ", "))
}

// issuerReasonWords is why the host does not serve an issuer, in the words of the service's two reasons.
func issuerReasonWords(reason string) string {
	switch reason {
	case "asks-a-person":
		return "asks-a-person: it may ask the user to sign in or to answer, and the host has no surface for that"
	case "revokes":
		return "revokes: its leases are revoked upstream, and the host cannot revoke them for it (it does not implement the revocation, it takes inputs that the host was not agreed to give, or it verifies the revocation)"
	}
	return dash(printable(reason))
}

func printCandidates(out io.Writer, params any, candidates []devcontrol.CredentialCandidate) {
	if len(candidates) == 0 {
		if asked, ok := params.(devcontrol.CredentialCandidatesParams); ok {
			fmt.Fprintf(out, "no candidates: issuer %s of plugin %s offers none\n", printable(asked.Issuer), printable(asked.IssuerPlugin))
		}
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "KEY\tTYPE\tIDENTITY\tPROVENANCE\tTIER\tTARGET CLAIMS")
	for _, candidate := range candidates {
		tier, claims := "-", make([]string, 0, len(candidate.TargetClaims))
		if candidate.PrivilegeTier != nil {
			tier = printable(candidate.PrivilegeTier.Scale) + ":" + strconv.FormatUint(uint64(candidate.PrivilegeTier.Ordinal), 10)
		}
		for _, claim := range candidate.TargetClaims {
			claims = append(claims, printable(claim.Kind)+"="+printable(claim.Value))
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", printable(candidate.Key), printable(candidate.Type), dash(printable(candidate.IdentityLabel)),
			dash(printable(candidate.Provenance)), tier, dash(strings.Join(claims, ", ")))
	}
	_ = table.Flush()
}

// printRecipeReset says what became of the credential: the host asks the issuer again, or had not stopped asking and left it as it was.
func printRecipeReset(out io.Writer, params any, reset devcontrol.CredentialRecipeReset) {
	subject := "the credential"
	if asked, ok := params.(devcontrol.CredentialResetRecipeParams); ok {
		subject = "credential " + printable(asked.CredentialID)
	}
	if !reset.Reset {
		fmt.Fprintf(out, "unchanged: the host had not stopped asking the issuer for %s, and it was left as it was\n", subject)
		return
	}
	fmt.Fprintf(out, "reset: the host had stopped asking the issuer for %s, and asks again now\n"+
		"note: it stops again if the same thing happens; list shows where the lease stands\n", subject)
}

// dash is a value that is shown as - when it has none.
func dash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

func printBindings(out io.Writer, params any, bindings []devcontrol.CredentialBinding) {
	if len(bindings) == 0 {
		if listed, ok := params.(devcontrol.CredentialBindingsParams); ok {
			fmt.Fprintf(out, "no bindings for plugin %s\n", printable(listed.PluginID))
		}
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "CONNECTION\tSLOT\tCREDENTIAL\tSTATE")
	for _, binding := range bindings {
		state := printable(binding.Status)
		switch {
		case binding.Damaged:
			state = "damaged record: clearing a binding of this connection removes it"
		case !binding.Exists:
			state = "dangling: the credential no longer exists"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", printable(binding.Connection), printable(binding.Slot), printable(binding.Credential), state)
	}
	_ = table.Flush()
}

// printBindingResult says what became of the connection when its binding was changed, in the words of the service's three outcomes.
func printBindingResult(out io.Writer, cleared bool, params any, result devcontrol.CredentialBindingResult) {
	subject := "binding"
	switch changed := params.(type) {
	case devcontrol.CredentialBindParams:
		subject = fmt.Sprintf("binding of connection %s slot %s", printable(changed.ConnectionID), printable(changed.Slot))
	case devcontrol.CredentialUnbindParams:
		subject = fmt.Sprintf("binding of connection %s slot %s", printable(changed.ConnectionID), printable(changed.Slot))
	}
	switch result.Result {
	case "unchanged":
		fmt.Fprintf(out, "unchanged: the %s was as asked already, and the connection was left as it was\n", subject)
	case "next-start":
		did := "saved"
		if cleared {
			did = "cleared"
		}
		fmt.Fprintf(out, "next-start: the %s is %s, and the connection takes it when it is next started\n", subject, did)
		if result.StoppedMeanwhile {
			fmt.Fprintln(out, "  the connection stopped before it could be started again, so it was not")
		}
	case "restarted":
		fmt.Fprintf(out, "restarted: the %s is changed, and the connection was stopped and started again on it\n", subject)
	default:
		fmt.Fprintf(out, "%s: the %s was changed\n", printable(result.Result), subject)
	}
	if result.Restart != nil {
		fmt.Fprintf(out, "  the start failed, and the binding is saved all the same: %s: %s\n", printable(result.Restart.Code), printable(result.Restart.Detail))
	}
}

// printable is text from the host or from a plugin as a terminal may be given it: a character that is not printable shows as ?.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, text)
}
