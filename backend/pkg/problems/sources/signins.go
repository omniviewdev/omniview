package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// Connections that are refused because nobody is signed in, and sign in with one thing, are under one head: that thing
// (C7, way 4). A head is made only where no connection with it is connected, and each of them was read. Where one
// connects then, what was refused before stays under the head until it is tried again, and nothing joins it.

// stateSignedOut is the word of the host for what such a head is in.
const stateSignedOut = "needs-sign-in"

// signIn is one thing that connections sign in with, and what is known of those that do.
type signIn struct {
	key link.ConnectionKey
	// referred says that some connection signs in with it: what connections only hold is no sign-in.
	referred bool
	// working says that one of them is connected, or was never read, which may be the same.
	working bool
	refused []problems.Ref
}

// linkSignIns links the refused connections among records, which were just published, to what they sign in with. mu is
// held.
func (c *Connections) linkSignIns(records []problems.Record) {
	found := c.signInsOf(records)
	linked := len(c.under) != 0
	c.under = found.head(c.under)
	links := signInLinks(c.under)
	if len(links) == 0 && !linked {
		return
	}
	c.config.Registry.Link(sourceOf(ConnectionsSource), links, nil)
}

// signIns are the things by their values.
type signIns map[link.ConnectionKey]*signIn

// add takes one connection that has values: whether it may be connected, and the record of its refusal if it was refused.
func (found signIns) add(values resource.SignInValues, working bool, record string) {
	keys := slices.Concat(values.Holds, values.Refers)
	slices.SortFunc(keys, compareKeys)
	for _, key := range slices.Compact(keys) {
		if !resource.PersonSignsIn(key.Kind) {
			continue
		}
		one := found[key]
		if one == nil {
			one = &signIn{key: key, referred: false, working: false, refused: nil}
			found[key] = one
		}
		one.working = one.working || working
		one.referred = one.referred || slices.Contains(values.Refers, key)
		if record != "" {
			one.refused = append(one.refused, problems.Ref{Source: sourceOf(ConnectionsSource), Key: record})
		}
	}
}

// signInsOf are the things that the listed connections sign in with. mu is held.
func (c *Connections) signInsOf(records []problems.Record) signIns {
	refused := map[[2]string]string{}
	for i := range records {
		if records[i].Label == unauthorized.word {
			refused[[2]string{records[i].Subject.Plugin, records[i].Subject.Connection}] = records[i].Key
		}
	}
	found := signIns{}
	for plugin, connections := range c.signIns {
		held := c.plugins[plugin]
		for id, values := range connections {
			if slices.Contains(c.listed[plugin], id) {
				// A read that failed says nothing new: the last answer stands, as it does for the rows.
				working := held == nil || held.names[id] == "" || held.connected[id]
				found.add(values, working, refused[[2]string{plugin, id}])
			}
		}
	}
	return found
}

func compareKeys(a, b link.ConnectionKey) int {
	if order := strings.Compare(a.Kind, b.Kind); order != 0 {
		return order
	}
	return strings.Compare(a.Value, b.Value)
}

// headed are the records that are under each thing, as they were last linked.
type headed map[link.ConnectionKey][]problems.Ref

// head says which records are under which thing now, given those that were. A thing that no connection connects with
// takes all that are refused, where they are two or more. Any other keeps what it has that is still refused: what is
// refused after it connected, one that was tried again included, stands alone.
func (found signIns) head(was headed) headed {
	now := headed{}
	for key, one := range found {
		if !one.referred {
			continue
		}
		refused := one.refused
		if one.working || len(refused) < 2 {
			refused = slices.DeleteFunc(refused, func(ref problems.Ref) bool { return !slices.Contains(was[key], ref) })
		}
		if len(refused) != 0 {
			now[key] = refused
		}
	}
	return now
}

// signInLinks are the links of the records under each thing.
func signInLinks(under headed) []problems.Link {
	var links []problems.Link
	for key, refused := range under {
		name := signInName(key.Value)
		// The head is told from others by a digest: the value can name a file of the person's, and is in no answer.
		sum := sha256.Sum256([]byte(key.Kind + "\x00" + key.Value))
		thing := &problems.Thing{
			Key: "sign-in:" + hex.EncodeToString(sum[:16]), TypeName: unauthorized.word, Name: name, State: stateSignedOut, Plugin: "", Connection: "",
		}
		for _, to := range refused {
			links = append(links, problems.Link{To: to, From: problems.Ref{Source: problems.Source{Name: "", Plugin: "", Connection: "", Window: ""}, Key: ""}, Thing: thing, Kind: problems.LinkCauses, Weak: false, Reason: ""})
		}
	}
	slices.SortFunc(links, func(a, b problems.Link) int {
		if order := strings.Compare(a.Thing.Key, b.Thing.Key); order != 0 {
			return order
		}
		return strings.Compare(a.To.Key, b.To.Key)
	})
	return links
}

// signInName is what a person reads of a sign-in: its value without what follows the last "@", which tells one file from
// another (link.ProfileValue).
func signInName(value string) string {
	if at := strings.LastIndexByte(value, '@'); at >= 0 {
		return value[:at]
	}
	return value
}
