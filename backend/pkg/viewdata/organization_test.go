package viewdata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const organizationHead = `{"binding":"omniview.binding/v1","source":"organization"`

func TestAnOrganizationBindingNamesAPageOfARead(t *testing.T) {
	first := mustDecode(t, organizationHead+`,"read":"home"}`)
	assert.Equal(t, OrganizationBinding{Read: ReadHome, Page: 0}, first)
	assert.Equal(t, keyOf(t, windowAudience(), first), keyOf(t, windowAudience(), mustDecode(t, organizationHead+`,"read":"home","page":0}`)))
	second := mustDecode(t, organizationHead+`,"read":"home","page":1}`)
	assert.NotEqual(t, keyOf(t, windowAudience(), first), keyOf(t, windowAudience(), second))
	encoded, err := json.Marshal(second)
	require.NoError(t, err)
	assert.Equal(t, second, mustDecode(t, string(encoded)))
}

func TestAnOrganizationBindingNamesACard(t *testing.T) {
	card := mustDecode(t, organizationHead+`,"read":"card","plugin":"acme","connection":"a/b"}`)
	assert.Equal(t, OrganizationBinding{Read: ReadCard, Plugin: "acme", Connection: "a/b"}, card)
	encoded, err := json.Marshal(card)
	require.NoError(t, err)
	assert.Equal(t, card, mustDecode(t, string(encoded)))
	other := mustDecode(t, organizationHead+`,"read":"card","plugin":"acme","connection":"c"}`)
	assert.NotEqual(t, keyOf(t, windowAudience(), card), keyOf(t, windowAudience(), other))
}

func TestAnOrganizationBindingIsRefusedWithoutItsValues(t *testing.T) {
	for members, field := range map[string]string{
		``: "read", `,"read":"SENTINEL"`: "read", `,"read":"home","page":-1`: "page", `,"read":"home","page":128`: "page",
		`,"read":"home","page":"1"`: "page", `,"read":"home","plugin":"SENTINEL"`: "plugin", `,"read":"home","connection":"SENTINEL"`: "connection",
		`,"read":"card"`: "plugin", `,"read":"card","plugin":"SENTINEL"`: "connection", `,"read":"card","plugin":"a","connection":"SENTINEL","page":1`: "page",
	} {
		_, err := Decode([]byte(organizationHead + members + `}`))
		require.Error(t, err, members)
		code, sentence := refusal(t, err)
		assert.Equal(t, "INVALID_REQUEST", code)
		assert.Contains(t, sentence, field)
		assert.NotContains(t, sentence, "SENTINEL")
	}
}

func TestTheStateOfAnOrganizationIsThatOfItsPage(t *testing.T) {
	key := keyOf(t, windowAudience(), mustDecode(t, organizationHead+`,"read":"home"}`))
	state := StateOfOrganization(key, AnswerFinding{Status: SchemaAvailable}, time.Now(), false)
	assert.Equal(t, PhaseReady, state.Phase)
	assert.Equal(t, CoverageComplete, state.Coverage)
	assert.Equal(t, OwnerOrganization, state.Source.Owner)
}
