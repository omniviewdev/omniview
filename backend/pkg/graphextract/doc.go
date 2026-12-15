package graphextract

import "github.com/tidwall/gjson"

// docMemo is how many paths a [Doc] remembers. A type reads a handful: the field path and the scope of each declaration, and the fields of its keys.
const docMemo = 6

// Doc is the JSON body of one member, looked up for the paths that are asked of it. What the declarations of a type read for its edges and what the type declares as keys are looked up in the same Doc, and a
// path that both ask, or that two declarations ask, is looked up once: one scan of the body, and one copy of what it found. A Doc holds no more than [docMemo] paths in a fixed space and allocates none for
// them, so that a member costs the host the scan of the paths it names and nothing for the sharing.
//
// A result is a copy: it is none of the body, so that a caller may keep what it found. A Doc is not safe for concurrent use, and is for one body.
type Doc struct {
	body  []byte
	asked [docMemo]docAsk
	n     int
}

type docAsk struct {
	path   string
	result gjson.Result
}

// NewDoc makes the Doc of a body, which is the JSON of the resource.
func NewDoc(body []byte) Doc {
	return Doc{body: body, asked: [docMemo]docAsk{}, n: 0}
}

// Body is the JSON the Doc reads.
func (d *Doc) Body() []byte { return d.body }

// Get looks up a path in the body, with the syntax of [gjson]. What an earlier call found for the same path is what it returns: the body is scanned for a path once.
func (d *Doc) Get(path string) gjson.Result {
	for i := range d.n {
		if d.asked[i].path == path {
			return d.asked[i].result
		}
	}
	result := gjson.GetBytes(d.body, path)
	if d.n < docMemo {
		d.asked[d.n] = docAsk{path: path, result: result}
		d.n++
	}
	return result
}
