package agentout

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

type row struct {
	Name string `json:"name"`
	Size int    `json:"size"`
}

// padded is a row whose JSON is 30 bytes: {"name":"<10 characters>","size":1}.
func padded(i int) row {
	return row{Name: "row-" + strconv.Itoa(1000000 + i)[1:], Size: 1}
}

func paddedRows(n int) []row {
	rows := make([]row, n)
	for i := range rows {
		rows[i] = padded(i)
	}
	return rows
}

// compact is the JSON that the standard library writes for v when it does not escape HTML.
func compact(t *testing.T, v any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	require.NoError(t, enc.Encode(v))
	return strings.TrimSuffix(buf.String(), "\n")
}

func noticeOf(t *testing.T, omitted int, b Budget) string {
	t.Helper()
	line, err := json.Marshal(Truncation{Truncated: true, Omitted: omitted, Budget: b})
	require.NoError(t, err)
	return string(line)
}

func TestFitKeepsAListThatFitsWhole(t *testing.T) {
	in := []row{{Name: "a", Size: 1}, {Name: "<none>", Size: 2}}
	res, trunc := Fit(in, Budget{})
	require.JSONEq(t, `[{"name":"a","size":1},{"name":"<none>","size":2}]`, res.Text)
	require.Equal(t, in, res.Structured)
	require.Equal(t, Truncation{Truncated: false, Omitted: 0, Budget: Budget{ResponseBytes: DefaultResponseBytes}}, trunc)
}

func TestFitCutsAListToWholeEntriesAndSaysWhatItLeftOut(t *testing.T) {
	// Each entry is 30 bytes, so the text of the first k of 20 entries and its notice is
	// 31k + 62 + the digits of 20-k, and the first 10 are the most that 400 bytes hold.
	in := paddedRows(20)
	budget := Budget{ResponseBytes: 400}
	res, trunc := Fit(in, budget)

	require.Equal(t, compact(t, in[:10])+"\n"+noticeOf(t, 10, budget), res.Text)
	require.JSONEq(t, `{"truncated":true,"omitted":10,"budget":{"responseBytes":400}}`, strings.Split(res.Text, "\n")[1])
	require.Equal(t, Truncation{Truncated: true, Omitted: 10, Budget: budget}, trunc)
	require.Equal(t, in[:10], res.Structured)
	require.LessOrEqual(t, len(res.Text), budget.ResponseBytes)
}

func TestFitKeepsTheMostEntriesThatFitTheBudget(t *testing.T) {
	in := paddedRows(20)
	// 10 entries and the notice are 374 bytes and 11 entries and the notice are 404.
	for size, kept := range map[int]int{373: 9, 374: 10, 403: 10, 404: 11} {
		res, trunc := Fit(in, Budget{ResponseBytes: size})
		require.Equal(t, 20-kept, trunc.Omitted, "budget of %d bytes", size)
		require.LessOrEqual(t, len(res.Text), size, "budget of %d bytes", size)
	}
}

// The notice takes room that entries could have had, and a list that fits without one has
// none: 8 entries are 249 bytes and fit 256; 9 are 280, and the notice leaves room for 6.
func TestFitSavesNoRoomForANoticeThatIsNotNeeded(t *testing.T) {
	budget := Budget{ResponseBytes: MinResponseBytes}

	res, trunc := Fit(paddedRows(8), budget)
	require.False(t, trunc.Truncated)
	require.Len(t, res.Structured, 8)
	require.NotContains(t, res.Text, "truncated")

	res, trunc = Fit(paddedRows(9), budget)
	require.Equal(t, Truncation{Truncated: true, Omitted: 3, Budget: budget}, trunc)
	require.Len(t, res.Structured, 6)
	require.LessOrEqual(t, len(res.Text), MinResponseBytes)
}

// A reply of exactly the size of the budget fits, and one byte more does not.
func TestFitHoldsAReplyOfExactlyTheBudget(t *testing.T) {
	budget := Budget{ResponseBytes: MinResponseBytes}

	in := paddedRows(8)
	in[0].Name += strings.Repeat("y", 7) // 8 entries of 30 bytes are 249 bytes with their brackets and commas
	res, trunc := Fit(in, budget)
	require.Len(t, res.Text, MinResponseBytes)
	require.False(t, trunc.Truncated)
	require.Equal(t, in, res.Structured)

	in[0].Name += "y"
	res, trunc = Fit(in, budget)
	require.True(t, trunc.Truncated)
	require.LessOrEqual(t, len(res.Text), MinResponseBytes)

	res, trunc = Fit(strings.Repeat("x", MinResponseBytes-2), budget) // the two quotes make 256
	require.Len(t, res.Text, MinResponseBytes)
	require.False(t, trunc.Truncated)
	_, trunc = Fit(strings.Repeat("x", MinResponseBytes-1), budget)
	require.True(t, trunc.Truncated)
}

func TestFitStopsAtTheItemLimitBeforeTheBytesRunOut(t *testing.T) {
	in := paddedRows(5)
	res, trunc := Fit(in, Budget{ItemLimit: 2})
	budget := Budget{ResponseBytes: DefaultResponseBytes, ItemLimit: 2}
	require.Equal(t, compact(t, in[:2])+"\n"+noticeOf(t, 3, budget), res.Text)
	require.Equal(t, Truncation{Truncated: true, Omitted: 3, Budget: budget}, trunc)
	require.Equal(t, in[:2], res.Structured)

	// A limit that the list does not reach cuts nothing.
	res, trunc = Fit(in, Budget{ItemLimit: 5})
	require.False(t, trunc.Truncated)
	require.Equal(t, in, res.Structured)
	res, trunc = Fit(in, Budget{ItemLimit: -3})
	require.False(t, trunc.Truncated)
	require.Equal(t, 0, trunc.Budget.ItemLimit)
	require.Equal(t, compact(t, in), res.Text)
}

// An entry is kept whole or left out: it is never cut. When the first one does not fit, the
// reply shows none, and it says so.
func TestFitLeavesOutAnEntryThatDoesNotFitAndEveryOneAfterIt(t *testing.T) {
	in := []row{{Name: strings.Repeat("x", 400), Size: 1}, {Name: "small", Size: 2}}
	budget := Budget{ResponseBytes: MinResponseBytes}
	res, trunc := Fit(in, budget)
	require.Equal(t, "[]\n"+noticeOf(t, 2, budget), res.Text)
	require.Equal(t, Truncation{Truncated: true, Omitted: 2, Budget: budget}, trunc)
	require.Equal(t, []row{}, res.Structured, "the list that the text shows is empty, and it is still a list")
}

func TestFitShowsAValueThatIsNotAListWholeOrNotAtAll(t *testing.T) {
	type wrapper struct {
		Items []string `json:"items"`
	}
	small := wrapper{Items: []string{"a"}}
	res, trunc := Fit(small, Budget{})
	require.JSONEq(t, `{"items":["a"]}`, res.Text)
	require.Equal(t, small, res.Structured)
	require.False(t, trunc.Truncated)

	big := wrapper{Items: []string{strings.Repeat("x", 300)}}
	budget := Budget{ResponseBytes: MinResponseBytes}
	res, trunc = Fit(big, budget)
	require.JSONEq(t, `{"truncated":true,"budget":{"responseBytes":256}}`, res.Text)
	require.Nil(t, res.Structured)
	require.Equal(t, Truncation{Truncated: true, Omitted: 0, Budget: budget}, trunc, "nothing was counted, so no count is claimed")

	// A text is a value too.
	res, trunc = Fit(strings.Repeat("x", 300), budget)
	require.JSONEq(t, `{"truncated":true,"budget":{"responseBytes":256}}`, res.Text)
	require.True(t, trunc.Truncated)
}

func TestFitEncodesTheWayTheStandardLibraryDoesWithoutEscapingHTML(t *testing.T) {
	res, _ := Fit([]string{"<none>", "a&b", "x>y"}, Budget{})
	require.Equal(t, `["<none>","a&b","x>y"]`, res.Text)

	res, _ = Fit(map[string]any{"b": nil, "a": []int{1}}, Budget{})
	require.JSONEq(t, `{"a":[1],"b":null}`, res.Text)
	require.NotContains(t, res.Text, " ", "the JSON is compact")

	res, _ = Fit("line\n\"quoted\" \u2028", Budget{})
	require.Equal(t, `"line\n\"quoted\" \u2028"`, res.Text)

	// A byte that is not UTF-8 does not reach the text as it is.
	res, _ = Fit([]string{"a\xffb", "\xc0\xbc"}, Budget{})
	require.True(t, utf8.ValidString(res.Text), "%q", res.Text)
}

func TestFitHasATextForEveryValue(t *testing.T) {
	var none []row
	cyclic := &cycle{}
	cyclic.Next = cyclic
	for name, v := range map[string]any{
		"nil":                nil,
		"a nil slice":        none,
		"an empty slice":     []row{},
		"a nil pointer":      (*[]row)(nil),
		"a number":           42,
		"a string":           "x",
		"bytes":              []byte("abc"),
		"a raw message":      json.RawMessage(`{"a": 1}`),
		"an object":          row{Name: "x", Size: 1},
		"a cyclic structure": cyclic,
		"a channel":          make(chan int),
		"NaN":                math.NaN(),
	} {
		res, trunc := Fit(v, Budget{})
		require.NotEmpty(t, res.Text, name)
		require.GreaterOrEqual(t, trunc.Budget.ResponseBytes, MinResponseBytes, name)
	}
	res, _ := Fit(nil, Budget{})
	require.Equal(t, "null", res.Text)
	res, _ = Fit(none, Budget{})
	require.Equal(t, "null", res.Text)
	res, _ = Fit([]row{}, Budget{})
	require.Equal(t, "[]", res.Text)
}

type cycle struct{ Next *cycle }

func TestFitAnswersAValueThatCannotBeEncodedWithOneFixedLine(t *testing.T) {
	line := `{"error":"the result cannot be shown as JSON"}`
	cyclic := &cycle{}
	cyclic.Next = cyclic
	for name, v := range map[string]any{
		"a cycle":                cyclic,
		"a channel":              make(chan int),
		"NaN":                    math.NaN(),
		"an entry of a list":     []any{1, make(chan int)},
		"a raw message of junk":  json.RawMessage(`{`),
		"a list with a bad pair": []any{map[string]any{"f": func() {}}},
	} {
		res, trunc := Fit(v, Budget{})
		require.Equal(t, line, res.Text, name)
		require.Nil(t, res.Structured, name)
		require.False(t, trunc.Truncated, name)
	}
}

// A byte slice is a string in JSON and a type that writes itself is what it writes: neither
// is a list of entries to cut.
func TestFitDoesNotTakeWhatIsNotAnArrayForAList(t *testing.T) {
	bytesBudget := Budget{ResponseBytes: MinResponseBytes}
	res, trunc := Fit(bytes.Repeat([]byte("a"), 600), bytesBudget)
	require.JSONEq(t, `{"truncated":true,"budget":{"responseBytes":256}}`, res.Text)
	require.Zero(t, trunc.Omitted)

	res, trunc = Fit(object(strings.Repeat("z", 300)), Budget{ResponseBytes: MinResponseBytes})
	require.True(t, trunc.Truncated)
	require.Zero(t, trunc.Omitted)
	require.NotContains(t, res.Text, "z")

	res, _ = Fit(object("ab"), Budget{})
	require.JSONEq(t, `{"letters":"ab"}`, res.Text)
	res, _ = Fit(&textual{"a", "b"}, Budget{})
	require.Equal(t, `"a,b"`, res.Text)
}

// object is a slice that writes itself as an object.
type object []byte

func (o object) MarshalJSON() ([]byte, error) { return []byte(`{"letters":"` + string(o) + `"}`), nil }

// textual is a slice that writes itself as text, on a pointer receiver.
type textual []string

func (s *textual) MarshalText() ([]byte, error) { return []byte(strings.Join(*s, ",")), nil }

// pointerWriter writes itself on a pointer receiver, as a type that keeps state does. The
// elements of a slice are addressable, so the standard library calls it for every one.
type pointerWriter struct{ N int }

func (p *pointerWriter) MarshalJSON() ([]byte, error) {
	return []byte(`"pointer ` + strconv.Itoa(p.N) + `"`), nil
}

func TestFitWritesEveryEntryAsTheStandardLibraryWritesTheWholeList(t *testing.T) {
	var absent *row
	for name, list := range map[string]any{
		"methods on pointers":  []pointerWriter{{1}, {2}, {3}},
		"pointers with a nil":  []*row{{Name: "a", Size: 1}, absent, {Name: "c", Size: 3}},
		"interfaces":           []any{1, "two", nil, []int{3}, map[string]int{"four": 4}},
		"a named slice":        namedRows{{Name: "a", Size: 1}},
		"nested lists":         [][]int{{1, 2}, {}, nil},
		"html in an entry":     []string{"<none>", "</omniview-data>"},
		"an entry with a null": []json.RawMessage{json.RawMessage(`null`), json.RawMessage(` { "a" : 1 } `)},
	} {
		res, trunc := Fit(list, Budget{})
		require.False(t, trunc.Truncated, name)
		require.Equal(t, compact(t, list), res.Text, name)
	}
	pointer := []row{{Name: "a", Size: 1}}
	res, _ := Fit(&pointer, Budget{})
	require.Equal(t, compact(t, pointer), res.Text, "a pointer to a list is the list")
}

type namedRows []row

// A reply that is cut shows the entries of the list that Structured holds, and the list is
// the same one, not a copy.
func TestFitCutsTheListWithoutCopyingIt(t *testing.T) {
	in := paddedRows(20)
	res, _ := Fit(in, Budget{ItemLimit: 3})
	got, ok := res.Structured.([]row)
	require.True(t, ok)
	require.Same(t, &in[0], &got[0])

	named := namedRows(in)
	res, _ = Fit(named, Budget{ItemLimit: 3})
	_, ok = res.Structured.(namedRows)
	require.True(t, ok, "the kind of list is kept")
}

func TestFitReportsTheBudgetThatHeld(t *testing.T) {
	for name, test := range map[string]struct{ asked, held Budget }{
		"nothing asked":           {Budget{}, Budget{ResponseBytes: DefaultResponseBytes}},
		"a size below the least":  {Budget{ResponseBytes: 1}, Budget{ResponseBytes: MinResponseBytes}},
		"a size above the most":   {Budget{ResponseBytes: MaxResponseBytes + 1}, Budget{ResponseBytes: MaxResponseBytes}},
		"a size far above":        {Budget{ResponseBytes: math.MaxInt}, Budget{ResponseBytes: MaxResponseBytes}},
		"a size in range":         {Budget{ResponseBytes: 5000, ItemLimit: 7}, Budget{ResponseBytes: 5000, ItemLimit: 7}},
		"the most":                {Budget{ResponseBytes: MaxResponseBytes}, Budget{ResponseBytes: MaxResponseBytes}},
		"a negative size":         {Budget{ResponseBytes: -1}, Budget{ResponseBytes: DefaultResponseBytes}},
		"a limit with no size":    {Budget{ItemLimit: 3}, Budget{ResponseBytes: DefaultResponseBytes, ItemLimit: 3}},
		"a huge limit":            {Budget{ItemLimit: math.MaxInt}, Budget{ResponseBytes: DefaultResponseBytes, ItemLimit: math.MaxInt}},
		"the least raised, whole": {Budget{ResponseBytes: MinResponseBytes - 1}, Budget{ResponseBytes: MinResponseBytes}},
	} {
		_, trunc := Fit("x", test.asked)
		require.Equal(t, test.held, trunc.Budget, name)
	}
	require.Equal(t, 32768, DefaultResponseBytes)
	require.Equal(t, 262144, MaxResponseBytes)
}

func TestTruncationIsTheLineThatEndsACutReply(t *testing.T) {
	line, err := json.Marshal(Truncation{Truncated: true, Omitted: 3, Budget: Budget{ResponseBytes: 4096, ItemLimit: 10}})
	require.NoError(t, err)
	require.JSONEq(t, `{"truncated":true,"omitted":3,"budget":{"responseBytes":4096,"itemLimit":10}}`, string(line))

	line, err = json.Marshal(Truncation{Truncated: false, Omitted: 0, Budget: Budget{ResponseBytes: 4096}})
	require.NoError(t, err)
	require.JSONEq(t, `{"truncated":false,"budget":{"responseBytes":4096}}`, string(line))
}

// The room that Fit sets aside for the notice is its length with the digits of the count
// left out, and a reply is checked against it for every entry it writes: it has to be exact.
func TestNoticeSpareIsTheLengthOfANoticeWithoutTheDigitsOfItsCount(t *testing.T) {
	for _, b := range []Budget{
		{ResponseBytes: MinResponseBytes},
		{ResponseBytes: MaxResponseBytes, ItemLimit: math.MaxInt},
		{ResponseBytes: 5000, ItemLimit: 20},
	} {
		for _, omitted := range []int{1, 9, 10, 99, 100, 12345, math.MaxInt} {
			require.Len(t, noticeOf(t, omitted, b), noticeSpare(b)+digits(omitted), "%d in %+v", omitted, b)
			require.Equal(t, noticeOf(t, omitted, b), notice(Truncation{Truncated: true, Omitted: omitted, Budget: b}))
		}
	}
}

// slowFit is what Fit does to a list, as the plainest definition: of the first k entries
// for k from the most that the item limit allows down to none, the longest whose text,
// with its notice when it is not the whole list, fits the budget.
func slowFit(t *testing.T, list []row, asked Budget) (string, int, Budget) {
	t.Helper()
	b := asked.effective()
	limit := len(list)
	if b.ItemLimit > 0 {
		limit = min(limit, b.ItemLimit)
	}
	for k := limit; k >= 0; k-- {
		text := compact(t, list[:k])
		if k < len(list) {
			text += "\n" + noticeOf(t, len(list)-k, b)
		}
		if len(text) <= b.ResponseBytes {
			return text, k, b
		}
	}
	t.Fatalf("no number of entries of %d fits %+v", len(list), b)
	return "", 0, b
}

// A list is cut to the longest run of its first entries that fits, whatever the sizes of
// the entries, the budget and the limit, and what Fit returns is never over either bound.
func TestFitMatchesTheLongestRunThatFitsAndNeverGoesOverTheBudget(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	alphabet := []rune("abcxyz \"\\<>&\n\t\u00e9\u2028\U0001F600")
	for round := range 3000 {
		list := make([]row, rng.IntN(40))
		for i := range list {
			name := make([]rune, rng.IntN(rng.IntN(60)+1))
			for j := range name {
				name[j] = alphabet[rng.IntN(len(alphabet))]
			}
			list[i] = row{Name: string(name), Size: rng.IntN(1 << rng.IntN(31))}
		}
		asked := Budget{ResponseBytes: MinResponseBytes + rng.IntN(1500), ItemLimit: rng.IntN(15) - 2}
		if round%7 == 0 {
			asked.ResponseBytes = 0
		}
		want, kept, held := slowFit(t, list, asked)

		res, trunc := Fit(list, asked)
		require.Equal(t, want, res.Text, "round %d: %d entries, %+v", round, len(list), asked)
		require.LessOrEqual(t, len(res.Text), held.ResponseBytes)
		require.NotEmpty(t, res.Text)
		require.Equal(t, Truncation{Truncated: kept < len(list), Omitted: len(list) - kept, Budget: held}, trunc)
		if held.ItemLimit > 0 {
			require.LessOrEqual(t, kept, held.ItemLimit)
		}
		shown, ok := res.Structured.([]row)
		require.True(t, ok)
		require.Equal(t, list[:kept], shown)
		require.Equal(t, compact(t, shown), strings.SplitN(res.Text, "\n", 2)[0], "the text shows the entries of Structured")
	}
}
