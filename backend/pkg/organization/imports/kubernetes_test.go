package imports

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
)

// stored decodes documents as the host's plugin data does.
func stored(t *testing.T, texts map[string]string) map[string]Document {
	t.Helper()
	out := make(map[string]Document, len(texts))
	for key, text := range texts {
		var value any
		require.NoError(t, json.Unmarshal([]byte(text), &value), key)
		out[key] = Document{Value: value}
	}
	return out
}

func read(t *testing.T, texts map[string]string) (organization.Rows, map[string]organization.Kind) {
	t.Helper()
	rows, report := Read(stored(t, texts))
	kinds := make(map[string]organization.Kind, len(report))
	for _, kind := range report {
		left := 0
		for _, one := range kind.Left {
			assert.Positive(t, one.Count)
			left += one.Count
		}
		assert.Equal(t, kind.Read, kind.Taken+left, "the counts of the %s add up", kind.Name)
		kinds[kind.Name] = kind
	}
	return rows, kinds
}

func left(why string, count int) []organization.Left {
	return []organization.Left{{Why: why, Count: count}}
}

func TestWhatThePluginKeepsIsReadAsThePluginReadsIt(t *testing.T) {
	rows, kinds := read(t, map[string]string{
		foldersKey: `{"version":1,"later":true,"folders":[
			{"id":"f1","name":"  Store\u200bfront \n EU ","members":["b","a","b",7,""],"color":"red","icon":"globe","collapsed":true,"rules":{"mode":"all","items":[
				{"field":"platform","op":"equals","value":"EKS"},{"field":"status","op":"not-equals","value":"not connected"},{"field":"tag","op":"not-contains","value":"old"},{"field":"name","op":"matches","value":"x"}]}},
			{"id":"f1","name":"again","members":[]},
			{"id":"f2","name":"Plain","members":[],"color":"pink","new":1},
			{"id":"f3","name":" ","members":[]}, "text", {"id":"f4","name":"no members"}]}`,
		identitiesKey: `{"version":1,"entries":{
			"a":{"color":"blue","environment":"production","tags":["Prod","PROD","", 3],"note":"mine","later":{}},
			"b":{"environment":"qa"}, "c":{"color":7}, "d":{"tags":null}, "e":"text"}}`,
		pinsKey:   `{"version":1,"pins":["b","a","b",null],"connectionsCollapsed":true}`,
		recentKey: `{"version":1,"entries":[{"key":"a","at":1000,"count":2},{"key":"a","at":3000},{"key":"b","at":"now"},{"at":5}]}`,
		viewsKey:  `{"version":1,"views":[{"id":"v","name":"Mine"},{}]}`,
	})

	require.Len(t, rows.Folders, 2)
	first := rows.Folders[0]
	assert.Equal(t, "f1", first.Alias)
	assert.Equal(t, "Storefront EU", first.Name.Value)
	assert.Equal(t, "red", first.Colour.Value)
	assert.Equal(t, "globe", first.Icon.Value)
	assert.Equal(t, []string{"b", "a"}, first.Members)
	assert.Equal(t, []organization.Test{
		{Key: "kubernetes.platform", Op: "is", Values: []string{"EKS"}}, {Key: "is", Op: "is", Values: []string{"connected"}}, {Key: "tag", Op: "contains", Values: []string{"old"}, Not: true}, {},
	}, first.Rule.Value)
	assert.False(t, rows.Folders[1].Rule.Set)
	assert.False(t, rows.Folders[1].Colour.Set, "a colour that the plugin does not have is none")

	assert.Len(t, rows.Marks, 2)
	assert.Equal(t, []string{"c", "d", "e"}, rows.Unreadable)
	assert.Equal(t, organization.WordID("production"), rows.Marks["a"].Environment.Value)
	assert.Equal(t, map[string]organization.Tag{"prod": {Text: "Prod"}}, rows.Marks["a"].Tags)
	assert.Equal(t, "mine", rows.Marks["a"].Note.Value)
	assert.Contains(t, rows.Words, organization.Word{ID: "production", Label: "Production", Production: true})
	assert.Contains(t, rows.Words, organization.Word{ID: "qa", Label: "qa"}, "a word that nobody classified")
	assert.Equal(t, []string{"b", "a"}, rows.Favourites)
	assert.Equal(t, map[string]time.Time{"a": time.UnixMilli(3000).UTC()}, rows.Opened)

	assert.Equal(t, organization.Kind{Name: "folders", Read: 6, Taken: 2, Left: []organization.Left{{Why: organization.WhyTwice, Count: 1}, {Why: WhyUnreadable, Count: 3}}}, kinds["folders"])
	assert.Equal(t, organization.Kind{Name: "members", Read: 5, Taken: 2, Left: []organization.Left{{Why: organization.WhyTwice, Count: 1}, {Why: WhyUnreadable, Count: 2}}}, kinds["members"])
	assert.Equal(t, organization.Kind{Name: "rules", Read: 4, Taken: 3, Left: left(WhyUnreadable, 1)}, kinds["rules"])
	assert.Equal(t, organization.Kind{Name: "cards", Read: 5, Taken: 2, Left: left(WhyUnreadable, 3)}, kinds["cards"])
	assert.Equal(t, organization.Kind{Name: "views", Read: 2, Taken: 0, Left: left(WhyApart, 2)}, kinds["views"])
	assert.Equal(t, organization.Kind{Name: kindUnknown, Read: 3, Taken: 0, Left: left(WhyUnknown, 3)}, kinds[kindUnknown])
}

func TestARuleThatCannotBeReadIsStillARule(t *testing.T) {
	rows, kinds := read(t, map[string]string{foldersKey: `{"version":1,"folders":[
		{"id":"a","name":"a","members":[],"rules":{"mode":"any","items":[]}}, {"id":"b","name":"b","members":[],"rules":{"mode":"all","items":[]}}]}`})
	assert.True(t, rows.Folders[0].Rule.Set)
	assert.False(t, rows.Folders[1].Rule.Set, "a rule without a test selects nobody")
	assert.Equal(t, left(WhyUnreadable, 1), kinds["rules"].Left)
}

func TestADocumentThatIsNotOfThisVersionIsNotRead(t *testing.T) {
	for text, why := range map[string]string{
		`{"version":2,"folders":[{"id":"a","name":"a","members":[]}]}`: RefusedNewer,
		`{"version":1,"folders":{}}`:                                   RefusedMalformed,
		`{"version":1,"folders":null}`:                                 RefusedMalformed,
		`{"version":1.5}`:                                              RefusedMalformed,
		`{"folders":[]}`:                                               RefusedMalformed,
		`null`:                                                         RefusedMalformed,
		`[]`:                                                           RefusedMalformed,
	} {
		rows, kinds := read(t, map[string]string{foldersKey: text})
		assert.Empty(t, rows.Folders, text)
		assert.Equal(t, why, kinds["folders"].Refused, text)
	}
	_, report := Read(map[string]Document{identitiesKey: {Unreadable: true}})
	assert.Contains(t, report, organization.Kind{Name: "cards", Refused: RefusedUnreadable})
	rows, kinds := read(t, map[string]string{pinsKey: `{"version":1}`})
	assert.Empty(t, rows.Favourites)
	assert.Empty(t, kinds["favourites"].Refused, "nothing is pinned")
}

func TestTheMostThatThePluginWritesIsRead(t *testing.T) {
	folders := make([]map[string]any, 32)
	for i := range folders {
		members := make([]string, 32)
		for j := range members {
			members[j] = fmt.Sprintf("connection-%d-%d", i, j)
		}
		folders[i] = map[string]any{"id": strconv.Itoa(i), "name": fmt.Sprint("folder ", i), "members": members}
	}
	text, err := json.Marshal(map[string]any{"version": 1, "folders": folders})
	require.NoError(t, err)
	rows, kinds := read(t, map[string]string{foldersKey: string(text)})
	assert.Len(t, rows.Folders, 32)
	assert.Equal(t, 1024, kinds["members"].Taken)
	assert.Equal(t, 1024, kinds["members"].Read)
}
