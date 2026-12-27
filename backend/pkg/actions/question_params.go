package actions

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	namePlaceholder   = "{name}"
	paramsPlaceholder = "{params."
	// titleValueRunes bounds a value where a title is one text. The window has the whole of it.
	titleValueRunes = 80
	// maxTitleValueRunes bounds a value that a title can name.
	maxTitleValueRunes = 2000
)

var placeholder = regexp.MustCompile(`\{name\}|\{params\.[^{}]+\}`)

// titlePlaceholders is each placeholder of the title of a question, or an error where one is not closed.
func titlePlaceholders(d *sdkaction.Descriptor) ([][]int, error) {
	title := d.Confirmation.Title
	if strings.Contains(placeholder.ReplaceAllString(title, ""), paramsPlaceholder) {
		return nil, actionProtocolError(fmt.Sprintf("The confirmation title of action %q has a placeholder that cannot be read.", d.ID))
	}
	return placeholder.FindAllStringIndex(title, -1), nil
}

// placeholderParam is the parameter that a placeholder names, empty for {name}.
func placeholderParam(found string) string {
	name, _ := strings.CutPrefix(found, paramsPlaceholder)
	if name == found {
		return ""
	}
	return strings.TrimSuffix(name, "}")
}

// admitQuestion refuses an action whose title names a parameter that it cannot: only a required text can be named, and none that
// by its name holds a credential. The SDK's schema has no mark for a secret, so the name is all there is to go by.
func admitQuestion(d *sdkaction.Descriptor) error {
	if d.Confirmation == nil {
		return nil
	}
	found, err := titlePlaceholders(d)
	if err != nil {
		return err
	}
	for _, at := range found {
		name := placeholderParam(d.Confirmation.Title[at[0]:at[1]])
		switch {
		case name == "":
		case d.ParamsSchema == nil || d.ParamsSchema.Properties[name].Type != sdkaction.SchemaString || !slices.Contains(d.ParamsSchema.Required, name):
			return actionProtocolError(fmt.Sprintf("The confirmation title of action %q names the parameter %q, which is not a required text of its schema.", d.ID, name))
		case agentout.SecretKey(name):
			return actionProtocolError(fmt.Sprintf("The confirmation title of action %q names the parameter %q, which by its name is a credential.", d.ID, name))
		}
	}
	return nil
}

// hostLog is the log of a [Host].
type hostLog func(context.Context, logging.Level, string, ...logging.Field)

// withoutBadQuestions is the list without the actions whose question cannot be asked as it is declared ([admitQuestion]). The log
// says why, for their author. The list is the provider's and is not changed.
func withoutBadQuestions(ctx context.Context, list []sdkaction.Descriptor, typ, provider string, log hostLog) []sdkaction.Descriptor {
	bad := func(d sdkaction.Descriptor) bool {
		err := admitQuestion(&d)
		if err != nil && log != nil {
			log(ctx, logging.LevelWarn, "Action not offered: its question cannot be asked", logging.String("pluginID", provider),
				logging.String("type", typ), logging.String("action", d.ID), logging.String("reason", err.Error()))
		}
		return err != nil
	}
	if !slices.ContainsFunc(list, func(d sdkaction.Descriptor) bool { return admitQuestion(&d) != nil }) {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), bad)
}

// questionTitle is the title that an action declares for its question, in parts: the object is one for {name}, and the value of a
// parameter for each {params.<name>}. The window draws a value as an element of its own, so no sign in it can end it. A run that
// lacks a value it would name is refused.
func questionTitle(descriptor *sdkaction.Descriptor, object string, input resourcev2.Value) ([]access.TitlePart, error) {
	if err := admitQuestion(descriptor); err != nil {
		return nil, err
	}
	title := descriptor.Confirmation.Title
	found, err := titlePlaceholders(descriptor)
	if err != nil {
		return nil, err
	}
	parts := make([]access.TitlePart, 0, 2*len(found)+1)
	add := func(part access.TitlePart) {
		if part.Text != "" {
			parts = append(parts, part)
		}
	}
	from := 0
	for _, at := range found {
		add(access.TitlePart{Text: title[from:at[0]], Value: false, Name: ""})
		from = at[1]
		name := placeholderParam(title[at[0]:at[1]])
		if name == "" {
			add(access.TitlePart{Text: object, Value: true, Name: ""})
			continue
		}
		value := input.Map[name]
		if value.Kind != applyStringKind || drawnAs(value.String) == "" {
			return nil, resourcev2.NewError("INVALID_REQUEST", "A parameter that the question names is missing.")
		}
		if len([]rune(value.String)) > maxTitleValueRunes {
			return nil, resourcev2.NewError("INVALID_REQUEST", "A parameter that the question names is too long.")
		}
		add(access.TitlePart{Text: agentout.Redact(value.String), Value: true, Name: name})
	}
	add(access.TitlePart{Text: title[from:], Value: false, Name: ""})
	return parts, nil
}

// setTitle gives a question its title in parts, and as one text, in which a long value is cut in its middle.
func setTitle(confirmation *access.Confirmation, parts []access.TitlePart) {
	var title strings.Builder
	named := false
	for _, part := range parts {
		text := []rune(part.Text)
		if part.Name != "" && len(text) > titleValueRunes {
			const head = titleValueRunes / 3
			text = slices.Concat(text[:head], []rune("…"), text[len(text)-(titleValueRunes-head-1):])
		}
		title.WriteString(string(text))
		named = named || part.Value
	}
	confirmation.Title = title.String()
	if named {
		confirmation.TitleParts = parts
	}
}

// SetPlainTitle gives a question the declared title without its parameters ([PlainQuestionTitle]), with the object for {name}.
func SetPlainTitle(confirmation *access.Confirmation, title, label, object string) {
	title = PlainQuestionTitle(title, label)
	var parts []access.TitlePart
	for i, words := range strings.Split(title, namePlaceholder) {
		if i > 0 && object != "" {
			parts = append(parts, access.TitlePart{Text: object, Value: true, Name: ""})
		}
		if words != "" {
			parts = append(parts, access.TitlePart{Text: words, Value: false, Name: ""})
		}
	}
	setTitle(confirmation, parts)
}

// PlainQuestionTitle is a declared title where there are no parameters to name: the words before the first placeholder, or label
// where there are none. "Install {params.chart}?" is "Install".
func PlainQuestionTitle(title, label string) string {
	if !strings.Contains(title, paramsPlaceholder) {
		return title
	}
	verb, _, _ := strings.Cut(title, "{")
	if verb = strings.TrimRight(verb, " \"'“‘«"); verb == "" {
		return label
	}
	return verb
}

// questionRecordTitle is how the record of a run is called after its question, where that names a parameter: the filled title
// without its question mark. It is empty where the record keeps the label of the action, also for a value that cannot be said. A value is cut as in the question, and
// has no character that is not seen, and no credential: it is cleaned first, as one can be split by such a character.
func questionRecordTitle(descriptor *sdkaction.Descriptor, object string, input resourcev2.Value) string {
	if descriptor == nil || descriptor.Confirmation == nil || !strings.Contains(descriptor.Confirmation.Title, paramsPlaceholder) {
		return ""
	}
	parts, err := questionTitle(descriptor, object, input)
	if err != nil {
		return "" // The question refuses the run.
	}
	for i := range parts {
		if parts[i].Value {
			if parts[i].Text = apperror.RedactedDisplayText(parts[i].Text); parts[i].Text == "" {
				return ""
			}
		}
	}
	if last := &parts[len(parts)-1]; !last.Value {
		last.Text = strings.TrimRight(last.Text, "? ")
	}
	var said access.Confirmation
	setTitle(&said, parts)
	// The parts are joined now: a word of the title and a value can be a credential together.
	title := apperror.RedactedDisplayText(said.Title)
	if len(title) > maxRecordTitle {
		title = strings.ToValidUTF8(title[:maxRecordTitle-len("…")], "") + "…"
	}
	return title
}
