import { languages, type editor, type IPosition } from 'monaco-editor/esm/vs/editor/editor.api.js';
import type { VisualRef } from '../../shared/visualRef';
import type { CodeEditorProps, EditorCompletion, EditorCompletionItem, EditorCompletionKind, EditorLanguageDefinition, EditorToken, EditorTokenizer } from './editorState';
import { addSyntax } from './platform';
import { drawGlyphOf } from './suggestGlyphs';
import { isSyntaxRole, type SyntaxRule } from './syntax';

// The languages a caller defines. The editor knows none: a definition is registered with the engine the first time an editor is given it (the tokenizer that reads it, the colours of its tokens, the facts the editor needs to edit it), and the one provider of
// completions it has asks the editor that holds the model, at each request, what that editor's caller offers.

/** The names the kit's own languages go by, and the engine's for plain text: a definition may not take one. */
const TAKEN: Readonly<Record<string, true>> = { yaml: true, json: true, text: true, plaintext: true };

const NAME = /^[a-z][a-z0-9-]*$/u;

/** The languages registered, by name. */
const registered = new Set<string>();
let registrations = 0;

/** What one editor gives the provider of its language: what its caller offers, and the node that draws a glyph (none: the row keeps the icon of its kind). */
export type Surface = Pick<CodeEditorProps, 'hover' | 'signature'> & {
  readonly completion: () => EditorCompletion | undefined;
  readonly glyph: (ref: VisualRef) => ChildNode | undefined;
};

/** Editors in one workspace may lease the same model. The last attachment
 * answers until it leaves, then the previous live editor takes over. */
const surfaces = new WeakMap<editor.ITextModel, Surface[]>();
const surfaceOf = (model: editor.ITextModel): Surface | undefined => surfaces.get(model)?.at(-1);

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

/** What each state the engine holds between lines stands for: the tokenizer's own state, which the engine never reads. */
const remembered = new WeakMap<languages.IState, unknown>();

/** A state for the engine to hold: it is the same as another of the language when the tokenizer says they mean the same. */
function rememberOf(value: unknown, tokenizer: EditorTokenizer): languages.IState {
  const state: languages.IState = {
    clone: () => state,
    equals: (other) => remembered.has(other) && (Object.is(remembered.get(other), value) || (tokenizer.same?.(value, remembered.get(other)) ?? false)),
  };
  remembered.set(state, value);
  return state;
}

/**
 * The tokens of a line as the engine takes them: the first starts at the first unit and each where the one before ended (a gap is plain text), and a token the definition gives no colour is plain text. A token that a tokenizer lists out of order or past the
 * end of the line is cut to what is left, so that a fault of a caller cannot break the engine's reading of the text.
 */
export function tokensOf(line: string, listed: readonly EditorToken[], scopes: ReadonlyMap<string, string>): languages.IToken[] {
  const tokens: languages.IToken[] = [];
  let at = 0;
  for (const { start, end, token } of listed) {
    const from = Math.max(start, at);
    const to = Math.min(end, line.length);
    if (to <= from) {
      continue;
    }

    if (from > at) {
      tokens.push({ startIndex: at, scopes: '' });
    }

    tokens.push({ startIndex: from, scopes: scopes.get(token) ?? '' });
    at = to;
  }

  if (at < line.length || tokens.length === 0) {
    tokens.push({ startIndex: at, scopes: '' });
  }

  return tokens;
}

function tokensProviderOf(tokenizer: EditorTokenizer, scopes: ReadonlyMap<string, string>): languages.TokensProvider {
  return {
    getInitialState: () => rememberOf(tokenizer.start, tokenizer),
    tokenize(line, state) {
      const read = tokenizer.tokenize(line, remembered.has(state) ? remembered.get(state) : tokenizer.start);
      return { tokens: tokensOf(line, read.tokens, scopes), endState: rememberOf(read.end, tokenizer) };
    },
  };
}

const KINDS: Readonly<Record<EditorCompletionKind, () => languages.CompletionItemKind>> = {
  keyword: () => languages.CompletionItemKind.Keyword,
  function: () => languages.CompletionItemKind.Function,
  method: () => languages.CompletionItemKind.Method,
  class: () => languages.CompletionItemKind.Class,
  type: () => languages.CompletionItemKind.TypeParameter,
  property: () => languages.CompletionItemKind.Property,
  field: () => languages.CompletionItemKind.Field,
  variable: () => languages.CompletionItemKind.Variable,
  constant: () => languages.CompletionItemKind.Constant,
  snippet: () => languages.CompletionItemKind.Snippet,
};

/**
 * The row of the list for an item. The engine requires a range on the caret's line that holds the caret, so the range is cut to that; it inserts up to the caret and replaces to the end of the item's range. The list keeps the order the caller gave, among
 * rows the typing scores alike.
 */
export function suggestionOf(model: editor.ITextModel, caret: IPosition, item: EditorCompletionItem, index: number, glyph: Surface['glyph']): languages.CompletionItem {
  const here = model.getOffsetAt(caret);
  const onLine = (offset: number): IPosition => {
    const position = model.getPositionAt(offset);
    return position.lineNumber === caret.lineNumber ? position : caret;
  };

  const from = onLine(Math.min(item.start, here));
  const to = onLine(Math.max(item.end, here));
  const rangeTo = (end: IPosition) => ({ startLineNumber: from.lineNumber, startColumn: from.column, endLineNumber: end.lineNumber, endColumn: end.column });
  const suggestion: languages.CompletionItem = {
    label: item.detail === undefined && item.description === undefined
      ? item.label
      : { label: item.label, ...(item.detail === undefined ? {} : { detail: ` ${item.detail}` }), ...(item.description === undefined ? {} : { description: item.description }) },
    kind: KINDS[item.kind](),
    insertText: item.insert,
    ...(item.snippet === true ? { insertTextRules: languages.CompletionItemInsertTextRule.InsertAsSnippet } : {}),
    ...(item.retrigger === true ? { command: { id: 'editor.action.triggerSuggest', title: '' } } : {}),
    ...(item.filter === undefined ? {} : { filterText: item.filter }),
    sortText: String(index).padStart(6, '0'),
    range: { insert: rangeTo(caret), replace: rangeTo(to) },
  };
  if (item.glyph !== undefined) {
    drawGlyphOf(suggestion, () => (item.glyph === undefined ? undefined : glyph(item.glyph)));
  }

  return suggestion;
}

function providerOf(triggers: readonly string[] | undefined): languages.CompletionItemProvider {
  return {
    ...(triggers === undefined ? {} : { triggerCharacters: [...triggers] }),
    async provideCompletionItems(model, position, context, token) {
      const surface = surfaceOf(model);
      const complete = surface?.completion();
      if (surface === undefined || complete === undefined) {
        return { suggestions: [] };
      }

      const trigger = context.triggerKind === languages.CompletionTriggerKind.TriggerCharacter ? context.triggerCharacter : undefined;
      const items = await complete({ text: model.getValue(), offset: model.getOffsetAt(position), ...(trigger === undefined ? {} : { trigger }) });
      if (token.isCancellationRequested || model.isDisposed()) {
        return { suggestions: [] };
      }

      return { suggestions: items.map((item, index) => suggestionOf(model, position, item, index, surface.glyph)) };
    },
  };
}

const hover: languages.HoverProvider = {
  provideHover(model, position) {
    const found = surfaceOf(model)?.hover?.({ text: model.getValue(), offset: model.getOffsetAt(position) });
    if (found === undefined) {
      return undefined;
    }

    const start = model.getPositionAt(found.start);
    const end = model.getPositionAt(found.end);
    // The engine reads Markdown. Give it an indented code block so even a line
    // of caller data that looks like a link or image stays literal text.
    const value = found.lines.map((line) => `    ${line.replace(/[\r\n]/gu, ' ')}`).join('\n');
    return {
      range: { startLineNumber: start.lineNumber, startColumn: start.column, endLineNumber: end.lineNumber, endColumn: end.column },
      contents: [{ value }],
    };
  },
};

function signatureOf(triggers: readonly string[]): languages.SignatureHelpProvider {
  return {
    signatureHelpTriggerCharacters: triggers,
    provideSignatureHelp(model, position) {
      const found = surfaceOf(model)?.signature?.({ text: model.getValue(), offset: model.getOffsetAt(position) });
      if (found === undefined) {
        return undefined;
      }

      const { label, detail, parameters, activeParameter } = found;
      return {
        value: {
          activeSignature: 0,
          activeParameter,
          signatures: [{ label, parameters: parameters.map((name) => ({ label: name })), ...(detail === undefined ? {} : { documentation: detail }) }],
        },
        dispose() {
          // Required by the engine. These are values; no session was opened.
        },
      };
    },
  };
}

/** The editor's own facts of a language: what a definition does not say, the engine's defaults say. */
function configurationOf({ comments, brackets, autoClosing, word }: EditorLanguageDefinition): languages.LanguageConfiguration {
  return {
    ...(comments === undefined ? {} : { comments: { ...(comments.line === undefined ? {} : { lineComment: comments.line }), ...(comments.block === undefined ? {} : { blockComment: [comments.block[0], comments.block[1]] satisfies [string, string] }) } }),
    ...(brackets === undefined ? {} : { brackets: brackets.map(([open, close]): [string, string] => [open, close]) }),
    ...(autoClosing === undefined ? {} : { autoClosingPairs: autoClosing.map(({ open, close, notIn }) => ({ open, close, ...(notIn === undefined ? {} : { notIn: [...notIn] }) })) }),
    ...(word === undefined ? {} : { wordPattern: word }),
  };
}

/**
 * Registers the language of a definition with the engine, once for the window, and answers the name the engine knows it by. The first definition given with a name stands: a second is the same language, whatever it holds. A name that a definition may not
 * take is a fault of the caller, and says so.
 */
export function languageOf(definition: EditorLanguageDefinition): string {
  const { id } = definition;
  if (registered.has(id)) {
    return id;
  }

  if (!NAME.test(id) || Object.hasOwn(TAKEN, id)) {
    throw new Error(`"${id}" is not a name a language can take: use lower-case letters, digits and dashes, and not yaml, json or text.`);
  }

  // The scope the engine reads a token by holds no word of the language's name: the engine takes a scope that holds the word `string` or `comment` for a string or a comment, wherever the word stands in it.
  registrations += 1;
  const suffix = `ov${String(registrations)}`;
  const scopes = new Map<string, string>();
  const rules: SyntaxRule[] = [];
  for (const [token, role] of Object.entries(definition.tokens)) {
    if (isSyntaxRole(role)) {
      const scope = `${token}.${suffix}`;
      scopes.set(token, scope);
      rules.push({ token: scope, role });
    }
  }

  languages.register({ id });
  languages.setLanguageConfiguration(id, configurationOf(definition));
  languages.setTokensProvider(id, tokensProviderOf(definition.tokenizer, scopes));
  languages.registerCompletionItemProvider(id, providerOf(definition.triggers));
  languages.registerHoverProvider(id, hover);
  if (definition.signatureTriggers !== undefined) {
    languages.registerSignatureHelpProvider(id, signatureOf(definition.signatureTriggers));
  }

  addSyntax(rules);
  registered.add(id);
  return id;
}
