package devworkspace

import (
	"context"
	"path/filepath"
	"testing"
)

// The reuse key of a node that ends up in the host says which UI flavour it was built for, so a next host is never built from a cached current frontend or the
// other way round; an unset flavour is the current one, and the two spellings share their keys.
func TestBuildReuseKeysTellTheUIFlavoursApart(t *testing.T) {
	t.Setenv("OMNIVIEW_UI", "next")
	f := newReuseFixture(t)
	host := filepath.Join(f.g.workspace.Root, "host")
	writeGraphFixture(t, filepath.Join(host, "packages/kit/package.json"), `{"name":"@omniviewdev/kit","version":"1.0.0","private":true,"packageManager":"pnpm@12.14.0","main":"dist/index.js","scripts":{"build":"builder"}}`+"\n")
	writeGraphFixture(t, filepath.Join(host, "packages/kit/src/entry.ts"), "export const kit = 1;\n")
	fixtureGit(t, host, "add", "-A")
	fixtureGit(t, host, "commit", "-m", "kit")
	// Every node has the same recorded output whatever the flavour, so only the flavour can move a key.
	for _, n := range f.nodes {
		f.g.recordOutput(n.ID, "out-"+n.ID)
	}
	key := func(g *BuildGraph, n BuildNode, flavour string) string {
		t.Helper()
		t.Setenv("OMNIVIEW_UI", flavour)
		k, err := g.nodeInputs(context.Background(), n)
		if err != nil {
			t.Fatalf("%s under %q: %v", n.ID, flavour, err)
		}
		return k
	}
	for _, n := range f.nodes {
		next, current, unset := key(f.g, n, "next"), key(f.g, n, "current"), key(f.g, n, "")
		if inHost := n.ID == "host-frontend" || n.Kind == bindingsNode; inHost && next == current {
			t.Errorf("the key of %s does not tell the next flavour from the current one", n.ID)
		}
		if unset != current {
			t.Errorf("the key of %s differs between an unset flavour and the current one", n.ID)
		}
	}
	// The host binary is planned by a fixture of its own, which seeds the published host the node's key reads.
	hostGraph, hostBackend, _, _ := newHostReuseFixture(t, []byte("host executable"))
	next, current, unset := key(hostGraph, hostBackend, "next"), key(hostGraph, hostBackend, "current"), key(hostGraph, hostBackend, "")
	if next == current {
		t.Errorf("the key of %s does not tell the next flavour from the current one", hostBackend.ID)
	}
	if unset != current {
		t.Errorf("the key of %s differs between an unset flavour and the current one", hostBackend.ID)
	}
}
