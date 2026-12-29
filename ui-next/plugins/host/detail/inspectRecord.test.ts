import { describe, expect, it, vi } from 'vitest';
import { askedRecord, type AdmittedRecord } from './inspectRecord';

// What a quick view's record is admitted as (LH4c): every text through the host's text gate; text that is only read cut at its bound; what a cut would make a wrong fact refused; every count bounded; a record that fails or cannot be read refused whole; the page's own functions contained.

const ignored = (): void => undefined;

const admitted = (
  given: unknown,
  caught: (what: string, error: unknown) => void = ignored,
): AdmittedRecord => {
  const asked = askedRecord(given, caught);
  if ('problem' in asked) {
    throw new Error(asked.problem);
  }

  return asked.record;
};

const refusedFor = (given: unknown): string | undefined => {
  const asked = askedRecord(given, ignored);
  return 'problem' in asked ? asked.problem : undefined;
};

const long = (length: number): string => 'x'.repeat(length);
const cut = (length: number): string => `${long(length - 1)}…`;
const rows = (count: number) =>
  Array.from({ length: count }, (_, index) => ({ label: `L${String(index)}`, value: 'v' }));
/** A list with a hole in it, which `map` steps over: `[<empty>, item]`. */
const holey = (item: unknown): unknown[] => {
  const list: unknown[] = [];
  list[1] = item;
  return list;
};

describe('the admission of a quick view record', () => {
  it('takes the identity of a connection as its key and its name, and refuses a record whose identity is neither', () => {
    const identity = { visual: 'conn:acme/q-1', name: ' North\u202e ', letters: 'ZZ', src: 'x' };
    expect(admitted({ title: 'North', identity }).identity).toEqual({
      visual: 'conn:acme/q-1',
      name: 'North',
    });
    expect(admitted({ title: 'North' }).identity).toBeUndefined();
    expect(refusedFor({ title: 'North', identity: { visual: 'q-1', name: 'North' } })).toBe(
      'the identity has no key of the visual store',
    );
    expect(refusedFor({ title: 'North', identity: { visual: 'conn:acme/q-1', name: '' } })).toBe(
      'the name of the identity is empty',
    );
  });

  it("admits a whole record as the plain data the panel takes, with every text through the host's text gate, and the page's functions as functions of its own", () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const { panel, onClose: close } = admitted({
      title: ' Widget\u202e  alpha\u0007 ',
      icon: 'a-name-the-kit-does-not-have',
      meta: ' north\n  1 ',
      status: { role: 'progress', label: 'Starting\u200b', queued: true },
      rows: [
        { label: 'ID', value: 'w\u200b-1', mono: true, copy: true },
        { label: 'Tags', value: ['a', ' ', 'b'], copy: true },
        { label: 'Note', value: '' },
      ],
      notice: { tone: 'warning', title: ' Heads up ', message: 'Careful.\u001b[31m' },
      primary: { label: 'Open', onSelect, disabled: 'No access.', busy: true },
      menu: { id: ':r1:', key: ' w-1 ' },
      onClose,
    });

    expect(panel).toEqual({
      title: 'Widget alpha',
      icon: 'box',
      meta: 'north 1',
      status: { label: 'Starting', role: 'progress', queued: true },
      rows: [
        { label: 'ID', value: 'w-1', mono: true, copyLabel: 'ID' },
        { label: 'Tags', value: ['a', 'b'] },
        { label: 'Note', value: '', mono: undefined, copyLabel: undefined },
      ],
      notice: { tone: 'warning', title: 'Heads up', message: 'Careful.' },
      primary: {
        label: 'Open',
        onSelect: expect.any(Function),
        disabledReason: 'No access.',
        busy: true,
      },
      menu: { id: ':r1:', key: ' w-1 ' },
    });
    panel.primary?.onSelect();
    close?.();
    expect([onSelect.mock.calls.length, onClose.mock.calls.length]).toEqual([1, 1]);
  });

  it.each([
    [
      'title',
      (text: string) => ({ title: text }),
      (record: AdmittedRecord) => record.panel.title,
      120,
    ],
    [
      'meta line',
      (text: string) => ({ title: 'T', meta: text }),
      (record: AdmittedRecord) => record.panel.meta,
      120,
    ],
    [
      'notice title',
      (text: string) => ({ title: 'T', notice: { title: text, message: 'M' } }),
      (record: AdmittedRecord) => record.panel.notice?.title,
      120,
    ],
    [
      'notice message',
      (text: string) => ({ title: 'T', notice: { message: text } }),
      (record: AdmittedRecord) => record.panel.notice?.message,
      512,
    ],
    [
      'status label',
      (text: string) => ({ title: 'T', status: { role: 'healthy', label: text } }),
      (record: AdmittedRecord) => record.panel.status?.label,
      40,
    ],
    [
      'row label',
      (text: string) => ({ title: 'T', rows: [{ label: text, value: 'v' }] }),
      (record: AdmittedRecord) => record.panel.rows?.[0]?.label,
      40,
    ],
    [
      'primary label',
      (text: string) => ({ title: 'T', primary: { label: text, onSelect: () => undefined } }),
      (record: AdmittedRecord) => record.panel.primary?.label,
      40,
    ],
    [
      'reason',
      (text: string) => ({
        title: 'T',
        primary: { label: 'P', onSelect: () => undefined, disabled: text },
      }),
      (record: AdmittedRecord) => record.panel.primary?.disabledReason,
      512,
    ],
    [
      'value that is not copied',
      (text: string) => ({ title: 'T', rows: [{ label: 'L', value: text }] }),
      (record: AdmittedRecord) => record.panel.rows?.[0]?.value,
      512,
    ],
    [
      'list item',
      (text: string) => ({ title: 'T', rows: [{ label: 'L', value: [text] }] }),
      (record: AdmittedRecord) => (record.panel.rows?.[0]?.value as readonly string[])[0],
      64,
    ],
  ])(
    "cuts a %s at its bound with the gate's ellipsis and keeps the record",
    (_name, build, read, limit) => {
      expect(read(admitted(build(long(limit))))).toBe(long(limit));
      expect(read(admitted(build(long(limit + 1))))).toBe(cut(limit));
    },
  );

  it.each([
    [
      'a copied value',
      (text: string) => ({ title: 'T', rows: [{ label: 'L', value: text, copy: true }] }),
      512,
      'the value of row 1 is longer than 512 characters',
    ],
    [
      'a menu id',
      (text: string) => ({ title: 'T', menu: { id: text, key: 'k' } }),
      64,
      'the id of the menu is not text of 1 to 64 characters',
    ],
    [
      'a menu key',
      (text: string) => ({ title: 'T', menu: { id: 'm', key: text } }),
      256,
      'the key of the menu is not text of 1 to 256 characters',
    ],
  ])(
    'takes %s of its bound and refuses one a character longer, whole: a cut would make it a wrong fact',
    (_name, build, limit, problem) => {
      expect(askedRecord(build(long(limit)), ignored)).toHaveProperty('record');
      expect(refusedFor(build(long(limit + 1)))).toBe(problem);
    },
  );

  it('takes 24 rows and refuses 25, and takes a list of 16 items and refuses 17', () => {
    expect(admitted({ title: 'T', rows: rows(24) }).panel.rows).toHaveLength(24);
    expect(refusedFor({ title: 'T', rows: rows(25) })).toBe('there are more than 24 rows');

    const list = (count: number) => ({
      title: 'T',
      rows: [
        { label: 'L', value: Array.from({ length: count }, (_, index) => `i${String(index)}`) },
      ],
    });
    expect(admitted(list(16)).panel.rows).toEqual([
      { label: 'L', value: Array.from({ length: 16 }, (_, index) => `i${String(index)}`) },
    ]);
    expect(refusedFor(list(17))).toBe('the list of row 1 has more than 16 items');
  });

  it('keeps a snapshot still when the quick view admits progress', () => {
    const status = { role: 'progress', label: 'Starting', motion: 'still' };
    expect(admitted({ title: 'T', status }).panel.status).toMatchObject(status);
  });

  it.each([
    ['a record that is not an object', null, 'the record is not an object'],
    ['a list for a record', [], 'the record is not an object'],
    ['a title that is not text', { title: 3 }, 'the title is not text'],
    ['a title that is nothing once cleaned', { title: ' \u200b ' }, 'the title is empty'],
    ['rows that are not a list', { title: 'T', rows: 'none' }, 'the rows are not a list'],
    ['a row that is not an object', { title: 'T', rows: ['none'] }, 'row 1 is not an object'],
    [
      'a row that is a hole in the list',
      { title: 'T', rows: holey({ label: 'L', value: 'v' }) },
      'row 1 is not an object',
    ],
    [
      'a row with an empty label',
      { title: 'T', rows: [{ label: ' ', value: 'v' }] },
      'the label of row 1 is empty',
    ],
    [
      'a value that is not text',
      { title: 'T', rows: [{ label: 'L', value: 3 }] },
      'the value of row 1 is not text',
    ],
    [
      'an item that is not text',
      { title: 'T', rows: [{ label: 'L', value: [3] }] },
      'an item of row 1 is not text',
    ],
    [
      'an item that is a hole in the list',
      { title: 'T', rows: [{ label: 'L', value: holey('b') }] },
      'an item of row 1 is not text',
    ],
    [
      'a copy that is not a flag',
      { title: 'T', rows: [{ label: 'L', value: 'v', copy: 'yes' }] },
      'copy of row 1 is not true or false',
    ],
    ['an icon that is not text', { title: 'T', icon: 3 }, 'the icon is not text'],
    [
      'a role the kit has not',
      { title: 'T', status: { role: 'fine', label: 'Fine' } },
      "the role of the status is not one of the kit's",
    ],
    [
      'an unknown motion',
      { title: 'T', status: { role: 'progress', label: 'Starting', motion: 'flash' } },
      "the motion of the status is not one of the kit's",
    ],
    [
      'a tone the kit has not',
      { title: 'T', notice: { tone: 'loud', message: 'M' } },
      "the tone of the notice is not one of the kit's",
    ],
    [
      'a notice with no message',
      { title: 'T', notice: { title: 'T' } },
      'the message of the notice is not text',
    ],
    [
      'a primary command with no function',
      { title: 'T', primary: { label: 'P' } },
      'the primary command has no onSelect',
    ],
    [
      'a disabled flag in place of a reason',
      { title: 'T', primary: { label: 'P', onSelect: () => undefined, disabled: true } },
      'the reason the primary command is disabled is not text',
    ],
    [
      'a menu with no key',
      { title: 'T', menu: { id: 'm' } },
      'the key of the menu is not text of 1 to 256 characters',
    ],
    [
      'a menu with an empty key',
      { title: 'T', menu: { id: 'm', key: '' } },
      'the key of the menu is not text of 1 to 256 characters',
    ],
    [
      'an onClose that is not a function',
      { title: 'T', onClose: 'close' },
      'onClose is not a function',
    ],
  ])('refuses %s, naming it', (_name, given, problem) => {
    expect(refusedFor(given)).toBe(problem);
  });

  it('refuses a record it cannot read, a getter or a Proxy that throws, in one sentence and with no throw', () => {
    const getter = {
      get title(): string {
        throw new Error('boom');
      },
    };
    const proxy = new Proxy(
      {},
      {
        get: () => {
          throw new Error('boom');
        },
      },
    );
    const listing = {
      title: 'T',
      rows: new Proxy([], {
        get: () => {
          throw new Error('boom');
        },
      }),
    };

    expect([getter, proxy, listing].map(refusedFor)).toEqual([
      'the record could not be read',
      'the record could not be read',
      'the record could not be read',
    ]);
  });

  it("contains the page's own functions: one that throws is told to the host by name and harms nothing", () => {
    const boom = new Error('boom');
    const told = vi.fn();
    const { panel, onClose } = admitted(
      {
        title: 'T',
        primary: {
          label: 'P',
          onSelect: () => {
            throw boom;
          },
        },
        onClose: () => {
          throw boom;
        },
      },
      told,
    );

    expect(() => {
      panel.primary?.onSelect();
      onClose?.();
    }).not.toThrow();
    expect(told.mock.calls).toEqual([
      ['primary.onSelect', boom],
      ['onClose', boom],
    ]);
  });
});
