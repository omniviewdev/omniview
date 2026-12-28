// @vitest-environment jsdom
import { beforeAll, describe, expect, it, vi } from 'vitest';
import type { editor as Editor } from 'monaco-editor/esm/vs/editor/editor.api.js';
import type { ModelLease } from './models';

// What a text that changed outside the editor does to the editor's own model: the real one, so that what is tracked in it (a caret, a selection, a fold and a
// decoration are all ranges of the model) is moved by the editor's rules. The caret and the scroll of a view are checked in the engines (probes/editor-update-probe.mjs).

type Model = Editor.ITextModel & { canUndo(): boolean; undo(): void };
let open: (value: string) => {
  lease: ModelLease;
  model: Model;
  changes: () => Editor.IModelContentChange[];
};

beforeAll(async () => {
  window.matchMedia ??= (() => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
  })) as never;
  const { createModels } = await import('./models');
  const models = createModels(vi.fn());
  open = (value) => {
    const lease = models.acquire({}, 'source', 'object.yaml', 'yaml', value);
    const changes: Editor.IModelContentChange[] = [];
    lease.model.onDidChangeContent((event) => changes.push(...event.changes));
    return { lease, model: lease.model as Model, changes: () => changes };
  };
}, 60_000);

/** A range the model tracks, as it does a selection, a fold or a marker: read back as the text it covers and the line it starts on. */
function tracked(model: Model, line: number, from = 1, to = model.getLineMaxColumn(line)) {
  const [id = ''] = model.deltaDecorations(
    [],
    [
      {
        range: { startLineNumber: line, startColumn: from, endLineNumber: line, endColumn: to },
        options: { stickiness: 1 },
      },
    ],
  );
  return () => {
    const range = model.getDecorationRange(id);
    return range ? { line: range.startLineNumber, text: model.getValueInRange(range) } : undefined;
  };
}

const lines = (count: number) =>
  Array.from({ length: count }, (_, i) => `key${String(i + 1)}: value${String(i + 1)}`);
const text = (all: readonly string[], eol = '\n') => `${all.join(eol)}${eol}`;
const written = (changes: readonly Editor.IModelContentChange[]) =>
  changes.reduce((sum, change) => sum + change.text.length + change.rangeLength, 0);

describe('a text that changed outside', () => {
  it('keeps what is on line 10 on its line when 3 lines are added above and 1 below, and writes only those', () => {
    const before = lines(30);
    const { lease, model, changes } = open(text(before));
    const selected = tracked(model, 10, 8, 14);
    const after = [...before];
    after.splice(20, 0, 'below: 1');
    after.splice(2, 0, 'above: 1', 'above: 2', 'above: 3');

    lease.sync(text(after), true);

    expect(model.getValue()).toBe(text(after));
    expect(selected()).toEqual({ line: 13, text: 'value1' });
    expect(written(changes())).toBeLessThan(60);
  });

  it('writes each place that changed and leaves what is between them alone, as for an annotation at the top and a status at the bottom', () => {
    const before = [...lines(5_000), 'status:', '  phase: Pending', '  ready: false'];
    const { lease, model, changes } = open(text(before));
    const middle = tracked(model, 2_500);
    const after = [...before];
    after[0] = 'key1: changed';
    after.splice(1, 0, 'annotation: added');
    after[after.length - 2] = '  phase: Running';

    lease.sync(text(after), true);

    expect(model.getValue()).toBe(text(after));
    expect(middle()).toEqual({ line: 2_501, text: 'key2500: value2500' });
    expect(changes().length).toBeLessThanOrEqual(3);
    expect(written(changes())).toBeLessThan(120);
  });

  it('keeps a selection inside a block that changed line for line', () => {
    const before = ['status:', '  a: 1', '  b: 2', '  c: 3', 'end: true'];
    const { lease, model } = open(text(before));
    const selected = tracked(model, 3, 3, 4);

    lease.sync(text(['status:', '  a: 100000', '  b: 200000', '  c: 300000', 'end: true']), true);

    expect(selected()).toEqual({ line: 3, text: 'b' });
  });

  it.each([
    ['CRLF', '\r\n', true],
    ['CRLF with no line break at the end', '\r\n', false],
    ['LF with no line break at the end', '\n', false],
  ])('keeps the text exact and the middle where it is: %s', (_name, eol, final) => {
    const join = (all: readonly string[]) => all.join(eol) + (final ? eol : '');
    const before = lines(20);
    const { lease, model, changes } = open(join(before));
    for (const after of [
      ['first: 0', ...before, 'last: 1'],
      [...before.slice(0, -1), 'key20: other'],
      before.slice(1, -2),
      ['only: 1'],
      [''],
      before,
    ]) {
      lease.sync(join(after), true);
      expect(model.getValue()).toBe(join(after));
    }

    const middle = tracked(model, 10);
    changes().length = 0;
    lease.sync(join(['first: 0', ...before, 'last: 1']), true);
    expect(middle()).toEqual({ line: 11, text: 'key10: value10' });
    expect(written(changes())).toBeLessThan(40);
  });

  it('takes the line breaks of the new text', () => {
    const { lease, model } = open('a: 1\nb: 2\n');
    lease.sync('a: 1\r\nb: 2\r\n', false);
    expect(model.getEOL()).toBe('\r\n');
    lease.sync('a: 1\nb: 3\n', true);
    expect(model.getValue()).toBe('a: 1\nb: 3\n');
  });

  it('never writes half a surrogate pair, and no byte order mark', () => {
    const { lease, model, changes } = open('a: 😀\nb: x😀y\nc: 1\n');
    lease.sync('\uFEFFa: 😁\nb: x🤠y\nc: 1\n', true);
    expect(model.getValue()).toBe('a: 😁\nb: x🤠y\nc: 1\n');
    for (const change of changes()) {
      expect(change.text).not.toMatch(/\p{Surrogate}/u);
    }
  });

  it('does nothing for an equal text', () => {
    const { lease, model, changes } = open('a: 1\nb: 2');
    const version = model.getVersionId();
    lease.sync('a: 1\nb: 2', true);
    lease.sync('a: 1\nb: 2', false);
    expect(model.getVersionId()).toBe(version);
    expect(changes()).toEqual([]);
    expect(model.canUndo()).toBe(false);
  });

  it('writes what changed and no more, whatever the size of the document', () => {
    const work = [100, 20_000].map((size) => {
      const before = lines(size);
      const { lease, changes } = open(text(before));
      const after = [...before];
      after[1] = 'key2: other';
      after[size - 2] = 'status: other';
      lease.sync(text(after), false);
      return { edits: changes().length, units: written(changes()) };
    });
    expect(work[1]?.edits).toBe(work[0]?.edits);
    expect(work[1]?.units).toBeLessThan(80);
  });

  it('is a step of its own where the text can be written: it is not part of what the person typed', () => {
    const { lease, model } = open('a: 1\nb: 2\n');
    model.pushEditOperations(
      null,
      [
        {
          range: { startLineNumber: 1, startColumn: 5, endLineNumber: 1, endColumn: 5 },
          text: '0',
        },
      ],
      () => null,
    );
    lease.sync('a: 10\nb: 3\n', true);
    model.undo();
    expect(model.getValue()).toBe('a: 10\nb: 2\n');
    model.undo();
    expect(model.getValue()).toBe('a: 1\nb: 2\n');
  });

  it('begins the history again at a text that is not undoable, and keeps what is tracked where it is', () => {
    const { lease, model } = open('a: 1\nb: 2\n');
    lease.sync('a: 2\nb: 2\n', false);
    lease.sync('a: 3\nb: 2\n', false);
    expect(model.canUndo()).toBe(false);
    model.pushEditOperations(
      null,
      [
        {
          range: { startLineNumber: 2, startColumn: 5, endLineNumber: 2, endColumn: 5 },
          text: '0',
        },
      ],
      () => null,
    );
    const selected = tracked(model, 2);
    lease.sync('z: 0\na: 3\nb: 20\n', false);
    expect(model.canUndo()).toBe(false);
    expect(selected()).toEqual({ line: 3, text: 'b: 20' });
    model.pushEditOperations(
      null,
      [
        {
          range: { startLineNumber: 1, startColumn: 5, endLineNumber: 1, endColumn: 5 },
          text: '1',
        },
      ],
      () => null,
    );
    model.undo();
    expect(model.getValue()).toBe('z: 0\na: 3\nb: 20\n');
    expect(model.canUndo()).toBe(false);
  });

  it('leaves the indentation the editor has just made for the person', () => {
    const { lease, model } = open('a:\n  b: 1\nc: 1\n');
    const selection = {
      selectionStartLineNumber: 2,
      selectionStartColumn: 7,
      positionLineNumber: 2,
      positionColumn: 7,
    };
    // The editor marks the line break it indents for the person with a flag its own types leave out.
    const indented: Editor.IIdentifiedSingleEditOperation & {
      readonly isAutoWhitespaceEdit: boolean;
    } = {
      range: { startLineNumber: 2, startColumn: 7, endLineNumber: 2, endColumn: 7 },
      text: '\n  ',
      isAutoWhitespaceEdit: true,
    };
    model.pushEditOperations([selection as never], [indented], () => null);
    lease.sync('a:\n  b: 1\n  \nc: 2\n', true);
    expect(model.getValue()).toBe('a:\n  b: 1\n  \nc: 2\n');
  });
});
