import type { editor, languages } from 'monaco-editor/esm/vs/editor/editor.api.js';
import type { VisualRef } from '../../shared/visualRef';
import type { CodeEditorProps, EditorCompletion } from './editorState';
import { nameOnly } from './nameOnly';

// The engine has one provider of a kind for all models of a language, and each asks here what the editor that holds the model wants.

/** What one editor gives the provider of its language: what its caller offers, and the node that draws a glyph (none: the row keeps the icon of its kind). */
export type Surface = Pick<CodeEditorProps, 'hover' | 'signature'> & {
  readonly completion: () => EditorCompletion | undefined;
  /** Only what the person chose may be written, so a name brings no value with it. */
  readonly chosen?: (() => boolean) | undefined;
  readonly glyph: (ref: VisualRef) => ChildNode | undefined;
};

/** Editors in one workspace may lease the same model. The last attachment
 * answers until it leaves, then the previous live editor takes over. */
const surfaces = new WeakMap<editor.ITextModel, Surface[]>();
export const surfaceOf = (model: editor.ITextModel): Surface | undefined =>
  surfaces.get(model)?.at(-1);

/** Lets the language providers ask the editor holding `model` for its caller's current help. Answers how to let go. */
export function attachSurface(model: editor.ITextModel, surface: Surface): () => void {
  const owners = surfaces.get(model) ?? [];
  owners.push(surface);
  surfaces.set(model, owners);
  return () => {
    const index = owners.indexOf(surface);
    if (index >= 0) {
      owners.splice(index, 1);
    }
  };
}

/** The YAML service writes the default of a schema after a name. This is its provider for an editor that writes only what was chosen, and the service's own for the others. */
export function choosing(
  provider: languages.CompletionItemProvider,
): languages.CompletionItemProvider {
  return {
    ...provider,
    async provideCompletionItems(model, position, context, token) {
      const list = await provider.provideCompletionItems(model, position, context, token);
      return list && surfaceOf(model)?.chosen?.()
        ? { ...list, suggestions: list.suggestions.flatMap((item) => nameOnly(item) ?? []) }
        : list;
    },
  };
}
