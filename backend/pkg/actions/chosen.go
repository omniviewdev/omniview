package actions

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Chosen is the object a person chose a contributor's item on, and the fact of it that fills each parameter. The window says
// which object it shows, and the input holds no value of its own for a parameter that is filled. [Borrowing.Borrow] refuses a
// reference that is not what the host itself holds on the connection, so each value is one of the host's reading of the object.
// Only an action on a borrowed connection takes one, and it is asked about every time.
type Chosen struct {
	Reference resourcev2.ResourceReference `json:"reference"`
	// Fill holds, by the name of a parameter, the fact that fills it: `id`, `key`, `incarnation` or `scope.<dimension>`.
	Fill map[string]string `json:"fill"`
}

// scopeFact begins a fact that is one dimension of the object's scope.
const scopeFact = "scope."

// fact is the text of a fact of the object. An object that does not have it has none.
func (c *Chosen) fact(name string) (string, bool) {
	address := c.Reference.Address
	switch name {
	case "id":
		return address.ID, address.ID != ""
	case "key":
		key, err := resourcev2.AddressKey(address)
		return key, err == nil
	case "incarnation":
		if incarnation := c.Reference.Incarnation; incarnation != nil {
			return *incarnation, *incarnation != ""
		}
	default:
		dimension, scoped := strings.CutPrefix(name, scopeFact)
		index := slices.IndexFunc(address.Scope, func(entry resourcev2.ScopeEntry) bool { return entry.Dimension == dimension })
		if scoped && index >= 0 {
			return address.Scope[index].Value, address.Scope[index].Value != ""
		}
	}
	return "", false
}

// object is the chosen object as the question of its run names it, whichever facts of it are filled. It is said only of a
// reference that [Borrowing.Borrow] accepted.
func (c *Chosen) object(kind string) *access.BorrowedObject {
	address := c.Reference.Address
	scope := make([]string, len(address.Scope))
	for i, entry := range address.Scope {
		scope[i] = entry.Dimension + "=" + entry.Value
	}
	return &access.BorrowedObject{Kind: kind, ID: address.ID, Scope: scope}
}

// fill puts the chosen object's facts into the input of a request.
func (c *Chosen) fill(request *resourcev2.ActionRequest) error {
	if kind := request.Input.Kind; kind != mcpMapKind && kind != valueKindNull {
		return resourcev2.NewError("INVALID_REQUEST", "Omniview fills the parameters of an input that is an object.")
	}
	values := maps.Clone(request.Input.Map)
	if values == nil {
		values = make(map[string]resourcev2.Value, len(c.Fill))
	}
	for parameter, name := range c.Fill {
		if _, given := values[parameter]; given {
			return resourcev2.NewError("INVALID_REQUEST", "A value that Omniview fills was also given.")
		}
		text, has := c.fact(name)
		if !has {
			return resourcev2.NewError("INVALID_REQUEST", "The chosen object has no value for a parameter.")
		}
		var value resourcev2.Value
		value.Kind, value.String = applyStringKind, text
		values[parameter] = value
	}
	var input resourcev2.Value
	input.Kind, input.Map = mcpMapKind, values
	request.Input = input
	return nil
}

type chosenKey struct{}

// chosenOf is the object that a window's run was chosen on, nil where its input is all the person's own.
func chosenOf(ctx context.Context) *Chosen {
	chosen, _ := ctx.Value(chosenKey{}).(*Chosen)
	return chosen
}
