import type { Guide } from './catalog.ts';

export const entries = {
  ThemeGallery: {
    summary:
      'Preview a theme across a small workspace, including text, tools, resource states and command surfaces.',
    guidance: [
      'Pass a complete palette from the theme catalog or compiler. A draft can be previewed before its contrast checks pass.',
      'Give adjacent previews distinct labels. Each gallery paints only its own region, without changing the installed theme.',
      'Select a resource, switch the graph to the past, or focus a validation field to inspect interaction states.',
    ],
  },
  CodeEditor: {
    summary:
      'Read and edit YAML, JSON, plain text or a language of your own with keyboard navigation, optional local schema assistance, completion from what the caller has in memory and the caller’s own problem markers.',
    guidance: [
      'Give the editor an accessible label and a container with a defined height.',
      'Keep the URI stable to preserve the draft and undo history. Change it when switching documents.',
      'Pass a local schema for completion, hover, and diagnostics. Validate submissions separately.',
      'Use presentation marks and initial folds only for the exact source text they describe. Plugins can check CodeEditor.supportsPresentation before passing presentation to an older host.',
      'Use language="text" for text that is no markup, such as a statement: no syntax and no schema. Pass markers for the problems you found in it (one-based lines and UTF-16 columns, a severity and a message): they are drawn in the text and listed in the problem navigator, and the first edit of a person clears them, so supply new ones for the new text. Keep the message as text beside the editor too.',
      'Pass a language definition as language for text in a language of your own: a tokenizer that names the tokens of one line and the state a line leaves to the next, the role of the theme that colours each token (so it follows every theme and names no colour), and its comments, brackets and the characters that open completions. The kit knows no language: it registers the definition once, by its id, so give the same one each time. A token the definition does not list is plain text.',
      'Pass completion to offer what is in memory at the caret, for a language you defined: it is called for each request with the text and the caret and answers items in the order to list them, each with a label, an optional detail and description (a name, a number), the text to insert and the units of the text it replaces. An item may carry a glyph (visual, type, fallback) that takes the place of the icon of its kind in the list: the window’s visual source resolves it as it does for a resource glyph. Without completion nothing is offered, and the list opens as a word is typed only while an editor has it.',
      'Pass suggestions="chosen" where a value that nobody chose does harm, such as the values of a release: the list opens as a word is typed or when it is asked for, with no row marked, so Enter stays a line break and Tab an indent until the person moves to a row with an arrow key. In YAML a name that is chosen brings no default of the schema with it. By default the first row is marked and Enter takes it. It holds for the list of a schema and for your own completion. An older host ignores it, so offer nothing there unless CodeEditor.supportsChosenSuggestions is true.',
      'Pass onRun to run what was written with Command or Control and Enter. The editor binds the keys and nothing else: it neither runs anything nor changes the text.',
      'Pass wrap for text whose lines are long and are read whole, such as a statement: the lines wrap to the width of the editor instead of scrolling sideways. It is where the editor starts; the Wrap command of its toolbar still switches it, and what the person chose stands until you pass the other value. The text is not changed and a line and a column stay those of the text, so a marker is under the same character wrapped or not.',
    ],
  },
  DiffEditor: {
    summary: 'Review changes between two YAML or JSON documents in split or inline layout.',
    guidance: [
      'Give the comparison an accessible label and a container with a defined height.',
      'Pass the baseline as original and the current draft as modified. Only the current side is editable, and only when you pass onChange.',
      'Omit layout to let the editor adapt to the available width and offer a layout switch.',
    ],
  },
  EditorWorkspace: {
    summary: 'Share one toolbar and draft across source, form, and review views.',
    guidance: [
      'Control the selected view and draft in the caller. Pass the same URI and draft to the source and editable comparison.',
      'Keep CodeEditor mounted and hidden while another view is selected to retain its selection and undo history.',
      'Use actions for essential caller-owned controls and identity only if the surrounding surface does not name the document.',
    ],
  },
} satisfies Record<string, Guide>;
