import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { CodeEditorProps, EditorCompletion, EditorLanguageDefinition } from './editorState';
import { createSource } from './runtime';

// The source surface over an editor that is a fake: what it does when the language of the text is one a caller defined. It registers the language before it asks for the model, gives the model the language's name, lets the language's provider ask the editor
// for its caller's completions, opens the list as a word is typed only for an editor whose caller offers some, and still runs the text with Command or Control and Enter.

type Lease = ReturnType<typeof fakeLease>;

const vendor = vi.hoisted(() => {
  const leases: unknown[] = [];
  const actions: Array<{
    readonly id: string;
    readonly keybindings: readonly number[];
    readonly precondition: string;
    readonly run: () => void;
  }> = [];
  const order: string[] = [];
  const widget = {
    updateOptions: vi.fn(),
    onDidCompositionStart: vi.fn(() => ({ dispose: vi.fn() })),
    onDidCompositionEnd: vi.fn(() => ({ dispose: vi.fn() })),
    onDidChangeCursorSelection: vi.fn(() => ({ dispose: vi.fn() })),
    addAction: vi.fn(
      (action: { id: string; keybindings: number[]; precondition: string; run: () => void }) => {
        actions.push(action);
        return { dispose: vi.fn() };
      },
    ),
    setModel: vi.fn(),
    layout: vi.fn(),
    trigger: vi.fn(),
    focus: vi.fn(),
    dispose: vi.fn(),
  };
  return {
    leases,
    actions,
    order,
    widget,
    languageOf: vi.fn(),
    attachSurface: vi.fn(),
    acquire: vi.fn(),
  };
});

vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  editor: {
    create: () => vendor.widget,
    setModelMarkers: vi.fn(),
    onDidChangeMarkers: () => ({ dispose: vi.fn() }),
    getModelMarkers: () => [],
  },
  KeyCode: { Escape: 9, Enter: 3 },
  KeyMod: { CtrlCmd: 2048 },
  MarkerSeverity: { Hint: 1, Info: 2, Warning: 4, Error: 8 },
}));
vi.mock('./platform', () => ({
  models: { acquire: vendor.acquire },
  initialFont: () => ({}),
  mountAppearance: () => () => undefined,
  sharedOptions: { quickSuggestions: false },
  waitForStyles: async () => undefined,
}));
vi.mock('./presentation', () => ({ createPresentation: vi.fn() }));
vi.mock('./languages', () => ({ languageOf: vendor.languageOf }));
vi.mock('./surfaces', () => ({ attachSurface: vendor.attachSurface }));

function fakeLease(text: string) {
  return {
    model: {
      uri: { toString: () => 'inmemory://ov-editor/1.words' },
      pushStackElement: vi.fn(),
      onDidChangeContent: () => ({ dispose: vi.fn() }),
    },
    muted: false,
    text: () => text,
    configure: vi.fn(() => true),
    sync: vi.fn(),
    release: vi.fn(),
  };
}

const WORDS: EditorLanguageDefinition = {
  id: 'words',
  tokenizer: { start: 0, tokenize: () => ({ tokens: [], end: 0 }) },
  tokens: {},
};
const props = (more: Partial<CodeEditorProps> = {}): CodeEditorProps => ({
  uri: 'statement',
  language: WORDS,
  value: 'MATCH (n:',
  accessibleLabel: 'Statement',
  ...more,
});

/** A surface over a fresh lease, made visible with `input`. */
function surface(input: CodeEditorProps, glyph?: Parameters<typeof createSource>[3]) {
  const lease = fakeLease(input.value);
  vendor.leases.push(lease);
  const container = document.createElement('div');
  const made = createSource(container, {}, vi.fn(), glyph);
  made.update(input, true);
  return { made, lease, container };
}

const options = () =>
  vendor.widget.updateOptions.mock.calls.flatMap((call: Array<{ quickSuggestions?: unknown }>) =>
    call[0]?.quickSuggestions === undefined ? [] : [call[0]],
  );

beforeEach(() => {
  vendor.leases.length = 0;
  vendor.actions.length = 0;
  vendor.order.length = 0;
  vi.clearAllMocks();
  vendor.languageOf.mockImplementation((definition: EditorLanguageDefinition) => {
    vendor.order.push('register');
    return definition.id;
  });
  vendor.acquire.mockImplementation(() => {
    vendor.order.push('acquire');
    return vendor.leases[vendor.leases.length - 1];
  });
  vendor.attachSurface.mockImplementation(() => vi.fn());
});

describe('the way out with the keyboard', () => {
  /** The keys that the engine gets, of those pressed inside the editor. */
  function pressedIn(widget: string, ...keys: ReadonlyArray<string | KeyboardEventInit>): string[] {
    const { made, container } = surface(props());
    container.innerHTML = `<div class="monaco-editor">${widget}<textarea></textarea></div>`;
    const inside = container.querySelector('textarea')!;
    const got: string[] = [];
    inside.addEventListener('keydown', (event) => {
      got.push(event.key);
      expect(event.defaultPrevented).toBe(false);
    });
    for (const key of keys) {
      inside.dispatchEvent(
        key === 'click'
          ? new Event('pointerdown', { bubbles: true })
          : new KeyboardEvent('keydown', {
              bubbles: true,
              cancelable: true,
              ...(typeof key === 'string' ? { key } : key),
            }),
      );
    }

    made.dispose();
    return got;
  }

  const pressed = (...keys: ReadonlyArray<string | KeyboardEventInit>) => pressedIn('', ...keys);

  it('is Escape and then Tab, forward and back: the browser gets that Tab, and not the engine', () => {
    expect(pressed('Escape', 'Tab')).toEqual(['Escape']);
    expect(
      pressed('Escape', { key: 'Shift', shiftKey: true }, { key: 'Tab', shiftKey: true }),
    ).toEqual(['Escape', 'Shift']);
  });

  it('is no Tab that anything else came before', () => {
    expect(pressed('Tab')).toEqual(['Tab']);
    expect(pressed('Escape', 'a', 'Tab')).toEqual(['Escape', 'a', 'Tab']);
    expect(pressed('Escape', 'click', 'Tab')).toEqual(['Escape', 'Tab']);
    expect(pressed('Escape', { key: 'Tab', ctrlKey: true })).toEqual(['Escape', 'Tab']);
    expect(pressed('Escape', 'Tab', 'Tab')).toEqual(['Escape', 'Tab']);
  });

  it('is not the Escape that closes a list or a search of this editor', () => {
    expect(pressedIn('<div class="suggest-widget visible"></div>', 'Escape', 'Tab')).toEqual([
      'Escape',
      'Tab',
    ]);
    expect(pressedIn('<div class="find-widget visible"></div>', 'Escape', 'Tab')).toEqual([
      'Escape',
      'Tab',
    ]);
  });

  it('is not barred by the search of another editor, which this Escape does not close', () => {
    const other = document.body.appendChild(document.createElement('div'));
    other.innerHTML = '<div class="monaco-editor"><div class="find-widget visible"></div></div>';
    expect(pressed('Escape', 'Tab')).toEqual(['Escape']);
    other.remove();
  });
});

describe('editor entry', () => {
  it('waits for explicit entry into an editable tab instead of taking focus on mount', () => {
    const node = document.createElement('div');
    node.tabIndex = -1;
    document.body.append(node);
    const input = props({ onChange: vi.fn() });
    vendor.leases.push(fakeLease(input.value));
    const made = createSource(node, {}, vi.fn());
    try {
      made.update(input, true);
      expect(vendor.widget.focus).not.toHaveBeenCalled();
      node.focus();
      expect(vendor.widget.focus).toHaveBeenCalledTimes(1);
    } finally {
      made.dispose();
      node.remove();
    }
  });

  it('hands pending and repeated entry to the editor, but never when the view is inactive', () => {
    const node = document.createElement('div');
    node.tabIndex = -1;
    document.body.append(node);
    node.focus();
    const input = props({ autoFocus: true });
    vendor.leases.push(fakeLease(input.value));
    const made = createSource(node, {}, vi.fn());
    try {
      made.update(input, true);
      expect(vendor.widget.focus).toHaveBeenCalledTimes(1);
      node.blur();
      node.focus();
      expect(vendor.widget.focus).toHaveBeenCalledTimes(2);
      made.update(input, false);
      node.blur();
      node.focus();
      expect(vendor.widget.focus).toHaveBeenCalledTimes(2);
    } finally {
      made.dispose();
      node.remove();
    }
  });
});

describe('the language of the text in the source editor', () => {
  it('is registered before the model is asked for, and the model is in the language by its name', () => {
    const { lease } = surface(props());

    expect(vendor.order).toEqual(['register', 'acquire']);
    expect(vendor.acquire).toHaveBeenCalledWith({}, 'source', 'statement', 'words', 'MATCH (n:');
    expect(lease.configure).toHaveBeenCalledWith('words', undefined);
  });

  it('is the kit’s own name for a language of the kit, which registers nothing', () => {
    const { lease } = surface(props({ language: 'yaml' }));

    expect(vendor.languageOf).not.toHaveBeenCalled();
    expect(vendor.acquire).toHaveBeenCalledWith({}, 'source', 'statement', 'yaml', 'MATCH (n:');
    expect(lease.configure).toHaveBeenCalledWith('yaml', undefined);
  });

  it('is configured again only when the language is another, by its name: the same definition given again, or one that has the same name, is the same language', () => {
    const { made, lease } = surface(props());
    made.update(props(), true);
    made.update(props({ language: { ...WORDS, tokens: { a: 'keyword' } } }), true);
    expect(lease.configure).toHaveBeenCalledTimes(1);

    made.update(props({ language: { ...WORDS, id: 'other' } }), true);
    expect(lease.configure).toHaveBeenCalledTimes(2);
    expect(lease.configure).toHaveBeenLastCalledWith('other', undefined);
    made.update(props({ language: 'text' }), true);
    expect(lease.configure).toHaveBeenLastCalledWith('text', undefined);
  });
});

describe('the completions of the source editor', () => {
  it('are asked of the caller’s latest function by the provider of the language, through the surface the editor gave for its model, which is let go with the document and with the editor', () => {
    const detach = vi.fn();
    vendor.attachSurface.mockImplementation(() => detach);
    const [first, second]: [EditorCompletion, EditorCompletion] = [() => [], () => []];
    const hover = () => ({ start: 0, end: 3, lines: ['one'] });
    const signature = () => ({ label: 'one(a)', parameters: ['a'], activeParameter: 0 });
    const { made, lease } = surface(props({ completion: first, hover }));

    expect(vendor.attachSurface).toHaveBeenCalledTimes(1);
    const [model, held] = vendor.attachSurface.mock.calls[0] as [
      unknown,
      Pick<CodeEditorProps, 'hover' | 'signature'> & {
        completion: () => EditorCompletion | undefined;
      },
    ];
    expect(model).toBe(lease.model);
    expect(held.completion()).toBe(first);
    expect(held.hover).toBe(hover);
    expect(held.signature).toBeUndefined();
    made.update(props({ completion: second, signature }), true);
    expect(held.completion()).toBe(second);
    expect(held.hover).toBeUndefined();
    expect(held.signature).toBe(signature);
    made.update(props({ completion: undefined }), true);
    expect(held.signature).toBeUndefined();
    expect(held.completion()).toBeUndefined();
    expect(vendor.attachSurface).toHaveBeenCalledTimes(1);

    const next = fakeLease('other');
    vendor.leases.push(next);
    made.update(props({ uri: 'other', value: 'other', completion: first }), true);
    expect(detach).toHaveBeenCalledTimes(1);
    expect(vendor.attachSurface).toHaveBeenCalledTimes(2);

    made.dispose();
    expect(detach).toHaveBeenCalledTimes(2);
  });

  it('give the surface the way to draw a glyph that the editor was given, and the draw that draws none when it was given none', () => {
    const glyph = vi.fn();
    surface(props(), glyph);
    expect((vendor.attachSurface.mock.calls[0] as [unknown, { glyph: unknown }])[1].glyph).toBe(
      glyph,
    );

    surface(props());
    expect(
      (
        vendor.attachSurface.mock.calls[1] as [
          unknown,
          { glyph: (ref: Record<string, unknown>) => unknown },
        ]
      )[1].glyph({}),
    ).toBeUndefined();
  });

  it('open the list as a word is typed, and take a row on Enter only when that changes the text, for an editor whose caller offers some; the kit’s own for one whose caller does not, and back again when it stops', () => {
    surface(props());
    expect(options()).toEqual([]);

    const { made } = surface(props({ completion: () => [] }));
    expect(options()).toEqual([
      {
        quickSuggestions: { other: 'on', comments: 'off', strings: 'off' },
        acceptSuggestionOnEnter: 'smart',
      },
    ]);

    made.update(props({ completion: () => [] }), true);
    expect(options()).toHaveLength(1);
    made.update(props(), true);
    expect(options()).toEqual([
      expect.objectContaining({ acceptSuggestionOnEnter: 'smart' }),
      { quickSuggestions: false, acceptSuggestionOnEnter: 'on' },
    ]);
  });

  it('marks no row where only what is chosen may be written, whoever offers it, and marks the first again after that', () => {
    const { made } = surface(props({ language: 'yaml', suggestions: 'chosen' }));
    expect(options()).toEqual([
      expect.objectContaining({
        suggest: { selectionMode: 'never' },
        quickSuggestions: { other: 'on', comments: 'off', strings: 'on' },
      }),
    ]);
    made.update(props({ completion: () => [], suggestions: 'chosen' }), true);
    expect(options()).toHaveLength(1);
    vendor.actions.find(({ id }) => id === 'ov-editor-suggest')?.run();
    expect(vendor.widget.trigger).toHaveBeenCalledWith(
      'ov-editor',
      'editor.action.triggerSuggest',
      { auto: true },
    );
    made.update(props({ completion: () => [], suggestions: 'first' }), true);
    expect(options()[1]).toMatchObject({
      suggest: { selectionMode: 'always' },
      acceptSuggestionOnEnter: 'smart',
    });
  });

  it.each([
    [
      'Macintosh',
      [
        'cursorDown',
        'cursorUp',
        'cursorPageDown',
        'cursorPageUp',
        'cursorBottom',
        'cursorTop',
        'scrollPageDown',
        'scrollPageUp',
        'cursorDown',
        'cursorUp',
      ],
    ],
    [
      'X11; Linux',
      [
        'cursorDown',
        'cursorUp',
        'cursorPageDown',
        'cursorPageUp',
        'scrollLineDown',
        'scrollLineUp',
        undefined,
        undefined,
      ],
    ],
  ])(
    'leaves the keys that mark a row to the caret until the list is shown, on %s',
    (system, moves) => {
      vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(system);
      vendor.actions.length = 0;
      const { container } = surface(props({ language: 'yaml', suggestions: 'chosen' }));
      const keys = vendor.actions.filter(({ id }) => id.startsWith('ov-editor-list-'));
      const pressed = () =>
        keys.map(({ run }) => {
          vendor.widget.trigger.mockClear();
          run();
          return (vendor.widget.trigger.mock.calls as unknown[][])[0]?.[1];
        });

      expect(
        keys.every(({ precondition }) =>
          precondition.includes('!suggestWidgetHasFocusedSuggestion'),
        ),
      ).toBe(true);
      const list = container.appendChild(document.createElement('div'));
      list.className = 'suggest-widget';
      expect(pressed()).toEqual(moves);
      list.classList.add('visible');
      expect(pressed()).toEqual(
        [
          'selectNextSuggestion',
          'selectPrevSuggestion',
          'selectNextPageSuggestion',
          'selectPrevPageSuggestion',
          'selectNextSuggestion',
          'selectPrevSuggestion',
          'selectNextPageSuggestion',
          'selectPrevPageSuggestion',
          'selectNextSuggestion',
          'selectPrevSuggestion',
        ].slice(0, moves.length),
      );
      vi.restoreAllMocks();
    },
  );
});

describe('the command that runs, in the source editor, for text in a language the caller defined', () => {
  it('is still bound to Command or Control and Enter, calls the caller’s function, and does not wait for the list of completions to close', () => {
    const onRun = vi.fn();
    surface(props({ onRun, completion: () => [] }));
    const action = vendor.actions.find((added) => added.id === 'ov-editor-run');

    expect(action?.keybindings).toEqual([2048 | 3]);
    expect(action?.precondition).toBe('editorTextFocus && !isComposing');
    action?.run();
    expect(onRun).toHaveBeenCalledTimes(1);
  });
});

export type { Lease };
