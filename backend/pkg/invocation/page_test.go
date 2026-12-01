package invocation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// Wails makes a window for each connection of a page's events socket, and resolves a call that arrives before the socket is registered, or
// while it is down, to the first native window: one document is three different windows. Its client id is what does not change.
func TestCallerOfIsTheDocumentWhicheverWindowWailsResolvedItTo(t *testing.T) {
	first := &pageWindow{realmWindow: realmWindow{Window: nil, id: 1, onClose: nil}, client: "page"}
	reconnected := &pageWindow{realmWindow: realmWindow{Window: nil, id: 2, onClose: nil}, client: "page"}
	firstNativeWindow := &realmWindow{Window: nil, id: 1, onClose: nil}
	asked := WithPage(context.Background(), "page")
	require.Equal(t, CallerOf(asked, first), CallerOf(asked, reconnected), "the same document after its events socket was made again")
	require.Equal(t, CallerOf(asked, first), CallerOf(asked, firstNativeWindow), "the same document before its events socket was registered")
	require.NotEqual(t, CallerOf(asked, first), CallerOf(WithPage(context.Background(), "another"), first), "another document served by the same window")
}

func TestCallerOfIsTheWindowForACallThatNamesNoDocument(t *testing.T) {
	first, second := &realmWindow{Window: nil, id: 1, onClose: nil}, &realmWindow{Window: nil, id: 2, onClose: nil}
	require.Equal(t, IdentityOf(first), CallerOf(context.Background(), first))
	require.NotEqual(t, CallerOf(context.Background(), first), CallerOf(context.Background(), second))
	require.Equal(t, IdentityOf(first), CallerOf(WithPage(context.Background(), ""), first), "an empty client id names no document")
	// A script that sends a document's client id is a caller of the window Wails gave that id, never the document.
	scripted := &pageWindow{realmWindow: realmWindow{Window: nil, id: 3, onClose: nil}, client: "page"}
	require.NotEqual(t, CallerOf(WithPage(context.Background(), "page"), first), CallerOf(context.Background(), scripted))
}
