import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { EditorCompletionItem, EditorLanguageDefinition } from './editorState';

// What the editor does with a language a caller defines, over an engine that is a fake: it registers the language once, gives the engine a tokenizer that cannot break it, colours the tokens by the roles of the theme, and offers the completions of the
// editor that holds the model.

const vendor = vi.hoisted(() => ({
  register: vi.fn(),
  setLanguageConfiguration: vi.fn(),
  setTokensProvider: vi.fn(),
  registerCompletionItemProvider: vi.fn(),
  registerHoverProvider: vi.fn<(language: string, provider: { provideHover: Ask }) => void>(),
  registerSignatureHelpProvider:
    vi.fn<
      (
        language: string,
        provider: { signatureHelpTriggerCharacters: readonly string[]; provideSignatureHelp: Ask },
      ) => void
    >(),
  addSyntax: vi.fn(),
  drawGlyphOf: vi.fn(),
}));

vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  languages: {
    register: vendor.register,
    setLanguageConfiguration: vendor.setLanguageConfiguration,
    setTokensProvider: vendor.setTokensProvider,
    registerCompletionItemProvider: vendor.registerCompletionItemProvider,
    registerHoverProvider: vendor.registerHoverProvider,
    registerSignatureHelpProvider: vendor.registerSignatureHelpProvider,
    CompletionItemKind: {
      Keyword: 17,
      Function: 1,
      Method: 0,
      Class: 5,
      TypeParameter: 24,
      Property: 9,
      Field: 3,
      Variable: 4,
      Constant: 14,
      Snippet: 27,
    },
    CompletionItemInsertTextRule: { InsertAsSnippet: 4 },
    CompletionTriggerKind: { Invoke: 0, TriggerCharacter: 1 },
  },
}));
vi.mock('./platform', () => ({ addSyntax: vendor.addSyntax }));
vi.mock('./suggestGlyphs', () => ({ drawGlyphOf: vendor.drawGlyphOf }));

type Line = {
  readonly tokens: ReadonlyArray<{
    readonly start: number;
    readonly end: number;
    readonly token: string;
  }>;
  readonly end: string;
};

/** A language that reads `a` as `word` and `/*` as the start of a comment that stays open until a line holds `*​/`. */
const WORDS: EditorLanguageDefinition = {
  id: 'words',
  tokenizer: {
    start: 'plain',
    tokenize(line: string, state: string): Line {
      return {
        tokens: [...line.matchAll(/a+/gu)].map((found) => ({
          start: found.index,
          end: found.index + found[0].length,
          token: 'word',
        })),
        end: state,
      };
    },
    same(a: string, b: string) {
      return a === b;
    },
  },
  tokens: { word: 'keyword', quoted: 'string', note: 'comment' },
  comments: { line: '//', block: ['/*', '*/'] },
  brackets: [['(', ')']],
  autoClosing: [{ open: '`', close: '`', notIn: ['string'] }],
  triggers: ['.', ':'],
};

type Suggestion = {
  readonly label?: unknown;
  readonly sortText?: string;
  readonly kind?: number;
  readonly insertText?: string;
};
type Provider = {
  readonly triggerCharacters?: readonly string[];
  readonly provideCompletionItems: (
    model: unknown,
    position: { lineNumber: number; column: number },
    context: { triggerKind: number; triggerCharacter?: string },
    token: { isCancellationRequested: boolean },
  ) => Promise<{ suggestions: Suggestion[] }>;
};
type Tokens = {
  readonly getInitialState: () => { equals(other: unknown): boolean };
  readonly tokenize: (
    line: string,
    state: unknown,
  ) => {
    tokens: Array<{ startIndex: number; scopes: string }>;
    endState: { equals(other: unknown): boolean };
  };
};

type FakeModel = {
  readonly uri: { readonly toString: () => string };
  readonly getValue: () => string;
  readonly isDisposed: () => boolean;
  readonly getOffsetAt: (position: { lineNumber: number; column: number }) => number;
  readonly getPositionAt: (offset: number) => { lineNumber: number; column: number };
};

/** A model of `text`, as the engine counts it: lines and columns from one, an offset in UTF-16 units, line breaks one unit. */
function modelOf(text: string, uri = 'inmemory://ov-editor/1.words'): FakeModel {
  const starts = [0];
  for (const [index, char] of [...text].entries()) {
    if (char === '\n') {
      starts.push(index + 1);
    }
  }

  return {
    uri: { toString: () => uri },
    getValue: () => text,
    isDisposed: () => false,
    getOffsetAt: (position: { lineNumber: number; column: number }) =>
      (starts[position.lineNumber - 1] ?? 0) + position.column - 1,
    getPositionAt: (offset: number) => {
      const line = starts.findLastIndex((start) => start <= offset);
      return { lineNumber: line + 1, column: offset - (starts[line] ?? 0) + 1 };
    },
  };
}

const at = (offset: number, text: string) => modelOf(text).getPositionAt(offset);
type Ask = (model: FakeModel, position: ReturnType<typeof at>) => unknown;
const item = (more: Partial<EditorCompletionItem> = {}): EditorCompletionItem => ({
  label: 'Widgets',
  kind: 'class',
  insert: '`widgets`',
  start: 0,
  end: 0,
  ...more,
});

/** The module as it is before anything is registered: what it registers is the window's, for as long as the module lives, so each test asks for a module of its own. A static import cannot do that. */
async function fresh() {
  vi.resetModules();
  return { ...(await import('./languages')), ...(await import('./surfaces')) };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('registering a language', () => {
  it('registers it once for the window, with the facts the editor needs to edit it, and answers the name the engine knows it by', async () => {
    const { languageOf } = await fresh();

    expect(languageOf(WORDS)).toBe('words');
    expect(languageOf({ ...WORDS, comments: undefined })).toBe('words');

    expect(vendor.register).toHaveBeenCalledTimes(1);
    expect(vendor.register).toHaveBeenCalledWith({ id: 'words' });
    expect(vendor.setLanguageConfiguration).toHaveBeenCalledWith('words', {
      comments: { lineComment: '//', blockComment: ['/*', '*/'] },
      brackets: [['(', ')']],
      autoClosingPairs: [{ open: '`', close: '`', notIn: ['string'] }],
    });
    expect(vendor.setTokensProvider).toHaveBeenCalledTimes(1);
    const provider = vendor.registerCompletionItemProvider.mock.calls.at(-1)?.[1] as Provider;
    expect(vendor.registerCompletionItemProvider).toHaveBeenCalledTimes(1);
    expect(provider.triggerCharacters).toEqual(['.', ':']);
  });

  it('asks the engine for no more than the definition says: the engine’s defaults say the rest', async () => {
    const { languageOf } = await fresh();
    languageOf({ id: 'bare', tokenizer: WORDS.tokenizer, tokens: {} });

    expect(vendor.setLanguageConfiguration).toHaveBeenCalledWith('bare', {});
    const provider = vendor.registerCompletionItemProvider.mock.calls.at(-1)?.[1] as Provider;
    expect(provider.triggerCharacters).toBeUndefined();
  });

  it.each(['Words', 'has space', '1words', 'yaml', 'json', 'text', 'plaintext', ''])(
    'refuses the name %j: it is a fault of the caller, and the engine is left as it was',
    async (id) => {
      const { languageOf } = await fresh();

      expect(() => languageOf({ ...WORDS, id })).toThrow(/is not a name a language can take/u);
      expect(vendor.register).not.toHaveBeenCalled();
    },
  );

  it('colours the tokens by roles of the theme, under scopes that hold no word of the language’s name, and leaves out a role the theme does not have', async () => {
    const { languageOf } = await fresh();
    // The engine takes a scope that holds the word `string` or `comment` for a string or a comment wherever the word stands, so a language called `string-things` must not make its tokens strings.
    languageOf({
      ...WORDS,
      id: 'string-things',
      tokens: { word: 'keyword', quoted: 'string', note: 'comment', odd: 'sparkle' as never },
    });

    expect(vendor.addSyntax).toHaveBeenCalledWith([
      { token: 'word.ov1', role: 'keyword' },
      { token: 'quoted.ov1', role: 'string' },
      { token: 'note.ov1', role: 'comment' },
    ]);
    const scopes = (vendor.addSyntax.mock.calls[0]?.[0] as ReadonlyArray<{ token: string }>)
      .map((rule) => rule.token)
      .join(' ');
    expect(scopes).not.toMatch(/string-things/u);
  });

  it('gives each language scopes of its own', async () => {
    const { languageOf } = await fresh();
    languageOf(WORDS);
    languageOf({ ...WORDS, id: 'others' });

    expect(
      vendor.addSyntax.mock.calls.map(
        (call) => (call[0] as ReadonlyArray<{ token: string }>)[0]?.token,
      ),
    ).toEqual(['word.ov1', 'word.ov2']);
  });
});

describe('the tokens the engine is given', () => {
  async function tokenizer(definition: EditorLanguageDefinition = WORDS): Promise<Tokens> {
    const { languageOf } = await fresh();
    languageOf(definition);
    return vendor.setTokensProvider.mock.calls.at(-1)?.[1] as Tokens;
  }

  it('start at the first unit and follow one another, with plain text in the gaps and past the last token', async () => {
    const tokens = await tokenizer();
    const state = tokens.getInitialState();

    expect(tokens.tokenize('b aa c a', state).tokens).toEqual([
      { startIndex: 0, scopes: '' },
      { startIndex: 2, scopes: 'word.ov1' },
      { startIndex: 4, scopes: '' },
      { startIndex: 7, scopes: 'word.ov1' },
    ]);
    expect(tokens.tokenize('aa b', state).tokens).toEqual([
      { startIndex: 0, scopes: 'word.ov1' },
      { startIndex: 2, scopes: '' },
    ]);
  });

  it('are plain text for a line that has none, and for a token the definition gives no colour', async () => {
    const tokens = await tokenizer({ ...WORDS, tokens: {} });

    expect(tokens.tokenize('', tokens.getInitialState()).tokens).toEqual([
      { startIndex: 0, scopes: '' },
    ]);
    expect(tokens.tokenize('a', tokens.getInitialState()).tokens).toEqual([
      { startIndex: 0, scopes: '' },
    ]);
  });

  it('are cut to what is left when a tokenizer lists them out of order, overlapping or past the end of the line', async () => {
    const tokens = await tokenizer({
      ...WORDS,
      tokenizer: {
        start: 0,
        tokenize: () => ({
          tokens: [
            { start: 2, end: 4, token: 'word' },
            { start: 1, end: 3, token: 'word' },
            { start: 3, end: 3, token: 'word' },
            { start: 4, end: 99, token: 'word' },
          ],
          end: 0,
        }),
      },
    });

    expect(tokens.tokenize('abcdefg', tokens.getInitialState()).tokens).toEqual([
      { startIndex: 0, scopes: '' },
      { startIndex: 2, scopes: 'word.ov1' },
      { startIndex: 4, scopes: 'word.ov1' },
    ]);
  });

  it('hold what a line leaves to the next, and say two states are equal when the tokenizer says they mean the same', async () => {
    const tokens = await tokenizer({
      ...WORDS,
      tokenizer: {
        start: { open: false },
        tokenize: (_line: string, state: { open: boolean }) => ({
          tokens: [],
          end: { open: !state.open },
        }),
        same: (a: { open: boolean }, b: { open: boolean }) => a.open === b.open,
      },
    });
    const first = tokens.getInitialState();
    const second = tokens.tokenize('x', first).endState;
    const third = tokens.tokenize('x', second).endState;

    expect(first.equals(second)).toBe(false);
    expect(first.equals(third)).toBe(true);
    expect(first.equals({ not: 'a state of this language' })).toBe(false);
  });

  it('are the same state when the tokenizer has no `same` and gives the same value', async () => {
    const tokens = await tokenizer({
      ...WORDS,
      tokenizer: { start: 'plain', tokenize: () => ({ tokens: [], end: 'plain' }) },
    });

    expect(
      tokens.getInitialState().equals(tokens.tokenize('x', tokens.getInitialState()).endState),
    ).toBe(true);
  });
});

describe('help in two editors with the same language', () => {
  it('uses the model under the pointer or caret, and drops each editor’s answers on detach', async () => {
    const { languageOf, attachSurface } = await fresh();
    languageOf({ ...WORDS, signatureTriggers: ['(', ','] });
    languageOf(WORDS);
    expect(vendor.registerHoverProvider).toHaveBeenCalledTimes(1);
    expect(vendor.registerSignatureHelpProvider).toHaveBeenCalledTimes(1);

    const hover = vendor.registerHoverProvider.mock.calls[0]?.[1].provideHover;
    const signature = vendor.registerSignatureHelpProvider.mock.calls[0]?.[1];
    if (hover === undefined || signature === undefined) {
      throw new Error('No help providers');
    }

    expect(signature.signatureHelpTriggerCharacters).toEqual(['(', ',']);

    const text = 'here\npair(x,';
    const first = modelOf(text);
    const other = modelOf(text, 'inmemory://ov-editor/2.words');
    const caret = at(text.length, text);
    const pointer = at(7, text);
    const bare = { completion: () => undefined, glyph: () => undefined };
    const dropFirst = attachSurface(first as never, {
      ...bare,
      hover: ({ offset }) => ({
        start: offset - 2,
        end: offset + 2,
        lines: ['pair', 'x\n![y](a)'],
      }),
    });
    const dropOther = attachSurface(other as never, {
      ...bare,
      signature: (request) =>
        request.offset === text.length
          ? {
              label: 'pair(one, two)',
              parameters: ['one', 'two'],
              activeParameter: 1,
              detail: 'One pair',
            }
          : undefined,
    });
    expect(hover(first, pointer)).toEqual({
      range: { startLineNumber: 2, startColumn: 1, endLineNumber: 2, endColumn: 5 },
      contents: [{ value: '    pair\n    x ![y](a)' }],
    });
    expect(hover(other, pointer)).toBeUndefined();
    expect(signature.provideSignatureHelp(first, caret)).toBeUndefined();
    // Another workspace can reuse the same URI without owning this model.
    expect(hover(modelOf(text), pointer)).toBeUndefined();
    // An editor in the same workspace can lease this model and close first.
    const closeLaterEditor = attachSurface(first as never, {
      ...bare,
      hover: () => ({ start: 0, end: 4, lines: ['later'] }),
    });
    expect(hover(first, pointer)).toMatchObject({ contents: [{ value: '    later' }] });
    closeLaterEditor();
    expect(hover(first, pointer)).toMatchObject({
      contents: [{ value: '    pair\n    x ![y](a)' }],
    });
    dropFirst();
    expect(hover(first, pointer)).toBeUndefined();
    expect(signature.provideSignatureHelp(other, caret)).toMatchObject({
      value: {
        activeParameter: 1,
        activeSignature: 0,
        signatures: [
          {
            label: 'pair(one, two)',
            documentation: 'One pair',
            parameters: [{ label: 'one' }, { label: 'two' }],
          },
        ],
      },
    });
    dropOther();
    expect(signature.provideSignatureHelp(other, caret)).toBeUndefined();
  });
});

describe('the completions of an editor', () => {
  const NOT_CANCELLED = { isCancellationRequested: false };
  const INVOKE = { triggerKind: 0 };

  async function provider() {
    const languages = await fresh();
    languages.languageOf(WORDS);
    return {
      ...languages,
      provide: vendor.registerCompletionItemProvider.mock.calls.at(-1)?.[1] as Provider,
    };
  }

  it('are what the caller of the editor that holds the model offers, at the caret, as the text stands', async () => {
    const { attachSurface, provide } = await provider();
    const complete = vi.fn(() => []);
    const model = modelOf('MATCH (n:');
    attachSurface(model as never, { completion: () => complete, glyph: () => undefined });

    await provide.provideCompletionItems(
      model,
      at(9, 'MATCH (n:'),
      { triggerKind: 1, triggerCharacter: ':' },
      NOT_CANCELLED,
    );
    await provide.provideCompletionItems(model, at(5, 'MATCH (n:'), INVOKE, NOT_CANCELLED);

    expect(complete.mock.calls).toEqual([
      [{ text: 'MATCH (n:', offset: 9, trigger: ':' }],
      [{ text: 'MATCH (n:', offset: 5 }],
    ]);
  });

  it('are none while no editor holds the model, the editor’s caller offers none, or the editor has let go of it', async () => {
    const { attachSurface, provide } = await provider();
    const model = modelOf('x');
    const position = at(1, 'x');

    expect(
      (await provide.provideCompletionItems(model, position, INVOKE, NOT_CANCELLED)).suggestions,
    ).toEqual([]);
    const detach = attachSurface(model as never, {
      completion: () => undefined,
      glyph: () => undefined,
    });
    expect(
      (await provide.provideCompletionItems(model, position, INVOKE, NOT_CANCELLED)).suggestions,
    ).toEqual([]);
    detach();

    const complete = vi.fn(() => [item()]);
    const other = attachSurface(model as never, {
      completion: () => complete,
      glyph: () => undefined,
    });
    expect(
      (await provide.provideCompletionItems(model, position, INVOKE, NOT_CANCELLED)).suggestions,
    ).toHaveLength(1);
    other();
    expect(
      (await provide.provideCompletionItems(model, position, INVOKE, NOT_CANCELLED)).suggestions,
    ).toEqual([]);
  });

  it('keep two editors’ models apart, and a surface that has been replaced is not taken away by the one it replaced', async () => {
    const { attachSurface, provide } = await provider();
    const one = modelOf('x', 'inmemory://ov-editor/1.words');
    const two = modelOf('x', 'inmemory://ov-editor/2.words');
    const first = { completion: () => () => [item({ label: 'one' })], glyph: () => undefined };
    const second = { completion: () => () => [item({ label: 'two' })], glyph: () => undefined };
    const detachFirst = attachSurface(one as never, first);
    attachSurface(two as never, second);
    attachSurface(one as never, second);
    detachFirst();

    const labels = async (model: FakeModel) =>
      (
        await provide.provideCompletionItems(model, at(1, 'x'), INVOKE, NOT_CANCELLED)
      ).suggestions.map((suggestion) => suggestion.label);
    expect(await labels(one)).toEqual(['two']);
    expect(await labels(two)).toEqual(['two']);
  });

  it('wait for a caller that answers with a promise, and are none when the request was cancelled meanwhile', async () => {
    const { attachSurface, provide } = await provider();
    const model = modelOf('x');
    attachSurface(model as never, {
      completion: () => async () => Promise.resolve([item()]),
      glyph: () => undefined,
    });

    expect(
      (await provide.provideCompletionItems(model, at(1, 'x'), INVOKE, NOT_CANCELLED)).suggestions,
    ).toHaveLength(1);
    expect(
      (
        await provide.provideCompletionItems(model, at(1, 'x'), INVOKE, {
          isCancellationRequested: true,
        })
      ).suggestions,
    ).toEqual([]);
  });

  describe('as rows', () => {
    async function rows(text: string, caret: number, items: readonly EditorCompletionItem[]) {
      const { attachSurface, provide } = await provider();
      const model = modelOf(text);
      attachSurface(model as never, { completion: () => () => items, glyph: () => undefined });
      return (await provide.provideCompletionItems(model, at(caret, text), INVOKE, NOT_CANCELLED))
        .suggestions;
    }

    it('insert up to the caret and replace to the end of the word the caller says, from where the word begins', async () => {
      const [row] = await rows('MATCH (n:wid', 12, [
        item({ start: 9, end: 12, insert: '`widgets`' }),
      ]);

      expect(row).toMatchObject({
        insertText: '`widgets`',
        range: {
          insert: { startLineNumber: 1, startColumn: 10, endLineNumber: 1, endColumn: 13 },
          replace: { startLineNumber: 1, startColumn: 10, endLineNumber: 1, endColumn: 13 },
        },
      });
      const [middle] = await rows('MATCH (n:widgets)', 12, [item({ start: 9, end: 16 })]);
      expect(middle).toMatchObject({
        range: {
          insert: { startColumn: 10, endColumn: 13 },
          replace: { startColumn: 10, endColumn: 17 },
        },
      });
    });

    it('are cut to the caret’s line and around the caret, as the engine requires, whatever the caller says', async () => {
      const text = 'MATCH (n:\nRETURN n';
      const [other] = await rows(text, 9, [item({ start: 0, end: 15 })]);
      expect(other).toMatchObject({
        range: {
          insert: { startLineNumber: 1, startColumn: 1, endColumn: 10 },
          replace: { startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 10 },
        },
      });

      const [after] = await rows('abc', 1, [item({ start: 2, end: 3 })]);
      expect(after).toMatchObject({
        range: {
          insert: { startColumn: 2, endColumn: 2 },
          replace: { startColumn: 2, endColumn: 4 },
        },
      });
    });

    it('show the label, the detail beside it, and the description at the end, and keep the order the caller gave among rows the typing scores alike', async () => {
      const found = await rows('', 0, [
        item({ label: 'Widgets', detail: 'acme:/widgets', description: '12' }),
        item({ label: 'Gadgets' }),
        item({ label: 'Sprockets', description: '3' }),
      ]);

      expect(found.map((row) => row.label)).toEqual([
        { label: 'Widgets', detail: ' acme:/widgets', description: '12' },
        'Gadgets',
        { label: 'Sprockets', description: '3' },
      ]);
      expect(found.map((row) => row.sortText)).toEqual(['000000', '000001', '000002']);
      expect([...found.map((row) => row.sortText)].sort()).toEqual(
        found.map((row) => row.sortText),
      );
    });

    it('carry the kind’s icon, what the typing is matched against, and whether the text is a snippet', async () => {
      const [keyword, snippet] = await rows('', 0, [
        item({ kind: 'keyword', filter: 'Widgets acme:/widgets' }),
        item({ kind: 'snippet', snippet: true, insert: 'LIMIT ${1:25}' }),
      ]);

      expect(keyword).toMatchObject({ kind: 17, filterText: 'Widgets acme:/widgets' });
      expect(keyword).not.toHaveProperty('insertTextRules');
      expect(snippet).toMatchObject({ kind: 27, insertText: 'LIMIT ${1:25}', insertTextRules: 4 });
      expect(snippet).not.toHaveProperty('filterText');
    });

    it('ask the list to open again after a row that is followed by a name has been taken, and for no other', async () => {
      const [again, once] = await rows('', 0, [
        item({ kind: 'keyword', insert: 'CALL ', retrigger: true }),
        item({ kind: 'keyword' }),
      ]);

      expect(again).toMatchObject({ command: { id: 'editor.action.triggerSuggest' } });
      expect(once).not.toHaveProperty('command');
    });

    it('give a row that has a glyph a way to draw it, the one the editor gives, and no other', async () => {
      const glyph = vi.fn(() => document.createElement('span'));
      const { attachSurface, provide } = await provider();
      const model = modelOf('');
      attachSurface(model as never, {
        completion: () => () => [
          item({ glyph: { type: 'type:acme/widgets', fallback: 'box' } }),
          item(),
        ],
        glyph,
      });
      const { suggestions } = await provide.provideCompletionItems(
        model,
        at(0, ''),
        INVOKE,
        NOT_CANCELLED,
      );

      expect(vendor.drawGlyphOf).toHaveBeenCalledTimes(1);
      expect(vendor.drawGlyphOf.mock.calls[0]?.[0]).toBe(suggestions[0]);
      const draw = vendor.drawGlyphOf.mock.calls[0]?.[1] as () => unknown;
      expect(draw()).toBeInstanceOf(HTMLSpanElement);
      expect(glyph).toHaveBeenCalledWith({ type: 'type:acme/widgets', fallback: 'box' });
    });
  });
});
