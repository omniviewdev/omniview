import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { Field, type FieldMessage } from '../Field';
import { FormActions, type FormCancel } from '../FormActions';
import { IconButton } from '../IconButton';
import { Notice } from '../Notice';
import { NumberInput } from '../NumberInput';
import { clipText, pointerOf } from '../ObjectTree/model';
import { SecretInput } from '../SecretInput';
import { Select, type SelectOption } from '../Select';
import { TextArea } from '../TextArea';
import { TextInput } from '../TextInput';
import {
  REMOVE,
  admitDraft,
  admitErrors,
  change,
  fitsNode,
  hiddenOf,
  numberText,
  parseNumber,
  placedOf,
  problemsOf,
  readAt,
  shapeOf,
  type ErrorList,
  type Pending,
  type SchemaFormObject,
  type SchemaFormValue,
} from './draft';
import { HELP_AT, admitModel, type FieldNode, type FormModel, type FormPath, type SchemaFormField } from './model';
import styles from './SchemaForm.module.css';

/** What the lane of a field says before it cuts the sentence: 80 characters; the whole sentence is the control's description. */
const LANE_AT = 80;

export type SchemaFormSubmit = {
  /** The label of the command that reports the draft: a verb in sentence case ("Save", "Run"). */
  readonly label: string;
  /** Why the command is unavailable; the form says it as the command's description. */
  readonly disabledReason?: string | undefined;
  /** The caller's own request is in flight. */
  readonly busy?: boolean | undefined;
};

export type SchemaFormProps = {
  /** The accessible name of the form. */
  readonly label: string;
  /** The field model: the fields of the object, in the order they are drawn. Read once; keep it stable until the schema changes. */
  readonly fields: readonly SchemaFormField[];
  /**
   * The draft: an object of JSON data. It is read once into a snapshot the form owns, so pass the draft the form last gave you (or a new one when the caller
   * starts over), not a new copy on every render. Members the fields do not describe are kept.
   */
  readonly value: unknown;
  /** Called with the next draft at every change: a frozen object that shares what did not change with the draft before it. A field that is cleared is no member of it. */
  readonly onValueChange: (value: SchemaFormObject) => void;
  /** What went wrong, by JSON Pointer of the field (`/spec/replicas`); each is drawn on its field, or above the form when no drawn field is there. */
  readonly errors?: Readonly<Record<string, string>> | undefined;
  /** The draft is complete and the person asked to send it: Enter in a text field, or the submit command. Called only when nothing the form can check stands in the way. */
  readonly onSubmit?: ((value: SchemaFormObject) => void) | undefined;
  /** The submit command, in a lane at the end of the form. Without it the form draws none and the caller puts its own. */
  readonly submit?: SchemaFormSubmit | undefined;
  /** The command that leaves without sending anything. */
  readonly cancel?: FormCancel | undefined;
} & DataAttributes;

/** What a row does to the draft. Stable for the life of the form, so that a row that did not change is not drawn again. */
type Actions = {
  readonly set: (path: FormPath, value: SchemaFormValue | typeof REMOVE) => void;
  readonly number: (path: FormPath, integer: boolean, text: string) => void;
  readonly add: (path: FormPath, item: FieldNode, length: number) => void;
  readonly submit: () => void;
};

type Shared = {
  readonly problems: ReadonlyMap<string, string>;
  readonly errors: ReadonlyMap<string, string>;
  readonly pending: ReadonlyMap<string, Pending>;
  readonly hidden: ReadonlySet<number>;
  readonly actions: Actions;
};

type RowProps = Shared & {
  readonly node: FieldNode;
  /** What the row is called: the field's label, or "Port 2" for the second element of the list "Port". */
  readonly label: string;
  readonly parent: FormPath;
  readonly segment: string | number;
  readonly value: SchemaFormValue | undefined;
};

const ROOT: FormPath = Object.freeze([]);
const NO_PENDING: ReadonlyMap<string, Pending> = new Map();
const EMPTY_OBJECT: SchemaFormObject = Object.freeze({});
const EMPTY_LIST: readonly SchemaFormValue[] = Object.freeze([]);

const messageOf = (text: string | undefined): FieldMessage | undefined =>
  text === undefined ? undefined : { kind: 'error', text: clipText(text, LANE_AT), detail: text.length > LANE_AT ? text : undefined };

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
    case 'text':
    case 'secret':
    case 'unsupported':
      return '';
  }
}

function describedBy(node: FieldNode): { readonly help: string | undefined; readonly info: string | undefined } {
  const text = node.description;
  if (text === undefined) {
    return { help: undefined, info: undefined };
  }

  return text.length <= HELP_AT ? { help: text, info: undefined } : { help: undefined, info: text };
}

type SlotProps = {
  readonly node: FieldNode;
  readonly label: string;
  readonly message: FieldMessage | undefined;
  readonly secret?: boolean | undefined;
  readonly children: ReactNode;
};

/** The field around a control: its label, its description and its lane. */
function Slot({ node, label, message, secret, children }: SlotProps) {
  const { help, info } = describedBy(node);
  return (
    <Field
      label={label}
      required={node.required}
      aside={node.deprecated ? 'deprecated' : undefined}
      help={help}
      info={info}
      message={message}
      lane
      mark={secret === true ? { icon: 'lock', label: 'Secret', detail: 'Its value is never shown.' } : undefined}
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
  readonly sentence: string | undefined;
  readonly held: Pending | undefined;
  readonly actions: Actions;
};

function Leaf({ node, label, path, value, sentence, held, actions }: LeafProps) {
  const message = messageOf(sentence);

  switch (node.control) {
    case 'secret':
      return (
        <Slot node={node} label={label} message={message} secret>
          <SecretInput
            presence="unset"
            changed={value !== undefined}
            invalid={message !== undefined}
            onValueChange={(text) => {
              actions.set(path, text === '' ? REMOVE : text);
            }}
            onRevert={() => {
              actions.set(path, REMOVE);
            }}
            onCommit={actions.submit}
          />
        </Slot>
      );
    case 'number': {
      const text = held?.text ?? (typeof value === 'number' ? numberText(value) : '');
      return (
        <Slot node={node} label={label} message={message}>
          <NumberInput
            value={text}
            placeholder={node.placeholder}
            invalid={message !== undefined}
            onValueChange={(next) => {
              actions.number(path, node.integer, next);
            }}
          />
        </Slot>
      );
    }

    case 'choice': {
      const choices = node.choices ?? [];
      const at = choices.findIndex((choice) => choice.value === value);
      const unset: SelectOption = { value: '', label: node.placeholder === undefined ? 'Not set' : `Not set (default: ${node.placeholder})` };
      const options: SelectOption[] = [...(node.required ? [] : [unset]), ...choices.map((choice, index) => ({ value: String(index), label: choice.label }))];
      return (
        <Slot node={node} label={label} message={message}>
          <Select
            value={at < 0 ? '' : String(at)}
            options={options}
            placeholder={node.required ? 'Choose…' : undefined}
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
      const text = typeof value === 'string' ? value : '';
      const edit = (next: string) => {
        actions.set(path, next === '' ? REMOVE : next);
      };

      return (
        <Slot node={node} label={label} message={message}>
          {node.multiline || text.includes('\n') ? (
            <TextArea value={text} placeholder={node.placeholder} invalid={message !== undefined} onValueChange={edit} />
          ) : (
            <TextInput value={text} placeholder={node.placeholder} invalid={message !== undefined} onValueChange={edit} onCommit={actions.submit} />
          )}
        </Slot>
      );
    }

    // A row hands these to their own parts, not to a leaf.
    case 'group':
    case 'list':
    case 'unsupported':
      return null;
  }
}

function Unsupported({ label, reason, required }: { readonly label: string; readonly reason: string; readonly required: boolean }) {
  return (
    <div className={styles.unsupported} role="group" aria-label={label} data-ov-part="unsupported">
      <span className={styles.name}>
        {label}
        {required ? <span aria-hidden="true"> *</span> : null}
      </span>
      <span className={styles.reason}>{`Not edited here. ${reason}`}</span>
    </div>
  );
}

function Frame({ node, label, children, message }: { readonly node: FieldNode; readonly label: string; readonly children: ReactNode; readonly message: string | undefined }) {
  const { help, info } = describedBy(node);
  const text = help ?? info;
  return (
    <fieldset className={styles.group} data-ov-part="group">
      <legend className={styles.legend}>
        {label}
        {node.required ? <span aria-hidden="true"> *</span> : null}
        {node.deprecated ? <span className={styles.aside}> deprecated</span> : null}
      </legend>
      {text === undefined ? null : <p className={styles.help}>{text}</p>}
      {message === undefined ? null : (
        <p className={styles.message} role="alert">
          {`Error: ${message}`}
        </p>
      )}
      {children}
    </fieldset>
  );
}

const Row = memo(function Row(props: RowProps) {
  const { node, value, hidden, problems, errors } = props;
  const path = useMemo(() => [...props.parent, props.segment], [props.parent, props.segment]);
  if (node.control === 'unsupported') {
    return <Unsupported label={props.label} reason={node.reason ?? 'It is not one the form can edit.'} required={node.required} />;
  }

  if (!fitsNode(node, value)) {
    return <Unsupported label={props.label} reason="Its current value is not what the schema says it is." required={node.required} />;
  }

  if (node.control === 'group') {
    const members = value !== null && typeof value === 'object' && !Array.isArray(value) ? (value as SchemaFormObject) : undefined;
    const pointer = pointerOf(path);
    return (
      <Frame node={node} label={props.label} message={problems.get(pointer) ?? errors.get(pointer)}>
        {node.kids
          .filter((kid) => !hidden.has(kid.id))
          .map((kid) => (
            <Row
              key={kid.id}
              node={kid}
              label={kid.label}
              parent={path}
              segment={kid.name ?? ''}
              value={members !== undefined && Object.hasOwn(members, kid.name ?? '') ? members[kid.name ?? ''] : undefined}
              problems={props.problems}
              errors={props.errors}
              pending={props.pending}
              hidden={hidden}
              actions={props.actions}
            />
          ))}
      </Frame>
    );
  }

  if (node.control === 'list' && node.item !== undefined) {
    return (
      <ListRow
        node={node}
        label={props.label}
        value={value}
        path={path}
        item={node.item}
        problems={problems}
        errors={errors}
        pending={props.pending}
        hidden={hidden}
        actions={props.actions}
      />
    );
  }

  const pointer = pointerOf(path);
  return <Leaf node={node} label={props.label} path={path} value={value} sentence={problems.get(pointer) ?? errors.get(pointer)} held={props.pending.get(pointer)} actions={props.actions} />;
});

type ListProps = Shared & {
  readonly node: FieldNode;
  readonly label: string;
  readonly value: SchemaFormValue | undefined;
  readonly path: FormPath;
  readonly item: FieldNode;
};

function ListRow({ node, label, value, path, item, problems, errors, pending, hidden, actions }: ListProps) {
  const elements = Array.isArray(value) ? (value as readonly SchemaFormValue[]) : EMPTY_LIST;
  const message = problems.get(pointerOf(path)) ?? errors.get(pointerOf(path));
  return (
    <Frame node={node} label={label} message={message}>
      {elements.map((element, index) => {
        const name = item.label === '' ? `${label} ${String(index + 1)}` : `${item.label} ${String(index + 1)}`;
        return (
          // An element is told by its place: the list has no other identity to give it.
          <div key={index} className={styles.element} data-ov-part="element">
            <div className={styles.elementBody}>
              <Row node={item} label={name} parent={path} segment={index} value={element} problems={problems} errors={errors} pending={pending} hidden={hidden} actions={actions} />
            </div>
            <IconButton
              icon="trash"
              label={`Remove ${name}`}
              onClick={() => {
                actions.set([...path, index], REMOVE);
              }}
            />
          </div>
        );
      })}
      <div className={styles.add}>
        <Button
          icon="plus"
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

type Local = { readonly pending: ReadonlyMap<string, Pending>; readonly seen: SchemaFormObject };

type BodyProps = Omit<SchemaFormProps, 'fields' | 'value' | 'errors'> & {
  readonly model: FormModel;
  readonly draft: SchemaFormObject;
  readonly errors: ErrorList;
};

function Body({ label, model, draft, errors, onValueChange, onSubmit, submit, cancel, ...rest }: BodyProps) {
  const [local, setLocal] = useState<Local>({ pending: NO_PENDING, seen: draft });
  const [tried, setTried] = useState(false);
  const [attempts, setAttempts] = useState(0);
  const form = useRef<HTMLFormElement>(null);

  // A draft the caller replaced (not one this form made, which `seen` holds) starts the text of the numbers over.
  let { pending } = local;
  if (local.seen !== draft) {
    setLocal({ pending: NO_PENDING, seen: draft });
    pending = NO_PENDING;
  }

  const shape = shapeOf(model, draft);
  const hidden = useMemo(() => hiddenOf(model, shape), [model, shape]);
  // Before a submit was tried the required marks say all there is to say, so the problems do not depend on the draft and are not made again for each change.
  const watched = tried ? draft : EMPTY_OBJECT;
  const problems = useMemo(() => problemsOf(model, watched, hidden, pending, tried), [model, watched, hidden, pending, tried]);
  const placed = useMemo(() => (errors.byPointer.size === 0 ? undefined : placedOf(model, draft, hidden)), [errors, model, draft, hidden]);
  const unplaced = useMemo(() => (placed === undefined ? [] : [...errors.byPointer].filter(([pointer]) => !placed.has(pointer))), [errors, placed]);

  const latest = useRef({ draft, pending, onValueChange, onSubmit, model, hidden });
  useLayoutEffect(() => {
    latest.current = { draft, pending, onValueChange, onSubmit, model, hidden };
  });

  const emit = useCallback((next: SchemaFormObject, held: ReadonlyMap<string, Pending>) => {
    const now = latest.current;
    if (next === now.draft && held === now.pending) {
      return;
    }

    setLocal({ pending: held, seen: next });
    if (next !== now.draft) {
      now.onValueChange(next);
    }
  }, []);

  const attempt = useCallback(() => {
    const now = latest.current;
    if (problemsOf(now.model, now.draft, now.hidden, now.pending, true).size > 0) {
      setTried(true);
      setAttempts((count) => count + 1);
      return;
    }

    now.onSubmit?.(now.draft);
  }, []);

  const actions = useMemo<Actions>(
    () => ({
      set: (path, value) => {
        const { draft: current, pending: held } = latest.current;
        const key = pointerOf(path);
        emit(change(current, path, value), held.has(key) ? withoutKey(held, key) : held);
      },
      number: (path, integer, text) => {
        const { draft: current, pending: held } = latest.current;
        const key = pointerOf(path);
        if (text.trim() === '') {
          emit(change(current, path, REMOVE), withoutKey(held, key));
          return;
        }

        const parsed = parseNumber(text, integer);
        if ('value' in parsed) {
          emit(change(current, path, parsed.value), withoutKey(held, key));
        } else {
          // The text is not a number: the draft keeps what it had, and the field says so until the text is one.
          emit(current, new Map(held).set(key, { text, message: parsed.message }));
        }
      },
      add: (path, item, length) => {
        const { draft: current, pending: held } = latest.current;
        emit(change(current, [...path, length], starter(item)), held);
      },
      submit: attempt,
    }),
    [emit, attempt],
  );

  // A submit that was held back puts the focus on the first field that says why.
  useEffect(() => {
    if (attempts > 0) {
      form.current?.querySelector<HTMLElement>('input[aria-invalid="true"], textarea[aria-invalid="true"], select[aria-invalid="true"]')?.focus();
    }
  }, [attempts]);

  const onFormSubmit = (event: FormEvent) => {
    event.preventDefault();
    attempt();
  };

  return (
    <form {...dataAttributes(rest)} ref={form} className={styles.form} aria-label={label} noValidate onSubmit={onFormSubmit}>
      {unplaced.map(([pointer, sentence]) => (
        <Notice key={pointer} tone="error" live="alert" title={pointer === '' ? '(the form)' : clipText(pointer, 120)}>
          {sentence}
        </Notice>
      ))}
      {errors.omitted === 0 ? null : (
        <Notice tone="warning" live="status">{`${String(errors.omitted)} ${errors.omitted === 1 ? 'error' : 'errors'} could not be shown.`}</Notice>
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
            problems={problems}
            errors={errors.byPointer}
            pending={pending}
            hidden={hidden}
            actions={actions}
          />
        ))}
      {submit === undefined && cancel === undefined ? null : (
        <FormActions
          cancel={cancel}
          primary={
            submit === undefined
              ? undefined
              : { label: submit.label, onSelect: attempt, disabledReason: submit.disabledReason, busy: submit.busy }
          }
        />
      )}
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
 * Read-only fields are not drawn. A write-only field is a secret input, and its default is never drawn; a default is the placeholder of any other field and is never put in the draft. A conditional field is drawn while one of its
 * conditions holds in the draft, and the value of a field that is not drawn stays in the draft. A field the form cannot edit (an object nobody described, a value of another type than the schema says) says so and is left alone.
 * Props are closed: no `className`, no `style`; `data-*` passes through to the form.
 * @category Inputs
 * @icon list-checks
 */
export function SchemaForm({ label, fields, value, onValueChange, errors, onSubmit, submit, cancel, ...rest }: SchemaFormProps) {
  const model = useMemo(() => admitModel(fields), [fields]);
  const draft = useMemo(() => admitDraft(value), [value]);
  const list = useMemo(() => admitErrors(errors), [errors]);
  if ('refusal' in model) {
    return (
      <Notice tone="error" title="This form cannot be drawn" live="alert">
        {model.refusal}
      </Notice>
    );
  }

  if ('refusal' in draft) {
    return (
      <Notice tone="error" title="This object cannot be edited here" live="alert">
        {draft.refusal}
      </Notice>
    );
  }

  return <Body {...dataAttributes(rest)} label={label} onValueChange={onValueChange} onSubmit={onSubmit} submit={submit} cancel={cancel} model={model.model} draft={draft.draft} errors={list} />;
}
