package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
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
// and is never printed: no flag, positional argument or environment variable takes it.

const (
	// maxCredentialMaterialBytes bounds what is read as material, as the control protocol bounds a request.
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
	credentialsCreate       = "credentials.create"
	credentialsReplace      = "credentials.replace"
	credentialsRename       = "credentials.rename"
	credentialsDelete       = "credentials.delete"
	credentialsBindings     = "credentials.bindings"
	credentialsBind         = "credentials.bind"
	credentialsUnbind       = "credentials.unbind"
	credentialsReset        = "credentials.reset"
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

// credentialFlags are the values of the flags of one credentials command.
type credentialFlags struct {
	plugin, credential, connection, slot, kind, label, apply, erase, materialFile string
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
		leaf.Short = "List the credentials stored for a plugin, without their material"
	case credentialsCreate:
		leaf.Short = "Store a credential for a plugin"
		leaf.Long = leaf.Short + ".\n\n" + credentialMaterialHelp +
			"\nThe type must be one that credentials declarations lists for the plugin, which must be running."
	case credentialsReplace:
		leaf.Short = "Replace the material of a stored credential"
		leaf.Long = leaf.Short + ".\n\n" + credentialMaterialHelp +
			"\nA connection that runs on the credential reads the replacement without a restart."
	case credentialsRename:
		leaf.Short = "Give a stored credential another label"
	case credentialsDelete:
		leaf.Short = "Delete a stored credential"
		leaf.Long = leaf.Short + ".\n\nA connection bound to it is refused its next start until its slot is bound to another credential " +
			"or cleared. Deleting it does not revoke it at the service that issued it."
	case credentialsBindings:
		leaf.Short = "List the credential bindings of a plugin, or of one of its connections"
	case credentialsBind:
		leaf.Short = "Bind a stored credential to a slot of a connection"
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
	if operation != credentialsStatus && operation != credentialsReset {
		flags.StringVar(&f.plugin, "plugin", "", "plugin ID")
	}
	applyUsage := devcontrol.CredentialApplyNow + " or " + devcontrol.CredentialApplyNextStart + ": when a connection that runs takes the change"
	materialUsage := "JSON object of the field values: a file, or - for standard input"
	switch operation {
	case credentialsCreate:
		flags.StringVar(&f.kind, "type", "", "credential type ID, as credentials declarations lists it")
		flags.StringVar(&f.label, "label", "", "label of the credential")
		flags.StringVar(&f.materialFile, "material-file", "", materialUsage)
	case credentialsReplace:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
		flags.StringVar(&f.materialFile, "material-file", "", materialUsage)
	case credentialsRename:
		flags.StringVar(&f.credential, "credential", "", "credential ID")
		flags.StringVar(&f.label, "label", "", "new label")
	case credentialsDelete:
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
	}
}

// credentialParams makes the typed parameters of a credentials operation from its flags. It checks that what the operation cannot be
// addressed without is there, and nothing else: the credential service validates every value in its own words.
func credentialParams(operation string, f *credentialFlags, in io.Reader) (any, error) {
	switch operation {
	case credentialsStatus:
		return devcontrol.EmptyParams{}, nil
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
	case credentialsDeclarations, credentialsList:
		return devcontrol.CredentialPluginParams{PluginID: f.plugin}, nil
	case credentialsBindings:
		return devcontrol.CredentialBindingsParams{PluginID: f.plugin, ConnectionID: f.connection}, nil
	case credentialsCreate:
		return createCredentialParams(f, in)
	case credentialsReplace:
		return replaceCredentialParams(f, in)
	case credentialsRename:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialRenameParams{PluginID: f.plugin, CredentialID: f.credential, Label: f.label}, nil
	case credentialsDelete:
		if err := requireCredentialID(f); err != nil {
			return nil, err
		}
		return devcontrol.CredentialDeleteParams{PluginID: f.plugin, CredentialID: f.credential}, nil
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
	return devcontrol.CredentialCreateParams{PluginID: f.plugin, Type: f.kind, Label: f.label, Material: material}, nil
}

func replaceCredentialParams(f *credentialFlags, in io.Reader) (any, error) {
	if err := requireCredentialID(f); err != nil {
		return nil, err
	}
	material, err := readCredentialMaterial(f.materialFile, in)
	if err != nil {
		return nil, err
	}
	return devcontrol.CredentialReplaceParams{PluginID: f.plugin, CredentialID: f.credential, Material: material}, nil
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

// readCredentialMaterial reads the material from the file named by path, or from standard input when path is -. Whatever is wrong with
// what it reads, it says in words that hold none of it: the error of a JSON decoder names the character that it found where it expected
// another, which is the material, and the path may be the material too, for a person who put it where the path goes.
func readCredentialMaterial(path string, in io.Reader) (devcontrol.CredentialMaterial, error) {
	if path == "" {
		return nil, controlUsage("--material-file is required: a file holding a JSON object of the credential's field values, or - for standard input")
	}
	data, err := readMaterialBytes(path, in, maxCredentialMaterialBytes)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	var fields map[string]*string
	decoder := json.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&fields) != nil || fields == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, invalidCredentialMaterial()
	}
	material := make(devcontrol.CredentialMaterial, len(fields))
	for name, value := range fields {
		if value == nil { // A JSON null is no text.
			return nil, invalidCredentialMaterial()
		}
		material[name] = *value
	}
	return material, nil
}

// invalidCredentialMaterial is the refusal of material that is not one JSON object of text values. It says nothing of what was read.
func invalidCredentialMaterial() error {
	return devcontract.Fail(credentialInputExit, "invalid_params", "the credential material must be one JSON object of text values, "+
		"for example {\"token\":\"...\"}")
}

// readMaterialBytes reads at most limit bytes of material from the file named by path, or from in when path is -.
func readMaterialBytes(path string, in io.Reader, limit int64) ([]byte, error) {
	source := in
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, devcontract.Fail(credentialInputExit, "invalid_params", "cannot read the --material-file")
		}
		defer file.Close()
		source = file
	}
	if source == nil {
		return nil, devcontract.Fail(credentialInputExit, "invalid_params", "standard input is not available for the credential material")
	}
	data, err := io.ReadAll(io.LimitReader(source, limit+1))
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, devcontract.Fail(credentialInputExit, "invalid_params", "the credential material cannot be read, or is larger than 1 MiB")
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
		return renderResult(response, func(infos []devcontrol.CredentialInfo) { printCredentialList(out, params, infos) })
	case credentialsBindings:
		return renderResult(response, func(bindings []devcontrol.CredentialBinding) { printBindings(out, params, bindings) })
	case credentialsBind, credentialsUnbind:
		return renderResult(response, func(result devcontrol.CredentialBindingResult) {
			printBindingResult(out, operation == credentialsUnbind, params, result)
		})
	case credentialsDelete:
		if deleted, ok := params.(devcontrol.CredentialDeleteParams); ok {
			fmt.Fprintf(out, "deleted credential %s of plugin %s\nnote: deleting it does not revoke it at the service that issued it\n",
				printable(deleted.CredentialID), printable(deleted.PluginID))
		}
		return nil
	}
	return renderResult(response, func(info devcontrol.CredentialInfo) { printCredential(out, credentialChangeWords(operation), info) })
}

// credentialChangeWords is what a change of a stored credential says that it did.
func credentialChangeWords(operation string) string {
	switch operation {
	case credentialsCreate:
		return "created"
	case credentialsReplace:
		return "replaced the material of"
	}
	return "renamed"
}

func printStoreStatus(out io.Writer, afterReset bool, status devcontrol.CredentialStoreStatus) {
	if afterReset {
		fmt.Fprintln(out, "credential store reset: every stored credential and binding of every plugin was erased")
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

func printCredentialList(out io.Writer, params any, infos []devcontrol.CredentialInfo) {
	if len(infos) == 0 {
		if listed, ok := params.(devcontrol.CredentialPluginParams); ok {
			fmt.Fprintf(out, "no stored credentials for plugin %s\n", printable(listed.PluginID))
		}
		return
	}
	table := tabwriter.NewWriter(out, 0, 0, credentialTablePadding, ' ', 0)
	fmt.Fprintln(table, "ID\tTYPE\tLABEL\tSTATUS\tREVISION\tUPDATED")
	for _, info := range infos {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%d\t%s\n", printable(info.ID), printable(info.Type), printable(info.Label), printable(info.Status),
			info.Revision, info.Updated.UTC().Format(time.RFC3339))
	}
	_ = table.Flush()
}

func printCredential(out io.Writer, did string, info devcontrol.CredentialInfo) {
	fmt.Fprintf(out, "%s credential %s\n  plugin:   %s\n  type:     %s\n  label:    %s\n  status:   %s\n  revision: %d\n",
		did, printable(info.ID), printable(info.Plugin), printable(info.Type), printable(info.Label), printable(info.Status), info.Revision)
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
