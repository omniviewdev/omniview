package derived

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func userRule(id, extra string) string {
	return fmt.Sprintf(`{"id":%q,"target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}%s}`, id, extra)
}

func userDocument(rules ...string) string {
	return `{"version":2,"revision":1,"rules":[` + strings.Join(rules, ",") + `]}`
}

func issueIndexes(issues []Issue) []int {
	out := make([]int, 0, len(issues))
	for _, issue := range issues {
		out = append(out, issue.Rule)
	}
	return out
}

func TestParseUserRulesSkipsHostileRules(t *testing.T) {
	nine := strings.Repeat(`{"field":"name","op":"present"},`, 9)
	cases := []struct {
		name   string
		doc    string
		kept   []string
		issues []int
	}{
		{name: "not an object", doc: `[1,2]`, issues: []int{-1}},
		{name: "another version", doc: `{"version":1,"rules":[]}`, issues: []int{-1}},
		{name: "trailing data", doc: `{"version":2,"rules":[]} {}`, issues: []int{-1}},
		{name: "negative revision", doc: `{"version":2,"revision":-1,"rules":[]}`, issues: []int{-1}},
		{name: "unknown member", doc: `{"version":2,"extra":1,"rules":[` + userRule("user/a", "") + `]}`, kept: []string{"user/a"}, issues: []int{-1}},
		{name: "id outside user", doc: userDocument(userRule("pack/a", "")), issues: []int{0}},
		{name: "id too long", doc: userDocument(userRule("user/"+strings.Repeat("a", maxRuleIDBytes-4), "")), issues: []int{0}},
		{name: "id with spaces", doc: userDocument(userRule("user/a b", "")), issues: []int{0}},
		{name: "duplicate id", doc: userDocument(userRule("user/a", ""), userRule("user/a", "")), kept: []string{"user/a"}, issues: []int{1}},
		{name: "unknown rule member", doc: userDocument(userRule("user/a", `,"script":"x"`)), issues: []int{0}},
		{name: "too many conditions", doc: userDocument(userRule("user/a", `,"when":[`+strings.TrimSuffix(nine, ",")+`]`)), issues: []int{0}},
		{name: "asset outside the store", doc: userDocument(`{"id":"user/a","target":{"provider":"fixture","type":"pods"},"style":{"asset":"../../etc/passwd"}}`), issues: []int{0}},
		{name: "label too long", doc: userDocument(userRule("user/a", `,"label":"`+strings.Repeat("é", maxLabelRunes+1)+`"`)), issues: []int{0}},
		{name: "control characters", doc: userDocument(userRule("user/a", `,"label":"a\u0007b"`)), issues: []int{0}},
		{name: "two targets", doc: userDocument(`{"id":"user/a","target":{"provider":"fixture","type":"pods","folder":{"plugin":"k"}},"style":{"tone":"red"}}`), issues: []int{0}},
		{name: "glob in the middle", doc: userDocument(`{"id":"user/a","target":{"provider":"fixture","type":"a*/pods"},"style":{"tone":"red"}}`), issues: []int{0}},
		{name: "empty style", doc: userDocument(`{"id":"user/a","target":{"provider":"fixture","type":"pods"},"style":{}}`), issues: []int{0}},
		{name: "valid beside invalid", doc: userDocument(userRule("user/a", ""), `{"id":"user/b"}`, userRule("user/c", "")), kept: []string{"user/a", "user/c"}, issues: []int{1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rules, issues := ParseUserRules([]byte(c.doc))
			var kept []string
			for _, rule := range rules.List() {
				kept = append(kept, rule.ID)
			}
			if !slices.Equal(kept, c.kept) {
				t.Fatalf("kept %v, want %v", kept, c.kept)
			}
			if got := issueIndexes(issues); !slices.Equal(got, c.issues) {
				t.Fatalf("issues at %v (%v), want %v", got, issues, c.issues)
			}
			for _, issue := range issues {
				if issue.Message == "" || strings.Contains(issue.Message, "passwd") {
					t.Fatalf("issue %+v is empty or echoes document content", issue)
				}
			}
		})
	}
}

func TestParseUserRulesBoundsTheDocument(t *testing.T) {
	rules := make([]string, 0, maxDocumentRules+8)
	for i := range maxDocumentRules + 8 {
		rules = append(rules, userRule(fmt.Sprintf("user/r%d", i), ""))
	}
	parsed, issues := ParseUserRules([]byte(userDocument(rules...)))
	if len(parsed.List()) != MaxUserRules {
		t.Fatalf("kept %d rules, want %d", len(parsed.List()), MaxUserRules)
	}
	if issues[0].Rule != -1 {
		t.Fatalf("first issue %+v is not the document bound", issues[0])
	}
	if got, want := len(issues), 1+maxDocumentRules-MaxUserRules; got != want {
		t.Fatalf("%d issues, want %d: rules past the document bound are not read", got, want)
	}
	if last := issues[len(issues)-1]; last.Rule != maxDocumentRules-1 {
		t.Fatalf("last issue %+v, want rule %d", last, maxDocumentRules-1)
	}
}

const packPath = "visuals/pack.json"

func packBundle(doc string, files map[string][]byte) fstest.MapFS {
	bundle := fstest.MapFS{packPath: {Data: []byte(doc)}}
	for name, data := range files {
		bundle[name] = &fstest.MapFile{Data: data}
	}
	return bundle
}

func packJSON(members string) string {
	return `{"schema":"` + PackSchema + `","id":"fixture/icons"` + members + `}`
}

const svg = `<svg xmlns="http://www.w3.org/2000/svg"/>`

func TestParsePackReadsAssetsBesideThePack(t *testing.T) {
	doc := packJSON(`,"assets":[{"id":"logo","file":"icons/logo.svg","mode":"mask"}],` +
		`"types":[{"target":{"provider":"fixture","type":"pods"},"style":{"asset":"logo"}}],` +
		`"rules":[{"id":"red","target":{"provider":"fixture","type":"pods"},"when":[{"field":"phase","op":"eq","value":"Failed"}],"style":{"tone":"red"}}],` +
		`"provenance":{"sources":["anything"]}`)
	pack, err := ParsePack("fixture", packBundle(doc, map[string][]byte{"visuals/icons/logo.svg": []byte(svg)}), packPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(pack.Assets) != 1 || pack.Assets[0].File != "visuals/icons/logo.svg" || string(pack.Assets[0].Data) != svg {
		t.Fatalf("assets %+v", pack.Assets)
	}
	if len(pack.Rules) != 1 || pack.Rules[0].ID != "fixture/icons/red" {
		t.Fatalf("rules %+v", pack.Rules)
	}
}

func TestParsePackRefusesHostileBundles(t *testing.T) {
	asset := func(file, mode string) string {
		return `,"assets":[{"id":"logo","file":"` + file + `","mode":"` + mode + `"}]`
	}
	big := bytes.Repeat([]byte{'a'}, maxPackAssetBytes+1)
	var many strings.Builder
	for i := range maxPackRules + 1 {
		if i > 0 {
			many.WriteByte(',')
		}
		fmt.Fprintf(&many, `{"id":"r%d","target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}}`, i)
	}
	total := map[string][]byte{}
	var assets []string
	for i := range maxPackAssetTotal/maxPackAssetBytes + 1 {
		name := fmt.Sprintf("a%d.svg", i)
		total["visuals/"+name] = big[:maxPackAssetBytes]
		assets = append(assets, fmt.Sprintf(`{"id":"a%d","file":%q,"mode":"image"}`, i, name))
	}
	cases := []struct {
		name  string
		file  string
		doc   string
		files map[string][]byte
		fsys  fstest.MapFS
	}{
		{name: "pack outside the bundle", file: "../pack.json", doc: packJSON("")},
		{name: "pack that is not JSON", file: "visuals/pack.yaml", doc: packJSON("")},
		{name: "pack too large", doc: packJSON(`,"provenance":"` + strings.Repeat("a", maxPackBytes) + `"`)},
		{name: "unknown member", doc: packJSON(`,"script":"x"`)},
		{name: "another schema", doc: strings.Replace(packJSON(""), PackSchema, "omniview.visuals/v0", 1)},
		{name: "id of another plugin", doc: strings.Replace(packJSON(""), "fixture/icons", "other/icons", 1)},
		{name: "asset escaping the bundle", doc: packJSON(asset("../../secret.svg", "mask"))},
		{name: "asset of another format", doc: packJSON(asset("logo.gif", "mask")), files: map[string][]byte{"visuals/logo.gif": []byte("GIF89a")}},
		{name: "asset without a mode", doc: packJSON(asset("logo.svg", "")), files: map[string][]byte{"visuals/logo.svg": []byte(svg)}},
		{name: "asset too large", doc: packJSON(asset("logo.svg", "mask")), files: map[string][]byte{"visuals/logo.svg": big}},
		{name: "asset missing", doc: packJSON(asset("logo.svg", "mask"))},
		{name: "asset that is a directory", doc: packJSON(asset("dir.svg", "mask")),
			fsys: fstest.MapFS{"visuals/dir.svg": {Mode: fs.ModeDir | 0o755}}},
		{name: "assets over the total", doc: packJSON(`,"assets":[` + strings.Join(assets, ",") + `]`), files: total},
		{name: "asset declared twice", doc: packJSON(`,"assets":[{"id":"logo","file":"a.svg","mode":"mask"},{"id":"logo","file":"a.svg","mode":"mask"}]`),
			files: map[string][]byte{"visuals/a.svg": []byte(svg)}},
		{name: "undeclared asset", doc: packJSON(`,"rules":[{"id":"r","target":{"provider":"fixture","type":"pods"},"style":{"asset":"missing"}}]`)},
		{name: "rule aimed at connections", doc: packJSON(`,"rules":[{"id":"r","target":{"connection":{"plugin":"fixture"}},"style":{"tone":"red"}}]`)},
		{name: "rule declared twice", doc: packJSON(`,"rules":[` + strings.Repeat(`{"id":"r","target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}},`, 2) + `{"id":"s","target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}}]`)},
		{name: "too many rules", doc: packJSON(`,"rules":[` + many.String() + `]`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bundle := packBundle(c.doc, c.files)
			for name, file := range c.fsys {
				bundle[name] = file
			}
			file := c.file
			if file == "" {
				file = packPath
			} else {
				bundle[strings.TrimPrefix(file, "../")] = &fstest.MapFile{Data: []byte(c.doc)}
			}
			if pack, err := ParsePack("fixture", bundle, file); err == nil {
				t.Fatalf("pack loaded: %+v", pack.ID)
			}
		})
	}
}

func folderDocument(folders ...string) any {
	list := make([]any, 0, len(folders))
	for _, folder := range folders {
		id, name, _ := strings.Cut(folder, "=")
		list = append(list, map[string]any{"id": id, "name": name, "members": []any{"cluster-a"}})
	}
	return map[string]any{"version": float64(1), "folders": list}
}

func TestParseFoldersSkipsUnsoundFolders(t *testing.T) {
	document := folderDocument("prod=Production", "=No id", "empty=", "prod=Again",
		strings.Repeat("x", maxFolderIDBytes+1)+"=Long id", "bad=\xff")
	root, ok := document.(map[string]any)
	if !ok {
		t.Fatal("the folder document is not an object")
	}
	folders, ok := root["folders"].([]any)
	if !ok {
		t.Fatal("the folder document has no folder list")
	}
	root["folders"] = append(folders, "not a folder", map[string]any{"id": 7, "name": "seven"})
	got := ParseFolders(document)
	if len(got) != 1 || got[0].ID != "prod" || got[0].Name != "Production" || got[0].Labels != nil {
		t.Fatalf("folders %+v", got)
	}
	if ParseFolders(map[string]any{"version": float64(2), "folders": []any{map[string]any{"id": "a", "name": "A"}}}) != nil {
		t.Fatal("a document of another version was read")
	}
	if ParseFolders([]any{}) != nil || ParseFolders(nil) != nil {
		t.Fatal("a document that is not an object was read")
	}
	var lots []string
	for i := range maxFolders + 10 {
		lots = append(lots, fmt.Sprintf("f%d=Folder %d", i, i))
	}
	if many := ParseFolders(folderDocument(lots...)); len(many) != maxFolders {
		t.Fatalf("read %d folders, want %d", len(many), maxFolders)
	}
}

func TestFolderRulesResolveOnFolderKeys(t *testing.T) {
	h := newHarness(t)
	documents := map[string]any{"kubernetes": folderDocument("prod=Production", "dev=Development")}
	reads := 0
	h.engine.SetFolderSource(func(plugin string) []NamedInput {
		reads++
		return ParseFolders(documents[plugin])
	})
	h.engine.ApplySettings(userDocument(`{"id":"user/prod","target":{"folder":{"plugin":"kubernetes"}},`+
		`"when":[{"field":"name","op":"eq","value":"Production"}],"style":{"tone":"red","identity":"production"}}`), false)
	prod, dev := FolderKeyPrefix+"kubernetes/prod", FolderKeyPrefix+"kubernetes/dev"
	if reads != 0 {
		t.Fatal("folders were read before the plugin reported connections")
	}
	h.engine.SetConnections("kubernetes", []NamedInput{{ID: "cluster-a", Name: "Cluster A"}})
	expectStyle(t, h.engine.Visual(prod), VisualStyle{Tone: ToneRed, Identity: "production"})
	if h.engine.Visual(dev) != nil {
		t.Fatal("a folder the rule does not select has a binding")
	}
	if _, ok := h.engine.TypeStyles()[prod]; !ok {
		t.Fatal("the window snapshot lacks the folder's binding")
	}
	h.engine.SetConnections("kubernetes", []NamedInput{{ID: "cluster-a", Name: "Cluster A"}})
	if reads != 1 {
		t.Fatalf("folders were read %d times for one plugin", reads)
	}
	h.sink.reset()
	documents["kubernetes"] = folderDocument("dev=Production")
	h.engine.ReloadFolders("kubernetes")
	if h.engine.Visual(prod) != nil || h.sink.keyed(prod) != 1 {
		t.Fatal("a removed folder kept its binding or was not cleared once")
	}
	expectStyle(t, h.engine.Visual(dev), VisualStyle{Tone: ToneRed, Identity: "production"})
}

func TestDescribeReadsHeldAndUnheldRecords(t *testing.T) {
	h := newHarness(t, Rule{ID: "chart", Target: target("deployments"), When: []Selector{eq("chart", StringScalar("nginx"))}, Style: Style{Identity: "nginx"}})
	h.userRules(Rule{ID: "app", Target: target("deployments"), Part: "container", When: []Selector{eq("image", StringScalar("nginx:1"))}, Style: Style{Identity: "web"}})
	deployment := item{typ: "deployments", id: "web", ns: "default", uid: "d1",
		facts: map[string]resourcev2.FactValue{"chart": str("nginx")},
		parts: []resourcev2.DerivedPart{{Category: "container", Name: "app", Facts: map[string]resourcev2.FactValue{"image": str("nginx:1")}}}}
	record := func(i item) *resourcev2.Record {
		return &resourcev2.Record{Reference: *i.reference(), Coverage: resourcev2.Coverage{Kind: "complete"}, Derived: &resourcev2.DerivedFacts{Facts: i.facts, Parts: i.parts, Links: i.links}}
	}
	encode := func(facts *EntityFacts) string {
		t.Helper()
		data, err := json.Marshal(facts)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	want := `{"facts":{"chart":"nginx","name":"web","namespace":"default","type":"deployments"},"identity":"nginx",` +
		`"parts":[{"category":"container","name":"app","facts":{"image":"nginx:1"},"identity":"web"}]}`
	unheld := h.engine.Describe([]DescribeInput{
		{AddressKey: h.key("deployments", "web", "default"), Route: resourcev2.AccessRoute{}, Record: record(deployment)},
		{AddressKey: "unknown", Route: resourcev2.AccessRoute{}, Record: nil},
	})
	if got := encode(unheld[0]); got != want {
		t.Fatalf("unheld record reads %s, want %s", got, want)
	}
	if unheld[1] != nil {
		t.Fatal("an input with no record and no entity was described")
	}

	owner := controller("deployments", "web", "d1")
	owner.Target.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}
	pod := item{typ: "pods", id: "web-1", ns: "default", links: []resourcev2.DerivedLink{owner}}
	h.upsert(nil, deployment, pod)
	held := h.engine.Describe([]DescribeInput{{
		AddressKey: h.key("pods", "web-1", "default"), Route: resourcev2.AccessRoute{},
		Record: record(item{typ: "pods", id: "web-1", ns: "default"}),
	}})
	if got := encode(held[0]); got != `{"facts":{"name":"web-1","namespace":"default","type":"pods"},"identity":"nginx"}` {
		t.Fatalf("held record reads %s: the identity it inherits is missing", got)
	}
}

func TestHeldSidecarsRequireMatchingObservation(t *testing.T) {
	h := newHarness(t, Rule{ID: "style", Target: target("pods"), When: []Selector{eq("tier", StringScalar("gold"))}, Style: Style{Icon: "gold"}})
	pod := item{typ: "pods", id: "web", uid: "live", facts: map[string]resourcev2.FactValue{"tier": str("gold")}}
	observation := h.observed(pod, nil)
	observation.Route = resourcev2.AccessRoute{Connection: "local"}
	observation.Representation = resourcev2.Representation{ID: "model", Revision: "r1"}
	tx := h.holder.Begin()
	tx.Upsert(observation)
	tx.Commit()
	plain := resourcev2.Record{
		Reference: *observation.Reference, Representation: observation.Representation, Coverage: resourcev2.Coverage{Kind: "complete"},
	}
	input := DescribeInput{AddressKey: observation.Key, Route: observation.Route, Record: &plain}
	facts := h.engine.Describe([]DescribeInput{input})[0]
	_, hasTier := facts.Facts["tier"]
	if !hasTier || h.engine.VisualsOf(input.AddressKey, input.Route, &plain) == nil {
		t.Fatal("the exact ordinary model read lost its held facts or visuals")
	}
	for _, tc := range []struct {
		name   string
		change func(*DescribeInput, *resourcev2.Record)
	}{
		{"route", func(i *DescribeInput, _ *resourcev2.Record) { i.Route.Connection = "alias" }},
		{"representation", func(_ *DescribeInput, r *resourcev2.Record) { r.Representation.ID = "summary" }},
		{"revision", func(_ *DescribeInput, r *resourcev2.Record) { r.Representation.Revision = "r2" }},
		{"incarnation", func(_ *DescribeInput, r *resourcev2.Record) { r.Reference.Incarnation = new("replaced") }},
		{"coverage", func(_ *DescribeInput, r *resourcev2.Record) { r.Coverage.Kind = "partial" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, record := input, plain
			next.Record = &record
			tc.change(&next, &record)
			mismatched := h.engine.Describe([]DescribeInput{next})[0]
			_, leakedTier := mismatched.Facts["tier"]
			if leakedTier || h.engine.VisualsOf(next.AddressKey, next.Route, &record) != nil {
				t.Fatalf("mismatched observation leaked facts or visuals: %+v", mismatched)
			}
		})
	}
}
