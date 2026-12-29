package window

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SaveService saves what a page exports to a path the person picks in the native save dialog.
type SaveService struct{}

// FileDialogOptions defines options for file dialogs exposed to the frontend.
type FileDialogOptions struct {
	DefaultDirectory           string       `json:"defaultDirectory"`
	DefaultFilename            string       `json:"defaultFilename"`
	Title                      string       `json:"title"`
	Filters                    []FileFilter `json:"filters"`
	ShowHiddenFiles            bool         `json:"showHiddenFiles"`
	CanCreateDirectories       bool         `json:"canCreateDirectories"`
	ResolvesAliases            bool         `json:"resolvesAliases"`
	TreatPackagesAsDirectories bool         `json:"treatPackagesAsDirectories"`
}

// FileFilter defines a filter for dialog boxes.
type FileFilter struct {
	DisplayName string `json:"displayName"` // Filter information EG: "Image Files (*.jpg, *.png)"
	Pattern     string `json:"pattern"`     // semicolon separated list of extensions, EG: "*.jpg;*.png"
}

// SaveFileDialog opens a native save file dialog using the v3 Dialog API.
func (*SaveService) SaveFileDialog(opts FileDialogOptions) (string, error) {
	app := application.Get()
	dialog := app.Dialog.SaveFile()

	if opts.Title != "" {
		dialog.SetMessage(opts.Title)
	}
	if opts.DefaultDirectory != "" {
		dialog.SetDirectory(opts.DefaultDirectory)
	}
	if opts.DefaultFilename != "" {
		dialog.SetFilename(opts.DefaultFilename)
	}
	dialog.CanCreateDirectories(opts.CanCreateDirectories)
	dialog.ShowHiddenFiles(opts.ShowHiddenFiles)
	dialog.TreatsFilePackagesAsDirectories(opts.TreatPackagesAsDirectories)

	for _, f := range opts.Filters {
		dialog.AddFilter(f.DisplayName, f.Pattern)
	}

	return dialog.PromptForSingleSelection()
}

// WriteFileContent writes string content to the given file path.
func (*SaveService) WriteFileContent(path string, content string) error {
	return os.WriteFile(path, []byte(content), 0644) //nolint:gosec // an export the person saves where they chose, readable as any file they save
}
