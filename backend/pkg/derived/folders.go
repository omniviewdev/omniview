package derived

import (
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// FoldersDataKey is the plugin data key a plugin keeps its connection folders
// under: {version: 1, folders: [{id, name, ...}]}. The store reads a folder's
// id and name; membership and the plugin's own folder rules stay the plugin's.
const FoldersDataKey = "folders.v1"

const (
	foldersVersion     = 1
	maxFolders         = 256
	maxFolderIDBytes   = 128
	maxFolderNameBytes = 256
)

// ParseFolders reads a folders document as the plugin data store decodes JSON.
// A document of another version reads as none. A folder whose id or name is
// empty, too long or not UTF-8, or whose id repeats an earlier one, is skipped;
// folders past the first maxFolders are not read.
func ParseFolders(document any) []NamedInput {
	root, ok := document.(map[string]any)
	if !ok {
		return nil
	}
	if version, number := root["version"].(float64); !number || version != foldersVersion {
		return nil
	}
	list, _ := root["folders"].([]any)
	if len(list) > maxFolders {
		list = list[:maxFolders]
	}
	out := make([]NamedInput, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		folder, _ := item.(map[string]any)
		id, _ := folder["id"].(string)
		name, _ := folder["name"].(string)
		if !folderText(id, maxFolderIDBytes) || !folderText(name, maxFolderNameBytes) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, NamedInput{ID: id, Name: name, Labels: nil})
	}
	return out
}

func folderText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text)
}

// SetFolderSource installs the reader of a plugin's folders. The store reads a
// plugin's folders when the plugin first reports its connections, and again on
// every ReloadFolders. Native composition only; call before connections sync.
func (e *Engine) SetFolderSource(source func(plugin string) []NamedInput) {
	e.mu.Lock()
	e.folderSource = source
	e.mu.Unlock()
}

// ReloadFolders re-reads one plugin's folders through the source, off the
// store's lock. Of reads that overlap, the one started last applies.
func (e *Engine) ReloadFolders(plugin string) {
	e.mu.Lock()
	source := e.folderSource
	if source == nil {
		e.mu.Unlock()
		return
	}
	e.folderReads[plugin]++
	read := e.folderReads[plugin]
	e.mu.Unlock()
	folders := source(plugin)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.folderReads[plugin] == read {
		e.setNamedLocked(visuals.TargetFolder, plugin, folders)
	}
}

// loadFoldersOnce reads a plugin's folders the first time it reports connections.
func (e *Engine) loadFoldersOnce(plugin string) {
	e.mu.RLock()
	first := e.folderSource != nil && e.folderReads[plugin] == 0
	e.mu.RUnlock()
	if first {
		e.ReloadFolders(plugin)
	}
}
