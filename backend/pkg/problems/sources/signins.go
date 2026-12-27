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
// (C7, way 4). It is said only where no connection with it is connected, and each of them was read.

const (
	// stateSignedOut is the word of the host for what such a head is in.
	stateSignedOut = "needs-sign-in"
	// profileDigestLength is the length of the digest of its file that a profile's value ends in (link.ProfileValue).
	profileDigestLength = 16
)

// signIn is one thing that connections sign in with, and what is known of those that do.
type signIn struct {
	key link.ConnectionKey
	// referred says that some connection signs in with it: what connections only hold is no sign-in.
	referred bool
	// working says that one of them is connected, or was not read, which may be the same.
	working bool
	refused []problems.Ref
}

// linkSignIns links the refused connections among records, which were just published, to what they sign in with. mu is
// held.
func (c *Connections) linkSignIns(records []problems.Record) {
	links := signInLinks(c.signInsOf(records))
	if len(links) == 0 && !c.linked {
		return
	}
	c.linked = len(links) != 0
	c.config.Registry.Link(sourceOf(ConnectionsSource), links, nil)
}

// signIns are the things by their values.
type signIns map[link.ConnectionKey]*signIn

// add takes one connection that has values: whether it may be connected, and the record of its refusal if it was refused.
func (found signIns) add(values resource.SignInValues, working bool, record string) {
	keys := slices.Concat(values.Holds, values.Refers)
	slices.SortFunc(keys, compareKeys)
	for _, key := range slices.Compact(keys) {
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
				working := held == nil || held.failures > 0 || held.names[id] == "" || held.connected[id]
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

// signInLinks are the links of the things that two refused connections or more sign in with and none connects with.
func signInLinks(found signIns) []problems.Link {
	var links []problems.Link
	for key, one := range found {
		if !one.referred || one.working || len(one.refused) < 2 {
			continue
		}
		name, sure := signInName(key)
		// The head is told from others by a digest: the value can name a file of the person's, and is in no answer.
		sum := sha256.Sum256([]byte(key.Kind + "\x00" + key.Value))
		thing := &problems.Thing{
			Key: "sign-in:" + hex.EncodeToString(sum[:16]), TypeName: unauthorized.word, Name: name, State: stateSignedOut, Plugin: "", Connection: "",
		}
		for _, to := range one.refused {
			links = append(links, problems.Link{To: to, From: problems.Ref{Source: problems.Source{Name: "", Plugin: "", Connection: "", Window: ""}, Key: ""}, Thing: thing, Kind: problems.LinkCauses, Weak: !sure, Reason: ""})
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

// signInName is what a person reads of a sign-in, and whether equal values are one and the same: a kind that the link
// table holds weak is sure only as a profile whose value names its file.
func signInName(key link.ConnectionKey) (string, bool) {
	if key.Kind == link.KindAWSProfile {
		name, digest, found := cutLast(key.Value, "@")
		if _, err := hex.DecodeString(digest); found && err == nil && len(digest) == profileDigestLength {
			return name, true
		}
		return key.Value, false
	}
	kind, known := link.Core().Lookup(key.Kind)
	return key.Value, known && kind.Strength == link.Strong
}

// cutLast is [strings.Cut] at the last separator.
func cutLast(text, separator string) (string, string, bool) {
	at := strings.LastIndex(text, separator)
	if at < 0 {
		return text, "", false
	}
	return text[:at], text[at+len(separator):], true
}
