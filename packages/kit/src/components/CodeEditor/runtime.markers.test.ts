import { beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import type { CodeEditorMarker, CodeEditorProps } from './editorState';

// The source surface over an editor that is a fake: what it does with the markers a caller supplies, with the command that runs, with the place a caller asks it to select, and with whether long lines wrap.

type Lease = ReturnType<typeof fakeLease>;

const vendor = vi.hoisted(() => {
  const leases: unknown[] = [];
  const actions: Array<{
    readonly id: string;
    readonly keybindings: readonly number[];
    readonly precondition: string;
    readonly run: () => void;
    readonly dispose: ReturnType<typeof vi.fn>;
  }> = [];
  const widget = {
    updateOptions: vi.fn(),
    onDidCompositionStart: vi.fn(() => ({ dispose: vi.fn() })),
    onDidCompositionEnd: vi.fn(() => ({ dispose: vi.fn() })),
    onDidChangeCursorSelection: vi.fn((_listener: () => void) => ({ dispose: vi.fn() })),
    getSelection: vi.fn(
      (): {
        getStartPosition: () => { lineNumber: number; column: number };
        getEndPosition: () => { lineNumber: number; column: number };
      } | null => null,
    ),
    addAction: vi.fn(
      (action: { id: string; keybindings: number[]; precondition: string; run: () => void }) => {
        const added = { ...action, dispose: vi.fn() };
        actions.push(added);
        return added;
      },
    ),
    setModel: vi.fn(),
    layout: vi.fn(),
    focus: vi.fn(),
    setSelection: vi.fn(),
    revealRangeInCenterIfOutsideViewport: vi.fn(),
    getScrollTop: vi.fn(() => 0),
    getSelections: vi.fn(() => null),
    dispose: vi.fn(),
  };
  return { leases, actions, widget, setModelMarkers: vi.fn() };
});

vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  editor: {
    create: () => vendor.widget,
    setModelMarkers: vendor.setModelMarkers,
    onDidChangeMarkers: () => ({ dispose: vi.fn() }),
    getModelMarkers: () => [],
  },
  KeyCode: { Escape: 9, Enter: 3 },
  KeyMod: { CtrlCmd: 2048 },
  MarkerSeverity: { Hint: 1, Info: 2, Warning: 4, Error: 8 },
}));
vi.mock('./platform', () => ({
  models: { acquire: () => vendor.leases[vendor.leases.length - 1] },
  initialFont: () => ({}),
  mountAppearance: () => () => undefined,
  sharedOptions: {},
  waitForStyles: async () => undefined,
}));
vi.mock('./presentation', () => ({ createPresentation: vi.fn() }));

function fakeLease(text: string) {
  // What the model says of a change: whether it is its own Undo or Redo. Typing and a paste are neither.
  const watch: {
    change?: (event?: { readonly isUndoing: boolean; readonly isRedoing: boolean }) => void;
  } = {};
  return {
    model: {
      uri: { toString: () => 'inmemory://ov-editor/1.text' },
      pushStackElement: vi.fn(),
      getValueLength: () => text.length,
      // The line and the column of an offset, one-based, as the editor's model says them.
      getPositionAt: (offset: number) => {
        const lines = text.slice(0, offset).split('\n');
        return { lineNumber: lines.length, column: (lines.at(-1)?.length ?? 0) + 1 };
      },
      // The offset of a one-based line and column, as the editor's model says it.
      getOffsetAt: (position: { lineNumber: number; column: number }) =>
        text
          .split('\n')
          .slice(0, position.lineNumber - 1)
          .reduce((offset, line) => offset + line.length + 1, 0) +
        position.column -
        1,
      onDidChangeContent: (
        listener: (event: { readonly isUndoing: boolean; readonly isRedoing: boolean }) => void,
      ) => {
        watch.change = (event = { isUndoing: false, isRedoing: false }) => {
          listener(event);
        };

        return { dispose: vi.fn() };
      },
    },
    muted: false,
    text: () => text,
    configure: vi.fn(() => true),
    sync: vi.fn(),
    release: vi.fn(),
    watch,
  };
}

const { createSource } = await import('./runtime');

const ERROR: CodeEditorMarker = {
  startLineNumber: 1,
  startColumn: 8,
  severity: 'error',
  message: 'Unexpected character.',
};
const props = (more: Partial<CodeEditorProps> = {}): CodeEditorProps => ({
  uri: 'statement',
  language: 'text',
  value: 'MATCH (¤',
  accessibleLabel: 'Statement',
  ...more,
});

/** A surface over a fresh lease, made visible with `input`. */
function surface(input: CodeEditorProps) {
  const lease = fakeLease(input.value);
  vendor.leases.push(lease);
  const controls = vi.fn();
  const made = createSource(document.createElement('div'), {}, controls);
  made.update(input, true);
  return { made, lease, controls };
}

beforeEach(() => {
  vendor.leases.length = 0;
  vendor.actions.length = 0;
  vi.clearAllMocks();
});

describe('the markers of a caller in the source editor', () => {
  it('draws them in the model with the validation decorations on, and again only when the caller passes others', () => {
    const markers = [ERROR];
    const { made, lease } = surface(props({ markers }));
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(1);
    expect(vendor.setModelMarkers).toHaveBeenLastCalledWith(lease.model, 'ov-caller-markers', [
      expect.objectContaining({
        startLineNumber: 1,
        startColumn: 8,
        endColumn: 9,
        severity: 8,
        message: 'Unexpected character.',
      }),
    ]);
    expect(vendor.widget.updateOptions).toHaveBeenCalledWith(
      expect.objectContaining({ renderValidationDecorations: 'on' }),
    );

    made.update(props({ markers }), true);
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(1);
    made.update(props({ markers: [ERROR, { ...ERROR, startColumn: 9 }] }), true);
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(2);
  });

  it('draws none, and no decorations, when the caller gives none', () => {
    surface(props());

    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(0);
    expect(vendor.widget.updateOptions).toHaveBeenCalledWith(
      expect.objectContaining({ renderValidationDecorations: 'off' }),
    );
  });

  it('clears them at the first edit of a person, which also reaches the caller, and does not draw them again for the same array; a change the caller made leaves them', () => {
    const onChange = vi.fn();
    const markers = [ERROR];
    const { made, lease } = surface(props({ markers, onChange }));
    vendor.setModelMarkers.mockClear();

    lease.muted = true;
    lease.watch.change?.();
    expect(vendor.setModelMarkers).not.toHaveBeenCalled();

    lease.muted = false;
    lease.watch.change?.();
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(1);
    expect(vendor.setModelMarkers).toHaveBeenLastCalledWith(lease.model, 'ov-caller-markers', []);
    expect(onChange).toHaveBeenCalledWith('MATCH (¤', { history: false });

    // The caller passes the same markers again, as the text of the person is the caller's: they are not drawn on text they no longer describe.
    made.update(props({ markers, onChange, value: 'MATCH (x' }), true);
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(1);
    // Others, for the new text, are.
    made.update(
      props({ markers: [{ ...ERROR, message: 'Another.' }], onChange, value: 'MATCH (x' }),
      true,
    );
    expect(vendor.setModelMarkers).toHaveBeenCalledTimes(2);
  });

  it('draws them in the model of another document when the document changes, after taking them out of the first', () => {
    const { made, lease } = surface(props({ markers: [ERROR] }));
    const next = fakeLease('other');
    vendor.leases.push(next);
    made.update(props({ uri: 'other', value: 'other', markers: [ERROR] }), true);

    expect(vendor.setModelMarkers).toHaveBeenCalledWith(lease.model, 'ov-caller-markers', []);
    expect(vendor.setModelMarkers).toHaveBeenLastCalledWith(next.model, 'ov-caller-markers', [
      expect.objectContaining({ message: 'Unexpected character.' }),
    ]);
  });
});

describe('a text from outside where the caller restarts undo, in the source editor', () => {
  it('is written without a step to undo, and as a step where the caller holds an edit', () => {
    const onChange = vi.fn();
    const { made, lease } = surface(props({ onChange }));

    made.update(props({ onChange, value: 'stored', undoRestarts: true }), true);
    expect(lease.sync).toHaveBeenLastCalledWith('stored', false);
    made.update(props({ onChange, value: 'other', undoRestarts: false }), true);
    expect(lease.sync).toHaveBeenLastCalledWith('other', true);
  });
});

describe('what the source editor tells the caller of a change', () => {
  it('says that typing and a paste are not history, that Undo and Redo are, and nothing of a text that arrived', () => {
    const onChange = vi.fn();
    const { lease } = surface(props({ onChange }));

    lease.watch.change?.();
    lease.watch.change?.();
    lease.watch.change?.({ isUndoing: true, isRedoing: false });
    lease.watch.change?.({ isUndoing: false, isRedoing: true });
    lease.muted = true;
    lease.watch.change?.();

    expect(onChange.mock.calls).toEqual(
      [false, false, true, true].map((history) => ['MATCH (¤', { history }]),
    );
  });
});

describe('a text that changes outside while the person composes, in the source editor', () => {
  const compose = () => {
    (vendor.widget.onDidCompositionStart.mock.calls[0] as unknown as [() => void])[0]();
  };

  const commit = () => {
    (vendor.widget.onDidCompositionEnd.mock.calls[0] as unknown as [() => void])[0]();
  };

  it('waits for the composition to end before it is applied', () => {
    const onChange = vi.fn();
    const { made, lease } = surface(props({ onChange }));
    lease.sync.mockClear();

    compose();
    made.update(props({ onChange, value: 'outside' }), true);
    expect(lease.sync).not.toHaveBeenCalled();
    commit();

    expect(lease.sync).toHaveBeenCalledWith('outside', true);
  });

  it('gives way to what the person composes after it arrived, which the caller has been told', () => {
    const onChange = vi.fn();
    const { made, lease } = surface(props({ onChange }));
    lease.sync.mockClear();

    compose();
    made.update(props({ onChange, value: 'outside' }), true);
    lease.watch.change?.();
    commit();

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(lease.sync).not.toHaveBeenCalled();
  });
});

describe('the command that runs, in the source editor', () => {
  it('is bound to Command or Control and Enter when the caller has something to run, calls it, and is taken away when the caller has not', () => {
    const onRun = vi.fn();
    const { made } = surface(props({ onRun }));
    const action = vendor.actions.find((added) => added.id === 'ov-editor-run');

    expect(action?.keybindings).toEqual([2048 | 3]);
    expect(action?.precondition).toBe('editorTextFocus && !isComposing');
    action?.run();
    expect(onRun).toHaveBeenCalledTimes(1);

    made.update(props(), true);
    expect(action?.dispose).toHaveBeenCalledTimes(1);
  });

  it('asks the caller’s latest function, and adds the command once', () => {
    const first = vi.fn();
    const second = vi.fn();
    const { made } = surface(props({ onRun: first }));
    made.update(props({ onRun: second }), true);
    vendor.actions.find((added) => added.id === 'ov-editor-run')?.run();

    expect(vendor.actions.filter((added) => added.id === 'ov-editor-run')).toHaveLength(1);
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
  });

  it('does not run while the editor is not the one that is shown, or while a composition is in progress', () => {
    const onRun = vi.fn();
    const { made } = surface(props({ onRun }));
    const action = vendor.actions.find((added) => added.id === 'ov-editor-run');

    made.update(props({ onRun }), false);
    action?.run();
    expect(onRun).not.toHaveBeenCalled();

    made.update(props({ onRun }), true);
    (vendor.widget.onDidCompositionStart.mock.calls[0] as unknown as [() => void])[0]();
    action?.run();
    expect(onRun).not.toHaveBeenCalled();
    (vendor.widget.onDidCompositionEnd.mock.calls[0] as unknown as [() => void])[0]();
    action?.run();
    expect(onRun).toHaveBeenCalledTimes(1);
  });
});

describe('the place a caller asks the source editor to select', () => {
  const TEXT = 'MATCH (n)\nRETURN n\nLIMIT 25';
  const LIMIT = { start: TEXT.indexOf('LIMIT'), end: TEXT.length };

  it('selects it, shows it and takes the focus: the units become a line and a column', () => {
    surface(props({ value: TEXT, select: LIMIT }));

    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(1);
    expect(vendor.widget.setSelection).toHaveBeenCalledWith({
      startLineNumber: 3,
      startColumn: 1,
      endLineNumber: 3,
      endColumn: 9,
    });
    expect(vendor.widget.revealRangeInCenterIfOutsideViewport).toHaveBeenCalledWith({
      startLineNumber: 3,
      startColumn: 1,
      endLineNumber: 3,
      endColumn: 9,
    });
    expect(vendor.widget.focus).toHaveBeenCalled();
  });

  it('selects what spans lines as one range', () => {
    surface(props({ value: TEXT, select: { start: 6, end: TEXT.indexOf('\nLIMIT') } }));

    expect(vendor.widget.setSelection).toHaveBeenCalledWith({
      startLineNumber: 1,
      startColumn: 7,
      endLineNumber: 2,
      endColumn: 9,
    });
  });

  it('asks again for a new request, even for the same place, and never for the one it has answered', () => {
    const { made } = surface(props({ value: TEXT, select: LIMIT }));
    made.update(props({ value: TEXT, select: LIMIT }), true);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(1);

    made.update(props({ value: TEXT, select: { ...LIMIT } }), true);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(2);
    made.update(props({ value: TEXT }), true);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(2);
  });

  it('ends a range that goes past the text at the end of it, and begins one before it at the start', () => {
    surface(props({ value: TEXT, select: { start: -4, end: TEXT.length + 100 } }));

    expect(vendor.widget.setSelection).toHaveBeenCalledWith({
      startLineNumber: 1,
      startColumn: 1,
      endLineNumber: 3,
      endColumn: 9,
    });
  });

  it('reads the range from the text as the caller sent it with the request: the text is in sync first', () => {
    const { made, lease } = surface(props({ value: TEXT }));
    made.update(props({ value: `${TEXT} `, select: LIMIT }), true);

    expect(lease.sync).toHaveBeenCalledTimes(2);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(1);
    expect(lease.sync.mock.invocationCallOrder.at(-1)).toBeLessThan(
      vendor.widget.setSelection.mock.invocationCallOrder[0] ?? 0,
    );
  });

  it('does nothing while the editor is not the one that is shown', () => {
    const { made } = surface(props({ value: TEXT }));
    made.update(props({ value: TEXT, select: LIMIT }), false);

    expect(vendor.widget.setSelection).not.toHaveBeenCalled();
  });
});

describe('the wrapping of long lines in the source editor', () => {
  type Controls = { readonly wrapping: boolean; readonly run: (command: 'wrap') => void };
  type Options = { readonly wordWrap?: string };
  const wordWrap = (): unknown[] =>
    vendor.widget.updateOptions.mock.calls.flatMap((call: Options[]) =>
      call[0]?.wordWrap === undefined ? [] : [call[0].wordWrap],
    );
  const controlsOf = (controls: Mock): Controls => controls.mock.calls.at(-1)?.[0] as Controls;

  it('wraps when the caller asks, and the toolbar says that lines wrap', () => {
    const { controls } = surface(props({ wrap: true }));

    expect(wordWrap()).toEqual(['on']);
    expect(controlsOf(controls).wrapping).toBe(true);
  });

  it('leaves lines as they are, and the toolbar saying so, when the caller says nothing or says no', () => {
    const { controls } = surface(props());
    surface(props({ wrap: false }));

    expect(wordWrap()).toEqual([]);
    expect(controlsOf(controls).wrapping).toBe(false);
  });

  it('follows the caller when it changes its mind, once for each change, and not when it says the same again', () => {
    const { made, controls } = surface(props({ wrap: true }));
    made.update(props({ wrap: true }), true);
    made.update(props({ wrap: false }), true);
    made.update(props({ wrap: false }), true);
    made.update(props({ wrap: true }), true);

    expect(wordWrap()).toEqual(['on', 'off', 'on']);
    expect(controlsOf(controls).wrapping).toBe(true);
  });

  it('leaves what the person chose with the Wrap command until the caller asks for the other', () => {
    const { made, controls } = surface(props({ wrap: true }));
    controlsOf(controls).run('wrap');
    expect(wordWrap()).toEqual(['on', 'off']);
    expect(controlsOf(controls).wrapping).toBe(false);

    made.update(props({ wrap: true, value: 'MATCH (¤' }), true);
    expect(wordWrap()).toEqual(['on', 'off']);

    made.update(props({ wrap: false }), true);
    made.update(props({ wrap: true }), true);
    expect(wordWrap()).toEqual(['on', 'off', 'off', 'on']);
    expect(controlsOf(controls).wrapping).toBe(true);
  });

  it('draws the markers of a caller at the same lines and columns wrapped or not: a line and a column are those of the text', () => {
    const drawn = (wrap: boolean): unknown => {
      vendor.setModelMarkers.mockClear();
      surface(
        props({
          wrap,
          markers: [{ ...ERROR, startLineNumber: 2, startColumn: 120, endColumn: 121 }],
        }),
      );
      return vendor.setModelMarkers.mock.calls.at(-1)?.[2];
    };

    expect(drawn(true)).toEqual(drawn(false));
    expect(drawn(true)).toEqual([
      expect.objectContaining({
        startLineNumber: 2,
        startColumn: 120,
        endLineNumber: 2,
        endColumn: 121,
      }),
    ]);
  });
});

describe('where a document is opened', () => {
  const TEXT = 'RETURN 1;\nRETURN 2';

  it('has its caret where the caller says, and the focus stays where it was', () => {
    surface(props({ value: TEXT, openAt: { start: 12, end: 14 } }));

    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(1);
    expect(vendor.widget.setSelection).toHaveBeenCalledWith({
      startLineNumber: 2,
      startColumn: 3,
      endLineNumber: 2,
      endColumn: 5,
    });
    expect(vendor.widget.focus).not.toHaveBeenCalled();
  });

  it('is put there once for a document, and not again when the caller says another place for the one that is open', () => {
    const { made } = surface(props({ value: TEXT, openAt: { start: 12, end: 12 } }));
    made.update(props({ value: TEXT, openAt: { start: 2, end: 2 } }), true);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(1);

    const next = fakeLease(TEXT);
    vendor.leases.push(next);
    made.update(props({ uri: 'other', value: TEXT, openAt: { start: 2, end: 2 } }), true);
    expect(vendor.widget.setSelection).toHaveBeenCalledTimes(2);
  });

  it('is told to the caller as the caret of the document, after it is put there', () => {
    vendor.widget.setSelection.mockImplementation(() => {
      vendor.widget.getSelection.mockReturnValue({
        getStartPosition: () => ({ lineNumber: 2, column: 3 }),
        getEndPosition: () => ({ lineNumber: 2, column: 3 }),
      });
    });
    const onSelectionChange = vi.fn();
    surface(props({ value: TEXT, openAt: { start: 12, end: 12 }, onSelectionChange }));

    expect(onSelectionChange).toHaveBeenLastCalledWith({ start: 12, end: 12 });
    vendor.widget.setSelection.mockReset();
  });
});

describe('the selection the source editor tells the caller of', () => {
  const TEXT = 'RETURN 1;\nRETURN 2';
  const select = (
    from: { lineNumber: number; column: number },
    to: { lineNumber: number; column: number },
  ) => {
    vendor.widget.getSelection.mockReturnValue({
      getStartPosition: () => from,
      getEndPosition: () => to,
    });
    (vendor.widget.onDidChangeCursorSelection.mock.calls[0] as unknown as [() => void])[0]();
  };

  it('is the caret or the range, as offsets of the text, each time it moves', () => {
    const onSelectionChange = vi.fn();
    surface(props({ value: TEXT, onSelectionChange }));

    select({ lineNumber: 2, column: 3 }, { lineNumber: 2, column: 3 });
    expect(onSelectionChange).toHaveBeenLastCalledWith({ start: 12, end: 12 });
    select({ lineNumber: 1, column: 1 }, { lineNumber: 2, column: 9 });
    expect(onSelectionChange).toHaveBeenLastCalledWith({ start: 0, end: TEXT.length });
  });

  it('is told for the document that is opened, so that the caller does not keep the place of the one before', () => {
    vendor.widget.getSelection.mockReturnValue({
      getStartPosition: () => ({ lineNumber: 1, column: 1 }),
      getEndPosition: () => ({ lineNumber: 1, column: 1 }),
    });
    const onSelectionChange = vi.fn();
    surface(props({ value: TEXT, onSelectionChange }));

    expect(onSelectionChange).toHaveBeenCalledWith({ start: 0, end: 0 });
  });

  it('asks the caller’s latest function, and is silent while the editor is not the one that is shown or the caller wants none', () => {
    const first = vi.fn();
    const second = vi.fn();
    const { made } = surface(props({ value: TEXT, onSelectionChange: first }));
    made.update(props({ value: TEXT, onSelectionChange: second }), true);
    first.mockClear();
    select({ lineNumber: 1, column: 2 }, { lineNumber: 1, column: 2 });
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenLastCalledWith({ start: 1, end: 1 });

    made.update(props({ value: TEXT, onSelectionChange: second }), false);
    second.mockClear();
    select({ lineNumber: 1, column: 3 }, { lineNumber: 1, column: 3 });
    expect(second).not.toHaveBeenCalled();

    made.update(props({ value: TEXT }), true);
    expect(() => {
      select({ lineNumber: 1, column: 4 }, { lineNumber: 1, column: 4 });
    }).not.toThrow();
  });
});

export type { Lease };
