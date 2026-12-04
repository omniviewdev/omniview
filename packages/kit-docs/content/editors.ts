import type { Guide } from './catalog.ts';

export const entries = {
  CodeEditor: {
    category: 'Editors',
    summary: 'Read and edit YAML or JSON with keyboard navigation and optional local schema assistance.',
    guidance: [
      'Give the editor an accessible label and a container with a defined height.',
      'Keep the URI stable to preserve the draft and undo history. Change it when switching documents.',
      'Pass a local schema for completion, hover, and diagnostics. Validate submissions separately.',
      'Use presentation marks and initial folds only for the exact source text they describe. Plugins can check CodeEditor.supportsPresentation before passing presentation to an older host.',
    ],
  },
  DiffEditor: {
    category: 'Editors',
    summary: 'Review changes between two YAML or JSON documents in split or inline layout.',
    guidance: [
      'Give the comparison an accessible label and a container with a defined height.',
      'Pass the baseline as original and the current draft as modified. Only the current side is editable, and only when you pass onChange.',
      'Omit layout to let the editor adapt to the available width and offer a layout switch.',
    ],
  },
  EditorWorkspace: {
    category: 'Editors',
    summary: 'Share one toolbar and draft across source, form, and review views.',
    guidance: [
      'Control the selected view and draft in the caller. Pass the same URI and draft to the source and editable comparison.',
      'Keep CodeEditor mounted and hidden while another view is selected to retain its selection and undo history.',
      'Use actions for essential caller-owned controls and identity only if the surrounding surface does not name the document.',
    ],
  },
} satisfies Record<string, Guide>;
