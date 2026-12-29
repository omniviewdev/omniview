import {
  createContext,
  memo,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Badge } from '../Badge';
import { Button } from '../Button';
import { Field, type FieldMessage } from '../Field';
import { FormActions, type FormCancel } from '../FormActions';
import { FieldContext } from '../FormControl/fieldContext';
import { IconButton } from '../IconButton';
import { Notice } from '../Notice';
import { NumberInput } from '../NumberInput';
import { clipText, pointerOf } from '../ObjectTree/model';
import { SecretInput } from '../SecretInput';
import { SegmentedControl, type SegmentedOption } from '../SegmentedControl';
import { Select, type SelectOption } from '../Select';
import { Slider } from '../Slider';
import { TextArea } from '../TextArea';
import { TextInput } from '../TextInput';
import { Toggle } from '../Toggle';
import {
  NO_ERRORS,
  REMOVE,
  admitDraft,
  admitErrors,
  change,
  changesOf,
  controlsOf,
  extraKeys,
  fitsNode,
  hiddenOf,
  jsonText,
  numberText,
  parseJson,
  parseNumber,
  placedOf,
  problemsOf,
  readAt,
  redactErrors,
  shapeOf,
  shiftedPointer,
  withExtras,
  type ErrorList,
  type Pending,
  type SchemaFormChange,
  type SchemaFormObject,
  type SchemaFormValue,
} from './draft';
import {
  SCHEMA_FORM_BUDGETS,
  admitModel,
  type FieldNode,
  type FormModel,
  type FormPath,
  type SchemaFormField,
  type SchemaFormItem,
} from './model';
import styles from './SchemaForm.module.css';

/** What the lane of a field says before it cuts the sentence: 80 characters; the whole sentence is the control's description. */
const LANE_AT = 80;

/** The widest span of bounds that a slider still says anything about. */
const SLIDER_SPAN = 100;

/** The caller's word for a field with no value (`unsetLabel`). */
const UnsetLabel = createContext<string | undefined>(undefined);

/** What is true of a field now, which its schema cannot say (`live`). */
export type SchemaFormLive = {
  /** What stands now, as one line of plain words; it is said with the field's description. */
  readonly status?: string | undefined;
  /** Bounds that hold now: the steppers and the slider of a whole number keep them where they are narrower than the schema's. */
  readonly minimum?: number | undefined;
  readonly maximum?: number | undefined;
  /** The number that stands now, as text: what a step of an empty number starts from, before a default. Where the number has a slider, it and the bounds are marks on it, and `status` is not said. */
  readonly start?: string | undefined;
  /** What is said in place of `status` while a whole number stands under `minimum` or over `maximum`. */
  readonly outside?: string | undefined;
  /** What keeps the bounds, said behind the field's info mark where `status` is not. */
  readonly note?: string | undefined;
  /** What this field is called while it has no value, in place of the form's word (`unsetLabel`): where leaving it empty does something else than in the other fields. */
  readonly unset?: string | undefined;
};

/** The status of a field with the value it has: its own line for a number outside the bounds that hold now. */
function statusAt(
  live: SchemaFormLive | undefined,
  value: SchemaFormValue | undefined,
): string | undefined {
  if (live === undefined) {
    return undefined;
  }

  const number =
    typeof value === 'number'
      ? value
      : typeof value === 'string' && /^-?\d+$/.test(value)
        ? Number(value)
        : undefined;
  const outside =
    number !== undefined &&
    ((live.minimum !== undefined && number < live.minimum) ||
      (live.maximum !== undefined && number > live.maximum));
  return outside ? (live.outside ?? live.status) : live.status;
}

type Bounds = { readonly minimum?: number | undefined; readonly maximum?: number | undefined };

/** The bounds of a whole number now: the schema's, narrowed by those that hold now where the two overlap; a step between bounds that do not would leave the schema's. */
function boundsNow(node: Bounds, live: Bounds | undefined): Bounds {
  const minimum =
    live?.minimum === undefined
      ? node.minimum
      : Math.max(live.minimum, node.minimum ?? live.minimum);
  const maximum =
    live?.maximum === undefined
      ? node.maximum
      : Math.min(live.maximum, node.maximum ?? live.maximum);
  return minimum !== undefined && maximum !== undefined && minimum > maximum
    ? node
    : { minimum, maximum };
}

/**
 * The slider under a whole number: its bounds where they are near. Where they are not and a number stands now, a scale of its own (`open`) from the lower bound (or 0): twice that number, 10 at least, the first time
 * (`reached`); after that it only grows, to the next ten past a number typed beyond it, as far as a slider takes. None where that is no scale a slider can take. With it the marks of what stands and of the ends,
 * and the same as words. A plain function: it is no component's.
 */
function scaleOf(
  { minimum, maximum }: Bounds,
  live: SchemaFormLive | undefined,
  typed: number | undefined,
  reached: number | undefined,
) {
  const stands = live?.start === undefined ? undefined : Number(live.start);
  let min = minimum ?? 0;
  let max = maximum ?? Number.MAX_SAFE_INTEGER;
  const open = minimum === undefined || maximum === undefined || maximum - minimum > SLIDER_SPAN;
  if (open) {
    const first =
      reached ?? (stands === undefined || stands < min ? undefined : Math.max(10, 2 * stands));
    if (first === undefined || (stands ?? min) - min > SLIDER_SPAN) {
      return {};
    }

    const beyond = typed !== undefined && typed > first ? Math.ceil(typed / 10) * 10 : first;
    max = Math.min(max, beyond, min + SLIDER_SPAN);
  }

  // A bound that holds now is called one; an end that only the scale has is its number.
  const from = live?.minimum === min ? `min ${String(min)}` : String(min);
  const to = live?.maximum === max ? `max ${String(max)}` : String(max);
  const at = stands === undefined ? undefined : { value: stands, label: `now ${String(stands)}` };
  const told =
    at &&
    [
      at.label,
      live?.minimum === undefined ? undefined : from,
      live?.maximum === undefined ? undefined : to,
    ]
      .filter(Boolean)
      .join(', ');
  return { scale: { min, max }, open, marks: { from, to, at }, told };
}

/** Keys that move through a form or hold another, and edit nothing. */
const NOT_EDITING: ReadonlySet<string> = new Set([
  'Tab',
  'Shift',
  'Control',
  'Alt',
  'Meta',
  'Escape',
  'CapsLock',
]);
/** The pointer of the field that `at` stands in. */
const fieldOf = (at: EventTarget | null): string | undefined =>
  at instanceof Element
    ? (at.closest('[data-ov-at]')?.getAttribute('data-ov-at') ?? undefined)
    : undefined;

const Live = createContext<Readonly<Record<string, SchemaFormLive>> | undefined>(undefined);

/** What the caller says at fields (`notes`). */
const Notes = createContext<Readonly<Record<string, ReactNode>> | undefined>(undefined);

export type SchemaFormSubmit = {
  /** The label of the command that reports the draft: a verb in sentence case ("Save", "Run"). */
  readonly label: string;
  /** Why the command is unavailable; the form says it as the command's description. */
  readonly disabledReason?: string | undefined;
  /** The caller's own request is in flight. */
  readonly busy?: boolean | undefined;
};

/**
 * What a submit reports: the whole draft (`value`) and what the person changed (`changes`, by JSON Pointer, in the order of the fields). A secret the person
 * did not replace or clear is the caller's own value in `value`, and is never a change.
 *
 * As a JSON Patch (RFC 6902): `set` is `add` (which also replaces), `remove` is `remove`. A list that had an element added or removed is one `set` of the whole
 * list, whatever its length at the end; a list edited in place gives one change for each element that changed, by index. As a JSON Merge Patch (RFC 7396): a `set`
 * of a member is the member, a `remove` is the member set to null, and a list cannot be patched by index there, so a change under a list index means setting the
 * whole list from `value`. The value of a field that is not drawn (its condition does not hold) stays in `value` as it was or as the person left it before it was
 * hidden, and is never listed; a member no field describes passes through in `value` and is never listed either.
 */
export type SchemaFormSubmission = {
  readonly value: SchemaFormObject;
  readonly changes: readonly SchemaFormChange[];
};

export type SchemaFormProps = {
  /** The accessible name of the form. */
  readonly label: string;
  /** The field model: the fields of the object, in the order they are drawn. Read once; keep it stable until the schema changes. */
  readonly fields: readonly SchemaFormField[];
  /** The value of a member of the top that no field names (`additionalProperties` of the top): the form also takes members by name, as an object field does. */
  readonly additional?: SchemaFormItem | undefined;
  /**
   * The draft: an object of JSON data. It is read once into a snapshot the form owns, so pass the draft the form last gave you (or a new one when the caller
   * starts over), not a new copy on every render. Members the fields do not describe are kept.
   */
  readonly value: unknown;
  /**
   * Called with the next draft at every change: a frozen object that shares what did not change with the draft before it. An empty text is a value: a field that
   * is optional and has a value has an Unset command, which takes the member away. An element of a list that is cleared stays, empty, and goes only with Remove;
   * a list emptied of the elements the person added is absent again when the caller's draft did not have it.
   */
  readonly onValueChange: (value: SchemaFormObject) => void;
  /**
   * What went wrong, by JSON Pointer of the field (`/spec/replicas`); each is drawn on its field, or above the form when no drawn field is there. An error on a
   * secret is drawn as "This value was not accepted.", never as written, since it may quote the secret.
   */
  readonly errors?: Readonly<Record<string, string>> | undefined;
  /**
   * What the caller says at fields, by JSON Pointer: drawn under the field's control (what stands against its value, with the commands that answer it), inside an element with `data-ov-at`. One whose field is not drawn
   * stands above the form, outside any such element, so it names its place itself. Pass the same object until it changes.
   */
  readonly notes?: Readonly<Record<string, ReactNode>> | undefined;
  /**
   * The draft is complete and the person asked to send it: Enter in a field, or the submit command, through one gate. Called only when the command is available
   * (no `disabledReason`, not `busy`) and nothing the form can check stands in the way among the fields that are drawn.
   */
  readonly onSubmit?: ((submission: SchemaFormSubmission) => void) | undefined;
  /** Whether Enter, also with Ctrl or Cmd, submits from a field (default). Off for a run that destroys: only a press of its command sends it. */
  readonly enterSubmits?: boolean | undefined;
  /** The submit command, in a lane at the end of the form. Without it the form draws none and the caller puts its own. */
  readonly submit?: SchemaFormSubmit | undefined;
  /** The command that leaves without sending anything. */
  readonly cancel?: FormCancel | undefined;
  /**
   * What a field with no value is called where the word is not "Not set": an action's form says "Default", since what is not sent is left to what runs it. A required field then has no placeholder, as it cannot be left.
   */
  readonly unsetLabel?: string | undefined;
  /** The draft was made without what the secrets hold, and one left empty keeps what is stored: an empty secret says "Unchanged", not "Not set", unless the draft holds null there. */
  readonly secretsWithheld?: boolean | undefined;
  /** What is true of fields now, by JSON Pointer. It changes nothing of the draft: an empty field stays empty. */
  readonly live?: Readonly<Record<string, SchemaFormLive>> | undefined;
  /**
   * Values that stand now, by JSON Pointer, to take into the draft (and report) where the person is to send what stands: each goes into a field that has no value
   * and follows a later `fill` until the person changes the field; one that `fill` no longer names is taken out again. Pass the same object until it changes.
   */
  readonly fill?: Readonly<Record<string, string | boolean>> | undefined;
} & DataAttributes;

/** What a row does to the draft. Stable for the life of the form, so that a row that did not change is not drawn again. */
type Actions = {
  readonly set: (path: FormPath, value: SchemaFormValue | typeof REMOVE) => void;
  /** An optional field or container is taken away, with everything the form held under it: typed text, element identities, member rows, errors. */
  readonly unset: (path: FormPath) => void;
  readonly number: (path: FormPath, integer: boolean, text: string, element: boolean) => void;
  /** What is typed into a secret: a replacement, or (empty) back to what the secret was. */
  readonly secret: (path: FormPath, text: string) => void;
  /** A secret goes back to what it was: the caller's value (null too), or absent. */
  readonly revert: (path: FormPath) => void;
  /** The Clear command of a saved secret: the member is removed, or set to null for a required field that may be null. */
  readonly clear: (path: FormPath, value: null | typeof REMOVE) => void;
  /** What is typed into a field of any JSON value. */
  readonly json: (path: FormPath, text: string, element: boolean) => void;
  readonly add: (path: FormPath, item: FieldNode, length: number) => void;
  readonly remove: (path: FormPath, index: number, length: number) => void;
  /** A member by name: added, renamed, or removed, among the rows of the object at `path`. */
  readonly addMember: (path: FormPath, named: readonly string[]) => void;
  readonly renameMember: (
    path: FormPath,
    named: readonly string[],
    index: number,
    key: string,
  ) => void;
  readonly removeMember: (path: FormPath, named: readonly string[], index: number) => void;
  readonly submit: () => void;
};

/** A member by name as the person edits it: its name, and the value the draft cannot hold while the name cannot be used (empty, a field's, used twice). */
type MemberRow = {
  readonly id: string;
  readonly key: string;
  readonly held: SchemaFormValue | undefined;
};

/** The rows of an object's members by name, once the person changed them. */
type Members = { readonly named: readonly string[]; readonly rows: readonly MemberRow[] };

type Shared = {
  readonly problems: ReadonlyMap<string, string>;
  readonly errors: ReadonlyMap<string, string>;
  readonly pending: ReadonlyMap<string, Pending>;
  /** The secrets the person replaced or cleared, by pointer. */
  readonly secrets: ReadonlyMap<string, SecretState>;
  /** The identities of the elements of each list that was added to or removed from, by its pointer. */
  readonly rows: ReadonlyMap<string, readonly string[]>;
  /** The members by name of each object the person changed them in, by its pointer. */
  readonly members: ReadonlyMap<string, Members>;
  /** What is wrong with the name of a member by name, by `pointer#id`. */
  readonly names: ReadonlyMap<string, string>;
  readonly hidden: ReadonlySet<number>;
  /** How many more fields the form can draw. */
  readonly room: number;
  readonly actions: Actions;
};

type RowProps = Shared & {
  readonly node: FieldNode;
  /** What the row is called: the field's label, or "Port 2" for the second element of the list "Port". */
  readonly label: string;
  readonly parent: FormPath;
  readonly segment: string | number;
  readonly value: SchemaFormValue | undefined;
  /** What the caller's draft held here (with the elements the person removed taken out): what a secret goes back to. */
  readonly original: SchemaFormValue | undefined;
  /** The value of a member by name: cleared, it stays; it goes with its row's Remove. */
  readonly member?: boolean | undefined;
};

/** What the person did to a secret: typed a replacement, or cleared the saved one with its command. */
type SecretState = 'typed' | 'cleared';

const ROOT: FormPath = Object.freeze([]);
const NO_PENDING: ReadonlyMap<string, Pending> = new Map();
const NO_SECRETS: ReadonlyMap<string, SecretState> = new Map();
const NO_STRUCTURE: ReadonlySet<string> = new Set();
const NO_ROWS: ReadonlyMap<string, readonly string[]> = new Map();
const NO_MEMBERS: ReadonlyMap<string, Members> = new Map();
const NO_PROBLEMS: ReadonlyMap<string, string> = new Map();
const SURROGATE = /\p{Surrogate}/u;
const EMPTY_OBJECT: SchemaFormObject = Object.freeze({});
const EMPTY_LIST: readonly SchemaFormValue[] = Object.freeze([]);

const messageOf = (text: string | undefined): FieldMessage | undefined =>
  text === undefined
    ? undefined
    : {
        kind: 'error',
        text: clipText(text, LANE_AT),
        detail: text.length > LANE_AT ? text : undefined,
      };

/** What a new element of a list holds: the emptiest value its field can have. A choice starts at its first value. */
function starter(item: FieldNode): SchemaFormValue {
  switch (item.control) {
    case 'group':
      return EMPTY_OBJECT;
    case 'list':
      return EMPTY_LIST;
    case 'number':
      return 0;
    case 'choice':
      return item.choices?.[0]?.value ?? null;
    case 'json':
      return null;
    case 'text':
    case 'secret':
    case 'unsupported':
      return '';
  }
}

/** The rows of an object's members by name: those the person changed, or one for each member the object holds. */
function rowsOf(
  members: ReadonlyMap<string, Members>,
  pointer: string,
  named: readonly string[],
  value: SchemaFormValue | undefined,
): readonly MemberRow[] {
  return (
    members.get(pointer)?.rows ??
    extraKeys(named, value).map((key, at) => ({ id: `at${String(at)}`, key, held: undefined }))
  );
}

/** What is wrong with the name of row `index`, or `undefined` when the draft can hold the member under it. The first row with a name keeps it. */
function nameProblem(
  rows: readonly MemberRow[],
  index: number,
  named: readonly string[],
): string | undefined {
  const key = rows[index]?.key ?? '';
  if (key === '') {
    return 'Enter a name.';
  }

  if (SURROGATE.test(key)) {
    return 'The name holds a broken character.';
  }

  if (named.includes(key)) {
    return 'A field of the form has this name.';
  }

  return rows.slice(0, index).some((row) => row.key === key)
    ? 'This name is used twice.'
    : undefined;
}

/** What stops a submit among the members by name of the objects that are drawn: a name that cannot be used, by `pointer#id`, and (once tried) a member with no value. */
function namesOf(
  members: ReadonlyMap<string, Members>,
  placed: ReadonlySet<string> | undefined,
  tried: boolean,
): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  for (const [pointer, { named, rows }] of members) {
    if (pointer !== '' && placed?.has(pointer) !== true) {
      continue;
    }

    rows.forEach((row, index) => {
      const problem = nameProblem(rows, index, named);
      // An empty name of a row just added is asked for once a submit was tried.
      if (problem !== undefined && (tried || row.key !== '')) {
        found.set(`${pointer}#${row.id}`, problem);
      }
    });
  }

  return found;
}

const INDEX = /^(?:0|[1-9]\d*)$/;

/** The path of a pointer in the draft, with an index (a number) where the draft holds a list. */
function pathIn(draft: SchemaFormObject, pointer: string): FormPath {
  const path: Array<string | number> = [];
  let value: SchemaFormValue | undefined = draft;
  for (const escaped of pointer.split('/').slice(1)) {
    const name = escaped.replaceAll('~1', '/').replaceAll('~0', '~');
    const segment = Array.isArray(value) && INDEX.test(name) ? Number(name) : name;
    path.push(segment);
    value = readAt(value, [segment]);
  }

  return path;
}

/** The rows of members by name that hold no member of the draft (their name cannot be used yet): each draws a name, and a value once named. */
function looseControls(members: ReadonlyMap<string, Members>): number {
  let count = 0;
  for (const { named, rows } of members.values()) {
    for (let index = 0; index < rows.length; index += 1) {
      if (nameProblem(rows, index, named) !== undefined) {
        count += 2;
      }
    }
  }

  return count;
}

/** The entries of a map that are not at or under `pointer`; the same map when there is none. */
function withoutUnder<V>(entries: ReadonlyMap<string, V>, pointer: string): ReadonlyMap<string, V> {
  const under = (key: string) => key === pointer || key.startsWith(`${pointer}/`);
  if (![...entries.keys()].some(under)) {
    return entries;
  }

  return new Map([...entries].filter(([key]) => !under(key)));
}

/** Whether a row's member is missing its value: a name that can be used, and nothing in the draft under it. */
function emptyMembers(
  members: ReadonlyMap<string, Members>,
  placed: ReadonlySet<string> | undefined,
  draft: SchemaFormObject,
): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  for (const [pointer, { named, rows }] of members) {
    if (pointer !== '' && placed?.has(pointer) !== true) {
      continue;
    }

    const path = pathIn(draft, pointer);
    const value = readAt(draft, path);
    rows.forEach((row, index) => {
      if (nameProblem(rows, index, named) === undefined && readAt(value, [row.key]) === undefined) {
        found.set(pointerOf([...path, row.key]), 'Enter a value.');
      }
    });
  }

  return found;
}

/** The identities of a list's elements: those kept for it, or their places while it was not added to or removed from. */
function idsOf(
  rows: ReadonlyMap<string, readonly string[]>,
  pointer: string,
  length: number,
): readonly string[] {
  const kept = rows.get(pointer);
  return kept?.length === length
    ? kept
    : Array.from({ length }, (_, index) => `at${String(index)}`);
}

const memberAt = (value: SchemaFormValue | undefined, name: string): SchemaFormValue | undefined =>
  value !== null && typeof value === 'object' && !Array.isArray(value) && Object.hasOwn(value, name)
    ? (value as SchemaFormObject)[name]
    : undefined;

type SlotProps = {
  readonly node: FieldNode;
  readonly label: string;
  readonly message: FieldMessage | undefined;
  readonly secret?: boolean | undefined;
  readonly status?: string | undefined;
  /** What is said behind the mark beside the label, after the field's own description. */
  readonly info?: string | undefined;
  readonly children: ReactNode;
};

/** The field around a control: its label, its description and its lane. */
function Slot({ node, label, message, secret, status, info, children }: SlotProps) {
  return (
    <Field
      label={label}
      required={node.required}
      aside={node.deprecated ? 'deprecated' : undefined}
      // What is true of the field now is on the page; what it is for is behind the mark beside its label.
      help={status}
      info={
        info === undefined ? node.description : [node.description, info].filter(Boolean).join(' · ')
      }
      message={message}
      lane
      mark={
        secret === true
          ? {
              icon: 'lock',
              label: 'Secret',
              detail: `Its value is never shown.${node.withheld ? ' Leave it empty to keep it.' : ''}`,
            }
          : undefined
      }
    >
      {children}
    </Field>
  );
}

type LeafProps = {
  readonly node: FieldNode;
  readonly label: string;
  readonly path: FormPath;
  readonly value: SchemaFormValue | undefined;
  readonly original: SchemaFormValue | undefined;
  /** The field is an element of a list: clearing it leaves the element, empty. */
  readonly element: boolean;
  readonly sentence: string | undefined;
  readonly held: Pending | undefined;
  readonly state: SecretState | undefined;
  readonly actions: Actions;
};

/** The control of a field, described also by the element of `by`. */
function Described({
  by,
  children,
}: {
  readonly by: string | undefined;
  readonly children: ReactNode;
}) {
  const field = useContext(FieldContext);
  const context = useMemo(
    () =>
      field && {
        ...field,
        describedBy: [field.describedBy, by].filter(Boolean).join(' ') || undefined,
      },
    [field, by],
  );
  return <FieldContext.Provider value={context}>{children}</FieldContext.Provider>;
}

/** A plain yes or no. With a default the switch shows what the server uses until it is pressed; without one, neither answer is claimed. */
function YesNo({
  node,
  label,
  path,
  value,
  element,
  message,
  actions,
}: Pick<LeafProps, 'node' | 'label' | 'path' | 'value' | 'element' | 'actions'> & {
  readonly message: FieldMessage | undefined;
}) {
  const formWord = useContext(UnsetLabel);
  const live = useContext(Live)?.[pointerOf(path)];
  const unsetLabel = live?.unset ?? formWord;
  const status = live?.status;
  const fallback =
    node.placeholder === 'true' ? true : node.placeholder === 'false' ? false : undefined;
  const optional = !node.required && !element;
  // With a default the switch shows it until it is pressed. In a form whose unset value has a word (`unsetLabel`), nothing is sent for it then, and pressing back to the default takes it out of the draft again.
  if (fallback !== undefined) {
    return (
      <Slot node={node} label={label} message={message} status={status}>
        <Toggle
          checked={typeof value === 'boolean' ? value : fallback}
          onCheckedChange={(next) => {
            actions.set(
              path,
              next === fallback && optional && unsetLabel !== undefined ? REMOVE : next,
            );
          }}
        />
      </Slot>
    );
  }

  const options: SegmentedOption[] = [
    ...(optional ? [{ value: '', label: unsetLabel ?? 'Not set' }] : []),
    { value: 'true', label: 'On' },
    { value: 'false', label: 'Off' },
  ];
  return (
    <Slot node={node} label={label} message={message} status={status}>
      <SegmentedControl
        label={label}
        options={options}
        value={typeof value === 'boolean' ? String(value) : ''}
        onValueChange={(next) => {
          actions.set(path, next === '' ? REMOVE : next === 'true');
        }}
      />
    </Slot>
  );
}

/** A whole number that the draft keeps as its text: a field with steppers, and a slider under it where the bounds are near and there is a number to show. */
function Numeral({
  node,
  label,
  path,
  value,
  element,
  message,
  actions,
  placeholder,
}: Pick<LeafProps, 'node' | 'label' | 'path' | 'value' | 'element' | 'actions'> & {
  readonly message: FieldMessage | undefined;
  readonly placeholder: string | undefined;
}) {
  const text = typeof value === 'string' ? value : '';
  const live = useContext(Live)?.[pointerOf(path)];
  const { minimum, maximum } = boundsNow(node, live);
  const typed = /^-?\d+$/.test(text) ? Number(text) : undefined;
  // An end that only the scale has is set once and only grows, so that the thumb stays where a hand holds it.
  const [reached, setReached] = useState<number>();
  const { scale, open, marks, told } = scaleOf({ minimum, maximum }, live, typed, reached);
  if (open && scale.max !== reached) {
    setReached(scale.max);
  }

  const toldId = useId();
  // In a form whose unset value has a word, an empty number shows the default itself: a number is too narrow for both.
  const stated = useContext(UnsetLabel) === undefined ? undefined : node.placeholder;
  const input = (
    <NumberInput
      value={text}
      min={minimum}
      max={maximum}
      placeholder={stated !== undefined && value === undefined ? stated : placeholder}
      start={live?.start ?? node.placeholder}
      invalid={message !== undefined}
      onValueChange={(next) => {
        actions.set(path, next === '' && !element ? REMOVE : next);
      }}
      onEnter={actions.submit}
    />
  );
  const field = <Described by={told && toldId}>{input}</Described>;
  return (
    // What stands is a mark where there is a slider to put it on: the field's line then says only that a number is outside the bounds.
    <Slot
      node={node}
      label={label}
      message={message}
      status={statusAt(told ? { ...live, status: undefined } : live, value)}
      info={told && live?.note}
    >
      {/* The field keeps its place whether or not a slider stands under it: bounds that come or go never mount it again. */}
      <div className={styles.numeral}>
        {field}
        {told ? (
          <span id={toldId} hidden>
            {told}
          </span>
        ) : null}
        {scale === undefined ? null : (
          // Its room is kept while there is nothing to show, so that the first number moves nothing. It is named by itself: the field's label names the number.
          <div className={styles.slider}>
            {typed === undefined ? null : (
              <FieldContext.Provider value={undefined}>
                <Slider
                  label={label}
                  value={typed}
                  min={scale.min}
                  max={scale.max}
                  marks={marks}
                  onValueChange={(next) => {
                    actions.set(path, String(next));
                  }}
                />
              </FieldContext.Provider>
            )}
          </div>
        )}
      </div>
    </Slot>
  );
}

function Leaf({
  node,
  label,
  path,
  value,
  original,
  element,
  sentence,
  held,
  state,
  actions,
}: LeafProps) {
  const formWord = useContext(UnsetLabel);
  const live = useContext(Live)?.[pointerOf(path)];
  const unsetLabel = live?.unset ?? formWord;
  const status = live?.status;
  const message = messageOf(sentence);
  // An optional field that has a value can be taken away: an empty text is a value, so emptying a field does not.
  const unset =
    !node.required && !element && value !== undefined ? (
      <div className={styles.fieldActions} data-ov-part="field-actions">
        <IconButton
          size="row"
          variant="ghost"
          icon="close"
          label={`Unset ${label}`}
          onClick={() => {
            actions.unset(path);
          }}
        />
      </div>
    ) : null;
  // An element of a list that is empty is not left out, and is asked for: only a default it states is said of it.
  const stated =
    node.placeholder === undefined || unsetLabel === undefined
      ? node.placeholder
      : `${unsetLabel} (${node.placeholder})`;
  const blank =
    stated ??
    (element || (node.required && unsetLabel !== undefined)
      ? undefined
      : (unsetLabel ?? 'Not set'));
  // A field whose empty state has its own word says it also once its text is taken out.
  const placeholder =
    value === undefined || (value === '' && live?.unset !== undefined) ? blank : undefined;

  switch (node.control) {
    case 'secret': {
      // Its value is given to no part of the document: the input holds only what is typed, and says whether the caller's draft held one.
      const saved = typeof original === 'string';
      return (
        <>
          <Slot node={node} label={label} message={message} status={status} secret>
            <SecretInput
              presence={saved && state !== 'cleared' ? 'set' : 'unset'}
              // A null is no value and is given to the form: it alone is known to be empty.
              unsetLabel={node.withheld && original !== null ? 'Unchanged' : undefined}
              changed={state === 'typed'}
              invalid={message !== undefined}
              onValueChange={(text) => {
                actions.secret(path, text);
              }}
              onRevert={() => {
                actions.revert(path);
              }}
              onCommit={actions.submit}
            />
          </Slot>
          {saved ? (
            <div className={styles.fieldActions} data-ov-part="field-actions">
              {state === 'cleared' ? (
                <IconButton
                  size="row"
                  variant="ghost"
                  icon="undo"
                  label={`Keep saved ${label}`}
                  onClick={() => {
                    actions.revert(path);
                  }}
                />
              ) : (
                <IconButton
                  size="row"
                  variant="ghost"
                  icon="eraser"
                  label={`Clear saved ${label}`}
                  onClick={() => {
                    actions.clear(path, node.required && node.nullable ? null : REMOVE);
                  }}
                />
              )}
            </div>
          ) : null}
        </>
      );
    }

    case 'number': {
      const text = held?.text ?? (typeof value === 'number' ? numberText(value) : '');
      return (
        <Slot node={node} label={label} message={message} status={statusAt(live, value)}>
          <NumberInput
            value={text}
            placeholder={stated}
            start={live?.start ?? node.placeholder}
            invalid={message !== undefined}
            onValueChange={(next) => {
              actions.number(path, node.integer, next, element);
            }}
          />
        </Slot>
      );
    }

    case 'choice': {
      if (node.boolean) {
        return (
          <>
            <YesNo
              node={node}
              label={label}
              path={path}
              value={value}
              element={element}
              message={message}
              actions={actions}
            />
            {node.placeholder === undefined || unsetLabel !== undefined ? null : unset}
          </>
        );
      }

      const choices = node.choices ?? [];
      const at = choices.findIndex((choice) => Object.is(choice.value, value));
      const word = unsetLabel ?? 'Not set';
      const none: SelectOption = {
        value: '',
        label: node.placeholder === undefined ? word : `${word} (${node.placeholder})`,
      };
      // An element of a list has no way back to nothing: it goes with Remove.
      const optional = !node.required && !element;
      const options: SelectOption[] = [
        ...(optional ? [none] : []),
        ...choices.map((choice, index) => ({ value: String(index), label: choice.label })),
      ];
      return (
        <Slot node={node} label={label} message={message} status={status}>
          <Select
            value={at < 0 ? '' : String(at)}
            options={options}
            placeholder={optional ? undefined : 'Choose…'}
            invalid={message !== undefined}
            onValueChange={(next) => {
              const chosen = next === '' ? undefined : choices[Number(next)];
              actions.set(path, chosen === undefined ? REMOVE : chosen.value);
            }}
          />
        </Slot>
      );
    }

    case 'text': {
      if (node.numeral) {
        return (
          <Numeral
            node={node}
            label={label}
            path={path}
            value={value}
            element={element}
            message={message}
            actions={actions}
            placeholder={blank}
          />
        );
      }

      const text = typeof value === 'string' ? value : '';
      const edit = (next: string) => {
        actions.set(path, next);
      };

      return (
        <>
          <Slot node={node} label={label} message={message} status={status}>
            {node.oneLine ? (
              <TextArea
                rows={text.includes('\n') ? 4 : 1}
                enterCommits
                value={text}
                placeholder={placeholder}
                invalid={message !== undefined}
                onValueChange={edit}
                onCommit={actions.submit}
              />
            ) : node.multiline || text.includes('\n') ? (
              <TextArea
                value={text}
                placeholder={placeholder}
                invalid={message !== undefined}
                onValueChange={edit}
                onCommit={actions.submit}
              />
            ) : (
              <TextInput
                value={text}
                placeholder={placeholder}
                invalid={message !== undefined}
                onValueChange={edit}
                onCommit={actions.submit}
              />
            )}
          </Slot>
          {unset}
        </>
      );
    }

    case 'json': {
      const text = held?.text ?? (value === undefined ? '' : jsonText(value));
      return (
        <>
          <Slot node={node} label={label} message={message} status={status}>
            <TextArea
              value={text}
              placeholder={placeholder}
              invalid={message !== undefined}
              onValueChange={(next) => {
                actions.json(path, next, element);
              }}
              onCommit={actions.submit}
            />
          </Slot>
          {unset}
        </>
      );
    }

    // A row hands these to their own parts, not to a leaf.
    case 'group':
    case 'list':
    case 'unsupported':
      return null;
  }
}

type UnsupportedProps = {
  readonly label: string;
  readonly reason: string;
  readonly required: boolean;
  readonly message: string | undefined;
};

function Unsupported({ label, reason, required, message }: UnsupportedProps) {
  return (
    <div className={styles.unsupported} role="group" aria-label={label} data-ov-part="unsupported">
      <span className={styles.name}>
        {label}
        {required ? <span aria-hidden="true"> *</span> : null}
      </span>
      <span className={styles.reason}>{`Not edited here. ${reason}`}</span>
      {message === undefined ? null : (
        <span className={styles.message} role="alert">
          {`Error: ${message}`}
        </span>
      )}
    </div>
  );
}

type FrameProps = {
  readonly node: FieldNode;
  readonly label: string;
  readonly children: ReactNode;
  readonly message: string | undefined;
  /** The Unset command of an optional object or list that is there. */
  readonly onUnset?: (() => void) | undefined;
};

/** The Remove of the list element that is being drawn, for a group to draw on the line of its name: any other element has it beside it. */
const Removal = createContext<ReactNode>(undefined);

/** Whether a row is drawn as a group with its name on a line of its own. */
const framed = (node: FieldNode, value: SchemaFormValue | undefined): boolean =>
  (node.control === 'group' || (node.control === 'list' && node.item !== undefined)) &&
  fitsNode(node, value);

function Frame({ node, label, children, message, onUnset }: FrameProps) {
  const remove = useContext(Removal);
  const text = node.description;
  const noteId = useId();
  return (
    <fieldset
      className={styles.group}
      data-ov-part="group"
      aria-label={label}
      aria-describedby={text === undefined ? undefined : noteId}
    >
      <legend className={styles.legend}>
        {label}
        {node.required ? <span aria-hidden="true"> *</span> : null}
        {node.deprecated ? <span className={styles.aside}> deprecated</span> : null}
        {text === undefined ? null : <Badge icon="info" label={`About ${label}`} detail={text} />}
        {onUnset === undefined ? null : (
          <IconButton
            size="row"
            variant="ghost"
            icon="close"
            label={`Unset ${label}`}
            onClick={onUnset}
          />
        )}
        {remove === undefined ? null : <span className={styles.removes}>{remove}</span>}
      </legend>
      {text === undefined ? null : (
        <span id={noteId} hidden>
          {text}
        </span>
      )}
      {message === undefined ? null : (
        <p className={styles.message} role="alert">
          {`Error: ${message}`}
        </p>
      )}
      <Removal value={undefined}>{children}</Removal>
    </fieldset>
  );
}

type MembersProps = {
  readonly row: Shared;
  readonly path: FormPath;
  readonly label: string;
  readonly named: readonly string[];
  readonly extra: FieldNode;
  readonly value: SchemaFormValue | undefined;
  readonly original: SchemaFormValue | undefined;
};

/** The members by name of an object: a row of a name and a value for each, with Remove, and Add after them. */
function MemberRows({ row: shared, path, label, named, extra, value, original }: MembersProps) {
  const pointer = pointerOf(path);
  const rows = rowsOf(shared.members, pointer, named, value);
  const { actions } = shared;
  return (
    <>
      {rows.map((member, index) => {
        const name = `${label} member ${String(index + 1)}`;
        const problem = shared.names.get(`${pointer}#${member.id}`);
        const usable = nameProblem(rows, index, named) === undefined;
        return (
          <div key={member.id} className={styles.element} data-ov-part="member">
            <div className={styles.elementBody}>
              <Field label={`${name} name`} required message={messageOf(problem)} lane>
                <TextInput
                  value={member.key}
                  invalid={problem !== undefined}
                  onValueChange={(key) => {
                    actions.renameMember(path, named, index, key);
                  }}
                  onCommit={actions.submit}
                />
              </Field>
              {usable ? (
                <Row
                  node={extra}
                  label={`${name} value`}
                  parent={path}
                  segment={member.key}
                  value={memberAt(value, member.key)}
                  original={memberAt(original, member.key)}
                  member
                  problems={shared.problems}
                  errors={shared.errors}
                  pending={shared.pending}
                  secrets={shared.secrets}
                  rows={shared.rows}
                  members={shared.members}
                  names={shared.names}
                  hidden={shared.hidden}
                  room={shared.room}
                  actions={actions}
                />
              ) : (
                <p className={styles.help}>Name the member to enter its value.</p>
              )}
            </div>
            <IconButton
              size="row"
              variant="ghost"
              icon="trash"
              label={`Remove ${name}`}
              onClick={() => {
                actions.removeMember(path, named, index);
              }}
            />
          </div>
        );
      })}
      <div className={styles.add}>
        <Button
          icon="plus"
          disabledReason={shared.room < 2 ? 'The form draws as many fields as it can.' : undefined}
          onClick={() => {
            actions.addMember(path, named);
          }}
        >
          {`Add ${label} member`}
        </Button>
      </div>
    </>
  );
}

/** The field, group or list of a row. */
function drawn(props: RowProps, path: FormPath, pointer: string) {
  const { node, value, original, hidden, problems, errors } = props;
  const sentence = problems.get(pointer) ?? errors.get(pointer);
  const element = typeof props.segment === 'number' || props.member === true;
  // An optional object or list that is there can be taken away; a required one is always sent.
  const unset =
    !node.required && !element && value !== undefined
      ? () => {
          props.actions.unset(path);
        }
      : undefined;
  if (node.control === 'unsupported') {
    return (
      <Unsupported
        label={props.label}
        reason={node.reason ?? 'It is not one the form can edit.'}
        required={node.required}
        message={sentence}
      />
    );
  }

  if (!fitsNode(node, value)) {
    return (
      <Unsupported
        label={props.label}
        reason="Its current value is not what the schema says it is."
        required={node.required}
        message={sentence}
      />
    );
  }

  if (node.control === 'group') {
    return (
      <Frame node={node} label={props.label} message={sentence} onUnset={unset}>
        {node.kids
          .filter((kid) => !hidden.has(kid.id))
          .map((kid) => (
            <Row
              key={kid.id}
              node={kid}
              label={kid.label}
              parent={path}
              segment={kid.name ?? ''}
              value={memberAt(value, kid.name ?? '')}
              original={memberAt(original, kid.name ?? '')}
              problems={props.problems}
              errors={props.errors}
              pending={props.pending}
              secrets={props.secrets}
              rows={props.rows}
              members={props.members}
              names={props.names}
              hidden={hidden}
              room={props.room}
              actions={props.actions}
            />
          ))}
        {node.extra === undefined ? null : (
          <MemberRows
            row={props}
            path={path}
            label={props.label}
            named={node.named}
            extra={node.extra}
            value={value}
            original={original}
          />
        )}
      </Frame>
    );
  }

  if (node.control === 'list' && node.item !== undefined) {
    return <ListRow row={props} path={path} item={node.item} message={sentence} onUnset={unset} />;
  }

  return (
    <div className={styles.at} data-ov-at={pointer}>
      <Leaf
        node={node}
        label={props.label}
        path={path}
        value={value}
        original={original}
        element={element}
        sentence={sentence}
        held={props.pending.get(pointer)}
        state={props.secrets.get(pointer)}
        actions={props.actions}
      />
    </div>
  );
}

const Row = memo(function Row(props: RowProps) {
  const path = useMemo(() => [...props.parent, props.segment], [props.parent, props.segment]);
  const pointer = pointerOf(path);
  const said = useContext(Notes)?.[pointer];
  const row = drawn(props, path, pointer);
  // What the caller says of it stands under it, in the track of its control.
  return said === undefined ? (
    row
  ) : (
    <>
      {row}
      <div className={styles.note} data-ov-at={pointer}>
        {said}
      </div>
    </>
  );
});

type ListProps = {
  readonly row: RowProps;
  readonly path: FormPath;
  readonly item: FieldNode;
  readonly message: string | undefined;
  readonly onUnset: (() => void) | undefined;
};

function ListRow({ row: shared, path, item, message, onUnset }: ListProps) {
  const { node, label, value, original } = shared;
  const elements = Array.isArray(value) ? (value as readonly SchemaFormValue[]) : EMPTY_LIST;
  const originals = Array.isArray(original) ? (original as readonly SchemaFormValue[]) : EMPTY_LIST;
  const ids = idsOf(shared.rows, pointerOf(path), elements.length);
  const { actions } = shared;
  return (
    <Frame node={node} label={label} message={message} onUnset={onUnset}>
      {elements.map((element, index) => {
        const name =
          item.label === ''
            ? `${label} ${String(index + 1)}`
            : `${item.label} ${String(index + 1)}`;
        const heading = framed(item, element);
        const remove = (
          <IconButton
            size="row"
            variant="ghost"
            icon="trash"
            label={`Remove ${name}`}
            onClick={() => {
              actions.remove(path, index, elements.length);
            }}
          />
        );
        return (
          // An element keeps its identity when one before it is removed, so that its controls (a secret's typed text among them) go with it.
          <div key={ids[index]} className={styles.element} data-ov-part="element">
            <div className={styles.elementBody}>
              <Removal value={heading ? remove : undefined}>
                <Row
                  node={item}
                  label={name}
                  parent={path}
                  segment={index}
                  value={element}
                  original={originals[index]}
                  problems={shared.problems}
                  errors={shared.errors}
                  pending={shared.pending}
                  secrets={shared.secrets}
                  rows={shared.rows}
                  members={shared.members}
                  names={shared.names}
                  hidden={shared.hidden}
                  room={shared.room}
                  actions={actions}
                />
              </Removal>
            </div>
            {heading ? null : remove}
          </div>
        );
      })}
      <div className={styles.add}>
        <Button
          icon="plus"
          disabledReason={
            shared.room < item.weight ? 'The form draws as many fields as it can.' : undefined
          }
          onClick={() => {
            actions.add(path, item, elements.length);
          }}
        >
          {`Add ${label}`}
        </Button>
      </div>
    </Frame>
  );
}

/** What the form keeps between changes, beside the draft the caller holds. */
type Local = {
  /** The draft this form last handed out: a draft that is not it was replaced by the caller, and starts everything over. */
  readonly seen: SchemaFormObject;
  /** The draft as the caller gave it: what the changes of a submit are measured from. */
  readonly original: SchemaFormObject;
  /** The same, with each list element the person removed taken out, so that its places match the rows': what a secret has and goes back to. */
  readonly aligned: SchemaFormObject;
  readonly pending: ReadonlyMap<string, Pending>;
  readonly secrets: ReadonlyMap<string, SecretState>;
  readonly rows: ReadonlyMap<string, readonly string[]>;
  /** The lists the person added an element to or removed one from: each is one change of the whole list. */
  readonly structural: ReadonlySet<string>;
  readonly members: ReadonlyMap<string, Members>;
  /** The caller's errors these were made from, and the errors moved with the rows. */
  readonly source: ErrorList;
  readonly errors: ReadonlyMap<string, string>;
  /** The next identity of an element. */
  readonly next: number;
};

const fresh = (draft: SchemaFormObject, errors: ErrorList, next: number): Local => ({
  seen: draft,
  original: draft,
  aligned: draft,
  pending: NO_PENDING,
  secrets: NO_SECRETS,
  rows: NO_ROWS,
  structural: NO_STRUCTURE,
  members: NO_MEMBERS,
  source: errors,
  errors: errors.byPointer,
  next,
});

/** The keys of a map or a set, moved as the removal of element `index` of the list at `list` moves them. */
function shiftMap<V>(
  entries: ReadonlyMap<string, V>,
  list: string,
  index: number,
): ReadonlyMap<string, V> {
  const out = new Map<string, V>();
  for (const [key, value] of entries) {
    const moved = shiftedPointer(key, list, index);
    if (moved !== undefined) {
      out.set(moved, value);
    }
  }

  return out;
}

function shiftSet(entries: ReadonlySet<string>, list: string, index: number): ReadonlySet<string> {
  return new Set(
    [...entries].flatMap((key) => {
      const moved = shiftedPointer(key, list, index);
      return moved === undefined ? [] : [moved];
    }),
  );
}

type BodyProps = Omit<
  SchemaFormProps,
  'fields' | 'value' | 'errors' | 'unsetLabel' | 'secretsWithheld' | 'live' | 'notes'
> & { readonly model: FormModel; readonly draft: SchemaFormObject; readonly errors: ErrorList };

function Body({
  label,
  model,
  draft,
  errors,
  fill,
  onValueChange,
  onSubmit,
  submit,
  cancel,
  enterSubmits = true,
  ...rest
}: BodyProps) {
  const notes = useContext(Notes);
  const [stored, setLocal] = useState<Local>(() => fresh(draft, errors, 0));
  const [tried, setTried] = useState(false);
  const [attempts, setAttempts] = useState(0);
  const form = useRef<HTMLFormElement>(null);

  // A draft the caller replaced (not one this form made, which `seen` holds) starts everything over; new errors from the caller replace the ones moved with the rows.
  let local = stored;
  if (stored.seen !== draft) {
    local = fresh(draft, errors, stored.next);
  } else if (stored.source !== errors) {
    local = { ...stored, source: errors, errors: errors.byPointer };
  }

  if (local !== stored) {
    setLocal(local);
  }

  const { pending } = local;
  const shape = shapeOf(model, draft);
  const hidden = useMemo(() => hiddenOf(model, shape), [model, shape]);
  // The budget is asked first, with work bounded by it: past it nothing else walks the fields, which are not drawn. The member rows that hold no member of the
  // draft are drawn too, and count.
  const loose = useMemo(() => looseControls(local.members), [local.members]);
  const count = useMemo(
    () => loose + controlsOf(model, draft, hidden, SCHEMA_FORM_BUDGETS.controls - loose),
    [loose, model, draft, hidden],
  );
  const over = count > SCHEMA_FORM_BUDGETS.controls;
  // Before a submit was tried, and with no number text held, the required marks say all there is to say: the problems are not made again for each change.
  const watched = tried || pending.size > 0 ? draft : EMPTY_OBJECT;
  const placed = useMemo(
    () =>
      over || (local.errors.size === 0 && local.members.size === 0 && notes === undefined)
        ? undefined
        : placedOf(model, draft, hidden),
    [over, local.errors, local.members, notes, model, draft, hidden],
  );
  const problems = useMemo(() => {
    if (over) {
      return NO_PROBLEMS;
    }

    const found = problemsOf(model, watched, hidden, pending, tried);
    if (!tried || local.members.size === 0) {
      return found;
    }

    return new Map([...emptyMembers(local.members, placed, draft), ...found]);
  }, [over, model, watched, hidden, pending, tried, local.members, placed, draft]);
  const names = useMemo(
    () => (local.members.size === 0 ? NO_PROBLEMS : namesOf(local.members, placed, tried)),
    [local.members, placed, tried],
  );
  const unplaced = useMemo(
    () =>
      placed === undefined ? [] : [...local.errors].filter(([pointer]) => !placed.has(pointer)),
    [local.errors, placed],
  );

  const latest = useRef({ draft, local, onValueChange, onSubmit, submit, model, hidden });
  useLayoutEffect(() => {
    latest.current = { draft, local, onValueChange, onSubmit, submit, model, hidden };
  });

  const emit = useCallback(
    (next: SchemaFormObject, patch: Partial<Omit<Local, 'seen' | 'original' | 'source'>>) => {
      const now = latest.current;
      const changed = (Object.keys(patch) as Array<keyof typeof patch>).some(
        (key) => patch[key] !== now.local[key],
      );
      if (next === now.draft && !changed) {
        return;
      }

      setLocal({ ...now.local, ...patch, seen: next });
      if (next !== now.draft) {
        now.onValueChange(next);
      }
    },
    [],
  );

  // The one gate of a submit: the command, Enter in a field, and Enter on the command all come here.
  const attempt = useCallback(() => {
    const now = latest.current;
    if (now.submit?.disabledReason !== undefined || now.submit?.busy === true) {
      return;
    }

    const { members } = now.local;
    const visible = members.size === 0 ? undefined : placedOf(now.model, now.draft, now.hidden);
    if (
      problemsOf(now.model, now.draft, now.hidden, now.local.pending, true).size > 0 ||
      (members.size > 0 &&
        (namesOf(members, visible, true).size > 0 ||
          emptyMembers(members, visible, now.draft).size > 0))
    ) {
      setTried(true);
      setAttempts((times) => times + 1);
      return;
    }

    now.onSubmit?.({
      value: now.draft,
      changes: changesOf(
        now.model,
        now.local.original,
        now.draft,
        now.hidden,
        now.local.structural,
      ),
    });
  }, []);

  // The fields the person changed, and what `fill` put into each of the others.
  const edited = useRef(new Set<string>());
  const filled = useRef(new Map<string, SchemaFormValue>());
  // Both are of one draft of the caller's: one that replaces it starts them over, and takes what stands again.
  const filledFor = useRef(local.original);
  const selecting = useRef(false);
  useLayoutEffect(() => {
    if (
      selecting.current &&
      (document.activeElement instanceof HTMLInputElement ||
        document.activeElement instanceof HTMLTextAreaElement)
    ) {
      selecting.current = false;
      document.activeElement.select();
    }
  }, [draft]);
  useLayoutEffect(() => {
    if (filledFor.current !== local.original) {
      filledFor.current = local.original;
      edited.current.clear();
      filled.current.clear();
    }

    if (fill === undefined && filled.current.size === 0) {
      return;
    }

    let next = latest.current.draft;
    // The field with the focus is in use: nothing is written over what it shows. An empty one is filled (a form opens with the focus on its first field), and its
    // text is then selected, so that what the person types takes its place.
    const focused =
      form.current?.contains(document.activeElement) === true
        ? fieldOf(document.activeElement)
        : undefined;
    for (const pointer of new Set([...filled.current.keys(), ...Object.keys(fill ?? {})])) {
      const path = pathIn(next, pointer);
      const stands = readAt(next, path);
      if (
        edited.current.has(pointer) ||
        stands !== filled.current.get(pointer) ||
        (pointer === focused && stands !== undefined)
      ) {
        continue;
      }

      if (pointer === focused) {
        selecting.current = true;
      }

      const value = fill?.[pointer];
      if (value === undefined) {
        filled.current.delete(pointer);
      } else {
        filled.current.set(pointer, value);
      }

      next = change(next, path, value ?? REMOVE);
    }

    emit(next, {});
  }, [fill, local.original, emit]);

  const actions = useMemo<Actions>(() => {
    const marked = (
      path: FormPath,
      state: SecretState | undefined,
    ): ReadonlyMap<string, SecretState> => {
      const { secrets } = latest.current.local;
      const key = pointerOf(path);
      if (secrets.get(key) === state) {
        return secrets;
      }

      const next = new Map(secrets);
      if (state === undefined) {
        next.delete(key);
      } else {
        next.set(key, state);
      }

      return next;
    };

    const revert = (path: FormPath) => {
      const { draft: current, local: kept } = latest.current;
      // Absent goes back to absent, and a supplied null to null.
      const before = readAt(kept.aligned, path);
      emit(change(current, path, before === undefined ? REMOVE : before), {
        secrets: marked(path, undefined),
      });
    };

    /**
     * The members by name of the object at `path` after its rows change from `before` to `after` (the same rows, by id, with one renamed, added or removed). A row
     * whose name can be used holds its value in the draft; one whose name cannot keeps its value aside until it can. An object the caller's draft did not have,
     * left with nothing in it, is absent again.
     */
    const reshape = (
      path: FormPath,
      named: readonly string[],
      before: readonly MemberRow[],
      after: readonly MemberRow[],
    ) => {
      const { draft: current, local: kept } = latest.current;
      const object = path.length === 0 ? current : readAt(current, path);
      const values = new Map(
        before.map((row, index) => [
          row.id,
          nameProblem(before, index, named) === undefined ? readAt(object, [row.key]) : row.held,
        ]),
      );
      const entries: Array<readonly [string, SchemaFormValue]> = [];
      const rows = after.map((row, index) => {
        const held = values.get(row.id);
        if (nameProblem(after, index, named) !== undefined) {
          return { ...row, held };
        }

        if (held !== undefined) {
          entries.push([row.key, held]);
        }

        return { ...row, held: undefined };
      });
      const pointer = pointerOf(path);
      const members = new Map(kept.members).set(pointer, { named, rows });
      // The text of a JSON or number value follows its row to the row's name.
      const pending = new Map(kept.pending);
      before.forEach((row, index) => {
        const moved = after.find((other) => other.id === row.id);
        const from = pointerOf([...path, row.key]);
        const text = pending.get(from);
        if (text !== undefined && moved?.key !== row.key) {
          pending.delete(from);
          if (
            moved !== undefined &&
            nameProblem(after, after.indexOf(moved), named) === undefined &&
            nameProblem(before, index, named) === undefined
          ) {
            pending.set(pointerOf([...path, moved.key]), text);
          }
        }
      });

      const rebuilt = withExtras(object, named, entries);
      let next: SchemaFormObject;
      if (path.length === 0) {
        next = rebuilt;
      } else {
        // An element of a list stays, empty: it goes only with its Remove.
        const empty =
          Object.keys(rebuilt).length === 0 &&
          typeof path.at(-1) === 'string' &&
          readAt(kept.original, path) === undefined;
        next = empty
          ? change(current, path, REMOVE)
          : object === undefined && entries.length === 0
            ? current
            : change(current, path, rebuilt);
      }

      emit(next, { members, pending });
    };

    return {
      set: (path, value) => {
        edited.current.add(pointerOf(path));
        const { draft: current, local: kept } = latest.current;
        emit(change(current, path, value), { pending: withoutKey(kept.pending, pointerOf(path)) });
      },
      unset: (path) => {
        const { draft: current, local: kept } = latest.current;
        const pointer = pointerOf(path);
        edited.current.add(pointer);
        emit(change(current, path, REMOVE), {
          pending: withoutUnder(kept.pending, pointer),
          secrets: withoutUnder(kept.secrets, pointer),
          rows: withoutUnder(kept.rows, pointer),
          members: withoutUnder(kept.members, pointer),
          errors: withoutUnder(kept.errors, pointer),
        });
      },
      number: (path, integer, text, element) => {
        const { draft: current, local: kept } = latest.current;
        const key = pointerOf(path);
        edited.current.add(key);
        if (text.trim() === '' && !element) {
          emit(change(current, path, REMOVE), { pending: withoutKey(kept.pending, key) });
          return;
        }

        const parsed = parseNumber(text, integer);
        if ('value' in parsed) {
          // The draft holds the number; the field keeps the text while it says more than the number does (`1.` on the way to `1.5`).
          const pending =
            text === numberText(parsed.value)
              ? withoutKey(kept.pending, key)
              : new Map(kept.pending).set(key, { text, message: undefined });
          emit(change(current, path, parsed.value), { pending });
        } else {
          // The text is not a number the form can keep: the draft keeps what it had, and the field says so until the text is one.
          emit(current, {
            pending: new Map(kept.pending).set(key, { text, message: parsed.message }),
          });
        }
      },
      secret: (path, text) => {
        if (text === '') {
          revert(path);
          return;
        }

        emit(change(latest.current.draft, path, text), { secrets: marked(path, 'typed') });
      },
      revert,
      clear: (path, value) => {
        emit(change(latest.current.draft, path, value), { secrets: marked(path, 'cleared') });
      },
      json: (path, text, element) => {
        const { draft: current, local: kept } = latest.current;
        const key = pointerOf(path);
        if (text.trim() === '') {
          if (element) {
            emit(current, {
              pending: new Map(kept.pending).set(key, { text, message: 'Enter a JSON value.' }),
            });
          } else {
            emit(change(current, path, REMOVE), { pending: withoutKey(kept.pending, key) });
          }

          return;
        }

        const parsed = parseJson(text);
        if ('value' in parsed) {
          // The draft holds the value; the field keeps the text as it was typed.
          const pending =
            text === jsonText(parsed.value)
              ? withoutKey(kept.pending, key)
              : new Map(kept.pending).set(key, { text, message: undefined });
          emit(change(current, path, parsed.value), { pending });
        } else {
          emit(current, {
            pending: new Map(kept.pending).set(key, { text, message: parsed.message }),
          });
        }
      },
      addMember: (path, named) => {
        const { draft: current, local: kept } = latest.current;
        const rows = rowsOf(
          kept.members,
          pointerOf(path),
          named,
          path.length === 0 ? current : readAt(current, path),
        );
        emit(current, {
          members: new Map(kept.members).set(pointerOf(path), {
            named,
            rows: [...rows, { id: `new${String(kept.next)}`, key: '', held: undefined }],
          }),
          next: kept.next + 1,
        });
      },
      renameMember: (path, named, index, key) => {
        const { draft: current, local: kept } = latest.current;
        const rows = rowsOf(
          kept.members,
          pointerOf(path),
          named,
          path.length === 0 ? current : readAt(current, path),
        );
        reshape(
          path,
          named,
          rows,
          rows.map((row, at) => (at === index ? { ...row, key } : row)),
        );
      },
      removeMember: (path, named, index) => {
        const { draft: current, local: kept } = latest.current;
        const rows = rowsOf(
          kept.members,
          pointerOf(path),
          named,
          path.length === 0 ? current : readAt(current, path),
        );
        reshape(
          path,
          named,
          rows,
          rows.filter((_, at) => at !== index),
        );
      },
      add: (path, item, length) => {
        const { draft: current, local: kept } = latest.current;
        const list = pointerOf(path);
        const rows = new Map(kept.rows).set(list, [
          ...idsOf(kept.rows, list, length),
          `new${String(kept.next)}`,
        ]);
        // A list that is not in the draft yet starts as a list, as the model says, not as an object of indices.
        const next = Array.isArray(readAt(current, path))
          ? change(current, [...path, length], starter(item))
          : change(current, path, Object.freeze([starter(item)]));
        emit(next, { rows, next: kept.next + 1, structural: new Set(kept.structural).add(list) });
      },
      remove: (path, index, length) => {
        const { draft: current, local: kept } = latest.current;
        const list = pointerOf(path);
        const rows = new Map(shiftMap(kept.rows, list, index)).set(
          list,
          idsOf(kept.rows, list, length).filter((_, at) => at !== index),
        );
        const before = readAt(kept.aligned, path);
        const aligned =
          Array.isArray(before) && index < before.length
            ? change(kept.aligned, [...path, index], REMOVE)
            : kept.aligned;
        // A list emptied of what the person added, which the caller's draft did not have, is absent again: an empty list is not what nobody typed.
        const restored = length === 1 && readAt(kept.original, path) === undefined;
        emit(restored ? change(current, path, REMOVE) : change(current, [...path, index], REMOVE), {
          rows,
          aligned,
          pending: shiftMap(kept.pending, list, index),
          secrets: shiftMap(kept.secrets, list, index),
          structural: new Set(shiftSet(kept.structural, list, index)).add(list),
          members: shiftMap(kept.members, list, index),
          errors: shiftMap(kept.errors, list, index),
        });
      },
      submit: enterSubmits ? attempt : () => undefined,
    };
  }, [emit, attempt, enterSubmits]);

  // A submit that was held back puts the focus on the first field that says why.
  useEffect(() => {
    if (attempts > 0) {
      form.current
        ?.querySelector<HTMLElement>(
          'input[aria-invalid="true"], textarea[aria-invalid="true"], select[aria-invalid="true"]',
        )
        ?.focus();
    }
  }, [attempts]);

  const onFormSubmit = (event: FormEvent) => {
    event.preventDefault();
    attempt();
  };

  if (over) {
    return (
      <Notice
        {...dataAttributes(rest)}
        tone="error"
        title="This object cannot be edited here"
        live="alert"
      >
        {`It needs more than ${String(SCHEMA_FORM_BUDGETS.controls)} fields to be drawn.`}
      </Notice>
    );
  }

  return (
    <form
      {...dataAttributes(rest)}
      ref={form}
      className={styles.form}
      aria-label={label}
      noValidate
      onSubmit={onFormSubmit}
      // A key pressed in a field is an edit, also one that leaves the value as it was.
      onKeyDownCapture={(event) => {
        // Enter is no press of a switch or a choice, which Space turns: it neither changes one nor submits from it.
        if (
          event.key === 'Enter' &&
          (event.target as Element).matches(
            '[role="switch"], [role="radio"], input[type="checkbox"], input[type="radio"]',
          )
        ) {
          event.preventDefault();
        }

        const pointer = NOT_EDITING.has(event.key) ? undefined : fieldOf(event.target);
        if (pointer !== undefined) {
          edited.current.add(pointer);
        }
      }}
    >
      {/* The fields, in the box they ask how narrow the form is. */}
      <div className={styles.body}>
        {unplaced.map(([pointer, sentence]) => (
          <Notice
            key={pointer}
            tone="error"
            live="alert"
            title={pointer === '' ? '(the form)' : clipText(pointer, 120)}
          >
            {sentence}
          </Notice>
        ))}
        {placed === undefined
          ? null
          : Object.entries(notes ?? {}).map(([pointer, said]) =>
              placed.has(pointer) ? null : <div key={pointer}>{said}</div>,
            )}
        {errors.omitted === 0 ? null : (
          <Notice
            tone="warning"
            live="status"
          >{`${String(errors.omitted)} ${errors.omitted === 1 ? 'error' : 'errors'} could not be shown.`}</Notice>
        )}
        {model.nodes
          .filter((node) => !hidden.has(node.id))
          .map((node) => (
            <Row
              key={node.id}
              node={node}
              label={node.label}
              parent={ROOT}
              segment={node.name ?? ''}
              value={readAt(draft, [node.name ?? ''])}
              original={readAt(local.aligned, [node.name ?? ''])}
              problems={problems}
              errors={local.errors}
              pending={pending}
              secrets={local.secrets}
              rows={local.rows}
              members={local.members}
              names={names}
              hidden={hidden}
              room={SCHEMA_FORM_BUDGETS.controls - count}
              actions={actions}
            />
          ))}
        {model.extra === undefined ? null : (
          <MemberRows
            row={{
              problems,
              errors: local.errors,
              pending,
              secrets: local.secrets,
              rows: local.rows,
              members: local.members,
              names,
              hidden,
              room: SCHEMA_FORM_BUDGETS.controls - count,
              actions,
            }}
            path={ROOT}
            label={label}
            named={model.named}
            extra={model.extra}
            value={draft}
            original={local.aligned}
          />
        )}
      </div>
      {submit === undefined && cancel === undefined ? null : (
        <FormActions
          cancel={cancel}
          primary={
            submit === undefined
              ? undefined
              : {
                  label: submit.label,
                  onSelect: attempt,
                  disabledReason: submit.disabledReason,
                  busy: submit.busy,
                }
          }
        />
      )}
      <span className={styles.floor} aria-hidden="true" />
    </form>
  );
}

function withoutKey(held: ReadonlyMap<string, Pending>, key: string): ReadonlyMap<string, Pending> {
  if (!held.has(key)) {
    return held;
  }

  const next = new Map(held);
  next.delete(key);
  return next.size === 0 ? NO_PENDING : next;
}

/**
 * A form drawn from a schema's fields: one control for each writable field (text, number, choice, secret), a group for an object and a list with Add and Remove for an array. The caller owns the draft and the
 * errors; the form keeps no store, makes no call and sends nothing itself: it reports the next draft at every change, and the draft when the person submits.
 *
 * What the caller gives is untrusted (a schema and an object a cluster or a plugin wrote). The form reads the field model, the draft and the errors once each into plain data of its own within `SCHEMA_FORM_BUDGETS`,
 * runs none of their code (a getter is refused) and refuses an inconsistent shape with a sentence, never narrows it. Text a caller wrote is drawn with a control or bidi formatting character as its escape.
 *
 * Read-only fields are not drawn. A write-only field, and every field under it, is a secret: a text is a secret input that shows whether the draft holds a value and never what it is, any other value is not edited here, and its default
 * is never drawn. A secret the caller supplied stays the caller's value until a replacement is typed, and Escape (or emptying the field) goes back to it; a submit lists a secret as changed only when it was replaced, and an error on a
 * secret is drawn as "This value was not accepted.". A default is the placeholder of any other field and is never put in the draft. A conditional field is drawn while one of its conditions holds in the draft, and the value of a field
 * that is not drawn stays in the draft and is never checked. A number is kept as it was typed while the person types it, and one a JavaScript number cannot keep exactly is refused with a sentence, never rounded. The elements of a list
 * keep their identity when one is removed. A field the form cannot edit (an object nobody described, a value of another type than the schema says) says so and is left alone.
 *
 * The model, the draft and the errors are each read once for their identity: pass the same objects until they change. A draft that needs more than `SCHEMA_FORM_BUDGETS.controls` fields drawn is refused with a sentence.
 * Props are closed: no `className`, no `style`; `data-*` passes through to the form.
 * @category Inputs
 * @icon list-checks
 */
export function SchemaForm({
  label,
  fields,
  additional,
  value,
  onValueChange,
  errors,
  notes,
  onSubmit,
  submit,
  cancel,
  enterSubmits,
  unsetLabel,
  secretsWithheld = false,
  live,
  fill,
  ...rest
}: SchemaFormProps) {
  const model = useMemo(
    () => admitModel(fields, undefined, additional, secretsWithheld),
    [fields, additional, secretsWithheld],
  );
  const draft = useMemo(() => admitDraft(value), [value]);
  const list = useMemo(
    () => ('refusal' in model ? NO_ERRORS : redactErrors(model.model, admitErrors(errors))),
    [model, errors],
  );
  if ('refusal' in model) {
    return (
      <Notice {...dataAttributes(rest)} tone="error" title="This form cannot be drawn" live="alert">
        {model.refusal}
      </Notice>
    );
  }

  if ('refusal' in draft) {
    return (
      <Notice
        {...dataAttributes(rest)}
        tone="error"
        title="This object cannot be edited here"
        live="alert"
      >
        {draft.refusal}
      </Notice>
    );
  }

  return (
    <UnsetLabel.Provider value={unsetLabel}>
      <Live.Provider value={live}>
        <Notes.Provider value={notes}>
          <Body
            {...dataAttributes(rest)}
            label={label}
            onValueChange={onValueChange}
            onSubmit={onSubmit}
            submit={submit}
            cancel={cancel}
            enterSubmits={enterSubmits}
            model={model.model}
            draft={draft.draft}
            errors={list}
            fill={fill}
          />
        </Notes.Provider>
      </Live.Provider>
    </UnsetLabel.Provider>
  );
}
