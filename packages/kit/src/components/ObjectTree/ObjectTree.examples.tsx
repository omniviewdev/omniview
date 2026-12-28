import { ObjectTree, type ObjectCopy, type ObjectField, type ObjectPath } from '@omniviewdev/kit';
import { useState, type ReactElement } from 'react';
import styles from './ObjectTree.examples.module.css';

const WIDGET = {
  name: 'bolt-m6',
  quantity: 120,
  active: true,
  note: null,
  size: { width: 6, height: 40, unit: 'mm' },
  finish: 'zinc',
  tags: ['steel', 'metric'],
  parts: [
    { name: 'head', material: 'steel', count: 1, options: { drive: 'hex' } },
    { name: 'shaft', material: 'steel', count: 1 },
    { name: 'washer', material: 'brass', count: 2, options: { drive: 'none', coated: false } },
  ],
};

const FIELDS: Readonly<Record<string, ObjectField>> = {
  name: { type: 'string', description: 'The name the widget is ordered by.', required: true },
  quantity: { type: 'integer', description: 'How many are in stock.' },
  active: { type: 'boolean' },
  size: { type: 'object' },
  'size.width': { type: 'number', description: 'Across the head.' },
  'size.height': { type: 'number', description: 'Under the head.' },
  'size.unit': { type: 'string', enum: ['mm', 'in'], description: 'The unit of the size.' },
  finish: {
    type: 'string',
    enum: ['zinc', 'black', 'plain'],
    readOnly: true,
    description: 'Set when the widget is made.',
  },
  tags: { type: 'array' },
  parts: { type: 'array', listKeys: ['name'] },
  'parts.name': { type: 'string', required: true },
  'parts.material': { type: 'string' },
  'parts.count': { type: 'integer' },
  'parts.options': { type: 'object' },
};

/** A model written for "any element" ignores the array positions the path carries as numbers. */
function widgetField(path: ObjectPath): ObjectField | undefined {
  return path.length === 0
    ? { type: 'object' }
    : FIELDS[path.filter((segment) => typeof segment === 'string').join('.')];
}

/** The example's own copy: the kit writes to no clipboard, so a caller does, and this one only says what it was asked. */
function useCopy(): { readonly onCopy: (copy: ObjectCopy) => void; readonly note: ReactElement } {
  const [last, setLast] = useState<ObjectCopy | undefined>(undefined);
  return {
    onCopy: setLast,
    note: (
      <span className={styles.copied}>
        {last === undefined
          ? 'Nothing copied yet.'
          : `Asked to copy the ${last.kind}: ${last.text.length > 60 ? `${last.text.slice(0, 60)}…` : last.text}`}
      </span>
    ),
  };
}

/** The values only, with no field model: names, then values in the code face, and a group says how many it holds. Groups open with the toggle or Right, close with Left. */
export const Values = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree label="Widget" value={WIDGET} onCopy={onCopy} />
      {note}
    </div>
  );
};

/** With a field model: the type after each field, a tip with its description and choices, a star after a required name, a lock on a read-only field, and a quiet mark on a field the model does not describe (here the `note`, `active` has a type and no more to say). */
export const WithFieldModel = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree
        label="Widget"
        value={WIDGET}
        field={widgetField}
        onCopy={onCopy}
        expandDepth={2}
      />
      {note}
    </div>
  );
};

const ORDER = {
  lines: [
    { sku: 'bolt-m6', quantity: 120, price: 0.12, gift: false, notes: { packing: 'loose' } },
    { sku: 'nut-m6', quantity: 120, price: 0.04, gift: false },
    { sku: 'washer-m6', quantity: 240, price: 0.01, gift: true, notes: { packing: 'bagged' } },
  ],
};

function orderField(path: ObjectPath): ObjectField | undefined {
  if (path.length === 0) {
    return { type: 'object' };
  }

  if (path[0] !== 'lines') {
    return undefined;
  }

  // `lines` is the array, `lines[n]` an element of it, and below that a member of an element or something inside one.
  switch (path.length) {
    case 1:
      return { type: 'array', listKeys: ['sku'] };
    case 2:
      return { type: 'object' };
    case 3:
      return { type: path[2] === 'notes' ? 'object' : 'string' };
    default:
      return { type: 'string' };
  }
}

/** An array of objects whose field has list keys is a table: the list keys first, then the other members that are scalars, the names of the columns on the array's row. What does not fit a cell opens under its row. */
export const ListKeyedTable = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree label="Order" value={ORDER} field={orderField} onCopy={onCopy} expandDepth={1} />
      {note}
    </div>
  );
};

const LONG = {
  summary: 'A short value.',
  description: `${'A value that goes on and on, as a certificate or a script does. '.repeat(12)}The end.`,
  script: 'set -e\necho one\necho two',
  empty: '',
};

/** A value is one line and is cut with `…` after 160 characters, with its start in the tip; a line break is drawn as an arrow. Copy value gives all of it. */
export const LongValues = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree label="Texts" value={LONG} onCopy={onCopy} />
      {note}
    </div>
  );
};

function bigObject(): Record<string, unknown> {
  const groups: Record<string, unknown> = {};
  for (let group = 0; group < 100; group += 1) {
    const members: Record<string, unknown> = {};
    for (let member = 0; member < 99; member += 1) {
      members[`item-${String(member)}`] = member;
    }

    groups[`group-${String(group)}`] = members;
  }

  return groups;
}

const BIG = bigObject();

function untrusted(): Record<string, unknown> {
  const record: Record<string, unknown> = {
    name: 'widget\u202Egpj.exe',
    count: 12_345_678_901_234_567_890n,
    ratio: Number.NaN,
    made: new Date(Date.UTC(2026, 0, 2)),
    bytes: new Uint8Array([1, 2, 3]),
    // A getter is drawn, never run.
    get total(): number {
      throw new Error('a getter the tree does not run');
    },
  };
  record.self = record;
  return record;
}

const UNTRUSTED = untrusted();

/** A value from somewhere the page does not trust: a member that holds the object it is in is `[circular]`, a getter is `[accessor]` and never runs, a bidi control is drawn as its escape, and a value JSON cannot hold is drawn and copied as one stated text. */
export const UntrustedValues = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree label="Record" value={UNTRUSTED} onCopy={onCopy} />
      {note}
    </div>
  );
};

/** Ten thousand fields: only the rows in view are in the document, the groups all start closed, and the search finds a name anywhere in it. */
export const TenThousandFields = () => {
  const { onCopy, note } = useCopy();
  return (
    <div className={styles.frame}>
      <ObjectTree label="Large object" value={BIG} onCopy={onCopy} expandDepth={0} />
      {note}
    </div>
  );
};
