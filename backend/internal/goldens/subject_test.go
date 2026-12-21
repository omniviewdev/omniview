package goldens

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// subjectGolden is the runtime's fixture of resourcev2.Subject: the exact JSON Go writes for each subject, and the subjects ValidateSubject refuses. The runtime's
// subjectFromJSON is tested against the same file, so a change of the Go JSON fails both tests.
const subjectGolden = "../../../packages/omniviewdev-runtime/src/resource/v2/testdata/subject.json"

type subjectFixture struct {
	Version string `json:"version"`
	Valid   []struct {
		Name    string          `json:"name"`
		Subject json.RawMessage `json:"subject"`
	} `json:"valid"`
	Invalid []struct {
		Name    string          `json:"name"`
		Subject json.RawMessage `json:"subject"`
	} `json:"invalid"`
}

type subjectCase struct {
	name    string
	subject resourcev2.Subject
}

func goAddress(id string, scope ...resourcev2.ScopeEntry) resourcev2.ResourceAddress {
	if scope == nil {
		scope = []resourcev2.ScopeEntry{}
	}
	return resourcev2.ResourceAddress{Provider: "widgets", Authority: "acme", Type: "gadgets", Scope: scope, ID: id}
}

func goSubject(connection string, address *resourcev2.ResourceAddress, incarnation *string, part *resourcev2.Part) resourcev2.Subject {
	subject := resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: connection}, Part: part}
	if address != nil {
		subject.Reference = &resourcev2.ResourceReference{Address: *address, Incarnation: incarnation}
	}
	return subject
}

func validSubjects() []subjectCase {
	plain := goAddress("g-1")
	scoped := goAddress("g-2", resourcev2.ScopeEntry{Dimension: "zone", Value: "north"}, resourcev2.ScopeEntry{Dimension: "account", Value: "a-1"})
	escaped := goAddress("a<b>&\"c\"\u2028\\")
	return []subjectCase{
		{"resource", goSubject("c1", &plain, nil, nil)},
		{"resource with incarnation", goSubject("c1", &plain, new("uid-1"), nil)},
		{"resource with part", goSubject("c1", &plain, nil, &resourcev2.Part{Kind: "container", Name: "main"})},
		{"resource with incarnation and part", goSubject("c1", &plain, new("uid-1"), &resourcev2.Part{Kind: "container", Name: "main"})},
		{"connection", goSubject("c1", nil, nil, nil)},
		{"scope out of order", goSubject("c1", &scoped, new("uid-2"), nil)},
		{"text Go escapes", goSubject("c<1>&", &escaped, new("u\"1\""), &resourcev2.Part{Kind: "k<>&", Name: "n\u2028\u2029"})},
		{"part texts of 256 bytes", goSubject("c1", &plain, nil, &resourcev2.Part{Kind: strings.Repeat("k", 256), Name: strings.Repeat("é", 128)})},
		{"astral text", goSubject("c1", &plain, nil, &resourcev2.Part{Kind: "container", Name: "😀"})},
	}
}

func invalidSubjects() []subjectCase {
	plain := goAddress("g-1")
	part := func(kind, name string) *resourcev2.Part { return &resourcev2.Part{Kind: kind, Name: name} }
	return []subjectCase{
		{"empty incarnation", goSubject("c1", &plain, new(""), nil)},
		{"part without reference", goSubject("c1", nil, nil, part("container", "main"))},
		{"empty part kind", goSubject("c1", &plain, nil, part("", "main"))},
		{"empty part name", goSubject("c1", &plain, nil, part("container", ""))},
		{"part name over 256 bytes", goSubject("c1", &plain, nil, part("container", strings.Repeat("n", 257)))},
		{"part kind over 256 bytes", goSubject("c1", &plain, nil, part(strings.Repeat("é", 129), "main"))},
		{"empty connection", goSubject("", &plain, nil, nil)},
		{"empty connection of a connection", goSubject("", nil, nil, nil)},
	}
}

// unwritableSubjects are refused by ValidateSubject and, because an address validates itself when it is written, by Go's JSON in both directions: the fixture holds the JSON a peer could send.
func unwritableSubjects() []subjectCase {
	repeated := goAddress("g-1", resourcev2.ScopeEntry{Dimension: "zone", Value: "north"}, resourcev2.ScopeEntry{Dimension: "zone", Value: "south"})
	noID := goAddress("")
	return []subjectCase{
		{"empty address ID", goSubject("c1", &noID, nil, nil)},
		{"repeated dimension", goSubject("c1", &repeated, nil, nil)},
	}
}

// runtimeOnlySubjects names the refused subjects Go cannot hold: JSON text with a lone surrogate decodes in Go to U+FFFD, which is valid text, so only the runtime has to refuse them.
func runtimeOnlySubjects() []string {
	return []string{"lone surrogate in part name", "lone surrogate in connection", "lone surrogate in address ID", "lone surrogate in incarnation"}
}

func loadSubjectFixture(t *testing.T) subjectFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(subjectGolden))
	require.NoError(t, err, "the runtime has no golden file of subjects")
	var fixture subjectFixture
	require.NoError(t, json.Unmarshal(data, &fixture))
	return fixture
}

func compacted(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, json.Compact(&out, raw))
	return out.String()
}

// TestSubjectGoldenIsTheJSONGoWrites holds the one source of truth of the subject JSON: what Go marshals for a resourcev2.Subject. The runtime decodes the same file.
func TestSubjectGoldenIsTheJSONGoWrites(t *testing.T) {
	fixture := loadSubjectFixture(t)
	require.Equal(t, "omniview.subject.v1", fixture.Version)

	valid := validSubjects()
	require.Len(t, fixture.Valid, len(valid), "the fixture and the table list different valid subjects")
	for index, want := range valid {
		got := fixture.Valid[index]
		require.Equal(t, want.name, got.Name)

		written, err := json.Marshal(want.subject)
		require.NoError(t, err, want.name)
		require.Equal(t, string(written), compacted(t, got.Subject), "%s: the fixture is not the JSON Go writes", want.name)
		require.NoError(t, resourcev2.ValidateSubject(want.subject), want.name)

		// What Go writes it reads back whole.
		var back resourcev2.Subject
		require.NoError(t, json.Unmarshal(written, &back), want.name)
		require.NoError(t, resourcev2.ValidateSubject(back), want.name)
	}

	invalid := invalidSubjects()
	unwritable := unwritableSubjects()
	runtimeOnly := runtimeOnlySubjects()
	require.Len(t, fixture.Invalid, len(invalid)+len(unwritable)+len(runtimeOnly), "the fixture and the tables list different refused subjects")
	for index, want := range invalid {
		got := fixture.Invalid[index]
		require.Equal(t, want.name, got.Name)

		written, err := json.Marshal(want.subject)
		require.NoError(t, err, want.name)
		require.Equal(t, string(written), compacted(t, got.Subject), "%s: the fixture is not the JSON Go writes", want.name)
		require.Error(t, resourcev2.ValidateSubject(want.subject), want.name)
	}
	for index, want := range unwritable {
		got := fixture.Invalid[len(invalid)+index]
		require.Equal(t, want.name, got.Name)

		_, err := json.Marshal(want.subject)
		require.Error(t, err, want.name)
		var read resourcev2.Subject
		require.Error(t, json.Unmarshal(got.Subject, &read), want.name)
		require.Error(t, resourcev2.ValidateSubject(want.subject), want.name)
	}
	for index, name := range runtimeOnly {
		require.Equal(t, name, fixture.Invalid[len(invalid)+len(unwritable)+index].Name)
	}
}
