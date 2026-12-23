package devworkspace

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"
)

// The runtime package carries a copy of the host's contract index, so a change of the index is a change of what the runtime's build reads.
func TestBuildReuseReadsTheContractIndexForTheRuntime(t *testing.T) {
	f := newReuseFixture(t)
	host := filepath.Join(f.g.workspace.Root, "host")
	writeGraphFixture(t, filepath.Join(host, "packages/omniviewdev-runtime/package.json"), `{"name":"@omniviewdev/runtime"}`+"\n")
	index := filepath.Join(host, "backend/internal/contractindex/index.json")
	writeGraphFixture(t, index, "{}\n")
	fixtureGit(t, host, "add", "-A")
	fixtureGit(t, host, "commit", "-m", "runtime")
	runtime := BuildNode{ID: runtimeNode, Directory: filepath.Join(host, "packages/omniviewdev-runtime")}
	inputs := func() [sha256.Size]byte {
		t.Helper()
		hash := sha256.New()
		if err := f.g.sourceInputs(context.Background(), runtime, hash); err != nil {
			t.Fatal(err)
		}
		return [sha256.Size]byte(hash.Sum(nil))
	}

	before := inputs()
	writeGraphFixture(t, index, `{"revision":1}`+"\n")
	if inputs() == before {
		t.Error("the runtime's inputs do not tell one contract index from another")
	}
}
