import {
  Button,
  CodeEditor,
  EditorWorkspace,
  FormActions,
  KeyValue,
  type KeyValueRow,
  LoadingRegion,
  Notice,
  SchemaForm,
  SegmentedControl,
  Sheet,
  Stack,
  Status,
  Text,
  type EditorSchema,
  type SchemaFormObject,
  type StatusRole,
} from '@omniviewdev/kit';
import {
  exactBody,
  jsonToValue,
  valueToJSON,
  type HostRecord,
  type ResourceType,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import {
  useInsertionEffect,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { sameObject } from '../actions/availability';
import {
  applyResource,
  type ApplyOutcome,
  type ApplyRequest,
} from '../../../../packages/omniviewdev-runtime/src/action/host';
import { withBase } from '../pages/pageApply';
import { pointerOf } from '../../../shell/core/actions/pointer';
import {
  DRAFT_TEXT_LIMIT,
  holdsComment,
  markersOf,
  editRefusal,
  editsOf,
  drawnAt,
  HIDDEN_SIDE,
  storedElsewise,
  holds,
  parseYaml,
  printable,
  rebase,
  shownPath,
  taken,
  withMine,
  yamlTextOf,
  type Conflict,
  type Edit,
  type Kept,
} from './editDraft';
import styles from './edit.module.css';
import { useVouchedSchema } from './schema';
import { cover, useCovered } from './conceal';
import {
  declaresMember,
  formModelOf,
  formValueOf,
  placeWords,
  readOnlyChange,
  type FormModelRead,
} from './typeSchema';
import { keepingWithheld, withheldOf, withholdWriteOnly, type Withheld } from './withheld';
import { clipText } from '../../../page/sectionClip';
import { Question } from '../../../shell/Question';

// An edit of one object on the host's page of it, as a form or as YAML. The draft is held here and nowhere else: it goes when the sheet does. It is of the incarnation and the representation it began from, and is sent against the latest record of that
// object with only the places the person changed put onto it. Save runs the host's apply, which writes at once; what refuses it is said here. Nothing here writes by another path, and no sentence here holds a value of the object.

const APPLY = 'omniview/resource.apply.v1';
const SOURCE = [{ value: 'source', label: 'Source' }] as const;
/** The most places named of what changed underneath. */
const NAMED = 10;

const UNSURE =
  'The outcome is unknown: the change may have been saved. Check the object before you try again.';

/** What the sheet says went wrong. `since`: the body the write was built on, to name what changed from it. */
/** What the last press came to, as the foot says it. `moved` is a save the cluster refused because the object changed: conflicts, where there are any, say it instead. */
type Problem = { readonly message: string; readonly moved?: true };

// Outside the component: the React Compiler leaves a component with an `import()` in it uncompiled.
const loadRefused = async () => import('./refused');

export type EditSheetProps = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: ResourceType;
  /** The record the draft began from, and the one read now: nothing while the object is not being read. */
  readonly base: HostRecord;
  readonly latest: HostRecord | undefined;
  /** The host answered that there is no object at the address. */
  readonly gone: boolean;
  readonly name: string;
  readonly refresh: () => void;
  /** Whether the draft holds a change that would be lost with the sheet: the question of `Cancel`, asked also of whatever takes the page away. */
  readonly onDraft: (unsaved: boolean) => void;
  /** The draft is thrown away. `unsure`: a write was on its way and the host has not said what came of it. */
  readonly onClose: (unsure: boolean) => void;
  /** The host answered that the object was written, fenced by `revision`. `elsewise` says of the stored object where the server holds something else than was sent. */
  readonly onSaved: (revision: string, elsewise: (stored: Value) => string | undefined) => void;
};

/** Why the draft cannot be sent: a word and a role for the foot of the sheet, and the whole of it. */
type Why = { readonly word: string; readonly role: StatusRole; readonly message: string };

/** Why the draft cannot be sent onto what is read now, or nothing. */
function lostOf(
  type: ResourceType,
  base: HostRecord,
  latest: HostRecord | undefined,
  gone: boolean,
): Why | undefined {
  if (latest === undefined) {
    return gone
      ? {
          word: 'Object gone',
          role: 'error',
          message: 'The object is gone, so this draft cannot be saved.',
        }
      : {
          word: 'Waiting',
          role: 'progress',
          message:
            'The object is not being read, as while a connection is lost. Your draft is kept until you close it.',
        };
  }

  const { reference, representation } = latest.record;
  const began = base.record.reference;
  // The connection is the draft's own: the page and the draft go together.
  if (!sameObject(began, reference)) {
    return {
      word: 'Object replaced',
      role: 'error',
      message: 'The object was replaced since you started editing, so this draft cannot be saved.',
    };
  }

  if (
    representation.id !== base.record.representation.id ||
    representation.revision !== base.record.representation.revision
  ) {
    return {
      word: 'Form changed',
      role: 'error',
      message:
        'The object is now read in another form than this draft was made from, so this draft cannot be saved.',
    };
  }

  const refusal = editRefusal(type, latest);
  return refusal === undefined
    ? undefined
    : { word: 'Cannot be saved', role: 'error', message: refusal };
}

const DRAWN_AT = 200;
/** How much of what two long texts share stands before their first difference. */
const BEFORE = 40;

/** What a conflict is drawn from: a record, and what of it may be seen. */
type Drawn = { readonly record: Value; readonly drawing: Value };

/** A record as a conflict may draw it, once the host has said which of its values may be secret: a write-only value and such a one are hidden. */
function useDrawing(
  plugin: string,
  connection: string,
  type: ResourceType,
  of: string,
  places: Withheld,
  record: Value | undefined,
): Drawn | undefined {
  const screen = useCovered(plugin, connection, type.type, type.writeOnly, of, record);
  return useMemo(() => {
    if (screen === undefined) {
      return undefined;
    }

    // Where the host could not say, nothing is drawn.
    return {
      record: screen.body,
      drawing:
        screen.paths === undefined
          ? HIDDEN_SIDE
          : cover(
              withholdWriteOnly(screen.body, places, HIDDEN_SIDE).body,
              screen.paths,
              HIDDEN_SIDE,
            ),
    };
  }, [screen, places]);
}

/** One side of a conflict: a value's text on one line and in full, or what there is in its place. */
type Side =
  | { readonly text: string; readonly whole: string }
  | { readonly state: '\u2026' | 'Removed' | 'Hidden' };

const digits = (_name: string, value: unknown) =>
  typeof value === 'bigint' ? String(value) : value;

/** The side at `path`, which holds `now`. An answer about another value is not drawn: the person answers only what is on screen. */
function sideOf(drawn: Drawn | undefined, path: Conflict['path'], now: Value | undefined): Side {
  if (drawn === undefined || !holds(drawn.record, path, now)) {
    return { state: '\u2026' };
  }

  const value = drawnAt(drawn.drawing, path);
  if (value === undefined || value === HIDDEN_SIDE) {
    return { state: value === undefined ? 'Removed' : 'Hidden' };
  }

  const json = value.kind === 'string' ? value.value : valueToJSON(value);
  if (typeof json === 'string' || typeof json === 'bigint') {
    const text = String(json);
    return { text, whole: text };
  }

  return { text: JSON.stringify(json, digits), whole: JSON.stringify(json, digits, 2) };
}

/** Where both texts are cut from: the start where both fit, else just before they first differ. */
function cutFrom(mine: string, theirs: string): number {
  if (Math.max(mine.length, theirs.length) <= DRAWN_AT) {
    return 0;
  }

  let same = 0;
  while (same < mine.length && mine[same] === theirs[same]) {
    same += 1;
  }

  const from = Math.max(0, same - BEFORE);
  // A pair of units is not cut in two.
  return from > 0 && (mine.charCodeAt(from) & 0xfc00) === 0xdc00 ? from - 1 : from;
}

/** A side as its row draws it: a state is set apart from a value that reads the same. */
function sideRow(label: string, side: Side, from: number): KeyValueRow {
  if ('state' in side) {
    return { label, value: <em className={styles.state}>{side.state}</em> };
  }

  return {
    label,
    mono: true,
    value:
      side.text === ''
        ? '""'
        : `${from > 0 ? '\u2026' : ''}${printable(clipText(side.text.slice(from), DRAWN_AT))}`,
  };
}

type ConflictProps = {
  readonly conflict: Conflict;
  readonly mine: Drawn | undefined;
  readonly theirs: Drawn | undefined;
  readonly waiting: boolean;
  /** Taking theirs writes the draft's text anew. */
  readonly rewrites: boolean;
  readonly onKeep: (conflict: Conflict) => void;
  readonly onTake: (conflict: Conflict) => void;
  /** The words of a place's names where the form is read; the YAML text is read by the names themselves. */
  readonly say: ((names: readonly string[]) => readonly string[]) | undefined;
};

/** A place that changed underneath, with what the person typed beside what is there now. */
function Conflicted({
  conflict,
  mine,
  theirs,
  waiting,
  rewrites,
  onKeep,
  onTake,
  say,
}: ConflictProps) {
  const [open, setOpen] = useState(false);
  const typed = sideOf(mine, conflict.path, conflict.mine);
  const there = sideOf(theirs, conflict.path, conflict.current);
  const from = 'state' in typed || 'state' in there ? 0 : cutFrom(typed.text, there.text);
  const cut =
    from > 0 || [typed, there].some((side) => 'text' in side && side.text.length > DRAWN_AT);
  const unseen =
    ('state' in typed && typed.state === '\u2026') ||
    ('state' in there && there.state === '\u2026');
  let off: string | undefined;
  if (waiting) {
    off = 'A write is waiting for approval.';
  } else if (unseen) {
    off = 'The values are still being read.';
  }

  const path = shownPath(conflict.pointer, say);
  return (
    <div role="group" aria-label={`${path} changed underneath`} data-conflict="">
      <Stack gap={4} align="stretch">
        {/* Its place is not said again where it stands at its field (the form's `data-ov-at`). */}
        <div className={styles.place}>
          <Text as="p" selectable>
            {path}
          </Text>
        </div>
        {conflict.orphaned ? (
          <div>
            <Status role="attention">Parent removed</Status>
          </div>
        ) : null}
        <KeyValue
          labelWidth={96}
          rows={[sideRow('Mine', typed, from), sideRow('Theirs', there, from)]}
        />
        {open && cut ? (
          <div className={styles.wholes}>
            {[
              { label: 'Mine', side: typed },
              { label: 'Theirs', side: there },
            ].map(({ label, side }) =>
              'whole' in side ? (
                <pre
                  key={label}
                  className={styles.whole}
                  role="region"
                  aria-label={`${label}, ${path}`}
                  tabIndex={0}
                  data-ov-scroll-region=""
                  data-ov-selectable=""
                >
                  {printable(side.whole, true)}
                </pre>
              ) : null,
            )}
          </div>
        ) : null}
        <div className={styles.choices}>
          <Button
            size="compact"
            description={path}
            disabledReason={off}
            onClick={() => {
              onKeep(conflict);
            }}
          >
            Keep my value
          </Button>
          <Button
            size="compact"
            description={path}
            disabledReason={off}
            data-ov-tip={rewrites ? 'Rewrites the text' : undefined}
            onClick={() => {
              onTake(conflict);
            }}
          >
            Take theirs
          </Button>
          {cut ? (
            <Button
              size="compact"
              description={path}
              aria-expanded={open}
              onClick={() => {
                setOpen(!open);
              }}
            >
              {open ? 'Hide whole' : 'Show whole'}
            </Button>
          ) : null}
        </div>
      </Stack>
    </div>
  );
}

type ConflictsProps = Omit<ConflictProps, 'conflict'> & { readonly conflicts: readonly Conflict[] };

/** Each place that changed underneath. */
function Conflicts({ conflicts, ...each }: ConflictsProps) {
  return (
    <ul className={styles.conflicts} aria-label="Changed underneath">
      {conflicts.slice(0, NAMED).map((conflict) => (
        <li key={conflict.pointer}>
          <Conflicted {...each} conflict={conflict} />
        </li>
      ))}
      {conflicts.length > NAMED ? (
        <li>
          <Text tone="muted">{`${String(conflicts.length - NAMED)} more places changed underneath`}</Text>
        </li>
      ) : null}
    </ul>
  );
}

/** What takes the focus by a key. */
const CONTROLS = 'input, textarea, select, button, [tabindex="0"]';

/** The box of the sheet around what is drawn in its body: the header, the body that scrolls and the footer. */
const frameOf = (inside: HTMLElement | null): HTMLElement | null | undefined =>
  inside?.closest<HTMLElement>('[data-ov-part="body"]')?.parentElement;

/** What the person made of a draft, to be put back. */
type Drafted = {
  readonly typed: string | undefined;
  readonly formDraft: unknown;
  readonly kept: Kept;
  readonly reviewed: readonly Edit[] | undefined;
};

export function EditSheet({
  plugin,
  connection,
  type,
  base,
  latest,
  gone,
  name,
  refresh,
  onDraft,
  onClose,
  onSaved,
}: EditSheetProps) {
  const schema = useVouchedSchema(plugin, connection, type.type);
  const readOnly = type.presentation?.readOnlyPaths ?? [];
  // What is write-only is taken when the draft begins: the draft is made of the record without those values, and its changes are saved around them.
  const [began] = useState(() => type.writeOnly ?? { everything: true });
  const [places] = useState(() => withheldOf(began));
  // A draft made under another answer may hold what is write-only now: it is not drawn, and nothing of it is sent.
  const stale =
    type.writeOnly === undefined || JSON.stringify(type.writeOnly) !== JSON.stringify(began);
  const [mask] = useState(() => withholdWriteOnly(exactBody(base.record), places));
  // The schema is taken once: the form, the text and the checks of one draft are those of one schema.
  const [captured, setCaptured] = useState<{
    readonly document: unknown;
    readonly form: FormModelRead;
    readonly text: string;
  }>();
  if (captured === undefined && !schema.pending) {
    const form =
      schema.document === undefined ? undefined : formModelOf(schema.document, readOnly, mask.body);
    setCaptured({ document: schema.document, form, text: yamlTextOf(mask.body) });
  }

  const baseText = captured?.text;
  const [formBase] = useState(() => formValueOf(mask.body));
  // What the person typed over the text, once they did.
  const [typed, setTyped] = useState<string>();
  const text = typed ?? baseText ?? '';
  const [formDraft, setFormDraft] = useState<unknown>(formBase);
  // A form holds what was typed into it: a discarded draft begins a new one.
  const [drafts, setDrafts] = useState(0);
  const [chosen, setChosen] = useState<'form' | 'yaml'>();
  // A save is on its way.
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  // Loaded once a review of the form is refused as not valid: from then on what the draft breaks of the schema's limits is said at its fields.
  const [refused, setRefused] = useState<Awaited<ReturnType<typeof loadRefused>>>();
  const marks = useMemo(
    () =>
      refused === undefined || formBase === undefined
        ? undefined
        : refused.brokenLimits(captured?.document, jsonToValue(formBase), jsonToValue(formDraft)),
    [refused, captured, formBase, formDraft],
  );
  const [reviewed, setReviewed] = useState<readonly Edit[]>();
  const [kept, setKept] = useState<Kept>(() => new Map());
  const [asking, setAsking] = useState(false);
  // What a press took away, until the next edit.
  const [undo, setUndo] = useState<{ readonly label: string; readonly to: Drafted }>();
  // The form holds text that the draft cannot (a number half typed): it is a change too.
  const [unfinished, setUnfinished] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  /** The button that was pressed with the focus on it, what followed it and the field it was at. */
  const pressed = useRef<{
    readonly button: Element;
    readonly next: readonly HTMLElement[];
    readonly at: string | null | undefined;
  }>(undefined);
  // A press that takes its own button away leaves the focus on what came after it.
  useEffect(() => {
    const was = pressed.current;
    pressed.current = undefined;
    if (was === undefined || was.button.isConnected) {
      return;
    }

    // A form that was drawn anew has nothing of what followed: the field itself then.
    const field = [...(body.current?.querySelectorAll('[data-ov-at]') ?? [])].find(
      (each) => each.getAttribute('data-ov-at') === was.at,
    );
    (
      was.next.find((each) => each.isConnected) ?? field?.querySelector<HTMLElement>(CONTROLS)
    )?.focus();
  });
  const refusal = useRef<HTMLDivElement>(null);
  /** What had the focus at the press that is being answered. */
  const asked = useRef<Element | null>(null);
  // What refuses a press is said at the head of a long form whose commands are at its foot: the person is taken to the field it is about, or else to
  // what says it, by sight and by focus. One who went on to another field while the answer was on its way keeps it.
  const answered = useRef<Problem>(undefined);
  useEffect(() => {
    const now = document.activeElement;
    // The marks of the first refusal come after what says it: only from there is the person taken on to them.
    const late = answered.current === problem;
    answered.current = problem;
    if (
      problem !== undefined &&
      (late
        ? now === refusal.current
        : now === asked.current ||
          now?.matches('input, textarea, select, [contenteditable="true"]') !== true)
    ) {
      (refused?.markedControl(body.current) ?? refusal.current)?.focus();
    }
  }, [problem, refused]);

  // The call in flight ends with the draft: Cancel, another page, or a tab that is closed. An insertion effect: one behind another tab goes on.
  const flight = useRef<AbortController>(undefined);
  const writing = useRef(false);
  useInsertionEffect(
    () => () => {
      flight.current?.abort();
    },
    [],
  );
  const begin = (): AbortSignal => {
    flight.current?.abort();
    flight.current = new AbortController();
    return flight.current.signal;
  };

  const lost = lostOf(type, base, latest, gone);
  const form =
    formBase === undefined || typeof captured?.form !== 'object' ? undefined : captured.form;
  // Text is the whole object, so a record that holds a value the page does not show is edited in the form only.
  const mode = mask.held
    ? 'form'
    : (chosen ?? (captured === undefined || form !== undefined ? 'form' : 'yaml'));
  const say = useMemo(
    () => (mode === 'form' && form !== undefined ? placeWords(form.fields) : undefined),
    [mode, form],
  );
  const formEdited = useMemo(
    () =>
      formBase !== undefined &&
      formDraft !== formBase &&
      editsOf(jsonToValue(formBase), jsonToValue(formDraft)).length > 0,
    [formBase, formDraft],
  );
  const edited =
    mode === 'yaml' ? typed !== undefined && typed !== baseText : formEdited || unfinished;
  const rebased = useMemo(
    () =>
      reviewed === undefined || latest === undefined
        ? undefined
        : rebase(exactBody(base.record), exactBody(latest.record), reviewed, kept),
    [base, latest, reviewed, kept],
  );
  // Nothing is answered of an object the draft cannot be sent to.
  const conflicts = useMemo(
    () => (lost === undefined ? (rebased?.conflicts ?? []) : []),
    [lost, rebased],
  );
  const theirsRecord = useMemo(
    () => (conflicts.length === 0 || latest === undefined ? undefined : exactBody(latest.record)),
    [conflicts, latest],
  );
  const mineRecord = useMemo(
    () => (theirsRecord === undefined ? undefined : withMine(theirsRecord, conflicts)),
    [theirsRecord, conflicts],
  );
  const incarnation = base.record.reference.incarnation ?? '';
  const theirs = useDrawing(plugin, connection, type, incarnation, places, theirsRecord);
  const mine = useDrawing(plugin, connection, type, incarnation, places, mineRecord);
  // Everything the person changed is in the object already: there is nothing to send, and a write of the whole object would only undo what moved since.
  const already =
    !saving &&
    lost === undefined &&
    rebased?.conflicts.length === 0 &&
    rebased.document === (latest && exactBody(latest.record));
  const unsaved = edited && !already;
  useLayoutEffect(() => {
    onDraft(unsaved);
  }, [onDraft, unsaved]);
  /** A form is drawn: each conflict stands at its field. Over the text they are a list. */
  const atFields = mode === 'form' && form !== undefined;

  // A conflict is answered in the sheet as it stands: it keeps the height it had before, so that its top and its commands stay where they are, and the first conflict is scrolled into view.
  const inConflict = conflicts.length > 0;
  const settledHeight = useRef(0);
  useLayoutEffect(() => {
    if (!inConflict) {
      settledHeight.current = frameOf(body.current)?.offsetHeight ?? 0;
    }
  });
  useLayoutEffect(() => {
    const frame = frameOf(body.current);
    if (!inConflict || !frame || settledHeight.current === 0) {
      return undefined;
    }

    frame.style.height = `${String(settledHeight.current)}px`;
    body.current?.querySelector('[data-conflict]')?.scrollIntoView?.({ block: 'nearest' });
    return () => {
      frame.style.height = '';
    };
  }, [inConflict]);

  const changed = (): void => {
    setUndo(undefined);
    flight.current?.abort();
    setReviewed(undefined);
    setProblem(undefined);
    setSaving(false);
  };

  /** The edits as they may be put onto `now`, or why not: none that empties or writes over a value the page does not show. */
  const keeping = (now: HostRecord, edits: readonly Edit[]): readonly Edit[] | string => {
    const safe = keepingWithheld(edits, exactBody(now.record), places, (path) =>
      declaresMember(captured?.document, path),
    );
    if (!('path' in safe)) {
      return safe;
    }

    const at = shownPath(pointerOf(safe.path), say);
    return safe.stored === true
      ? `Not sent: ${at} is stored already and is not shown here. Give what you add another name.`
      : `Not sent: this edit would write over ${at}, which holds a write-only value that is not shown here.`;
  };

  /** The write of `edits` onto the latest record, or why none is made. Nothing for a conflict or where there is nothing to write, which the sheet says. */
  const writeOf = (
    now: HostRecord,
    edits: readonly Edit[],
  ):
    | { readonly request: ApplyRequest; readonly revision: string; readonly sentObject: Value }
    | { readonly refusal: string }
    | undefined => {
    const safe = keeping(now, edits);
    if (typeof safe === 'string') {
      return { refusal: safe };
    }

    const { document, conflicts: unanswered } = rebase(
      exactBody(base.record),
      exactBody(now.record),
      safe,
      kept,
    );
    if (unanswered.length > 0 || document === exactBody(now.record)) {
      return undefined;
    }

    const owned = readOnlyChange(exactBody(now.record), document, readOnly, captured?.document);
    if (owned !== undefined) {
      return {
        refusal: `Not sent: this edit changes ${shownPath(owned, say)}, which the server owns. Put it back as it was.`,
      };
    }

    const revision = now.record.sourceRevision ?? '';
    const { id, revision: form_ } = base.record.representation;
    const target = { route: { connection }, reference: now.record.reference };
    return {
      revision,
      sentObject: document,
      request: {
        ...target,
        // With it the object as it was read: what tells the edit from what changes before the host reads it.
        input: withBase(
          plugin,
          { ...target, action: APPLY },
          {
            kind: 'map',
            value: {
              object: document,
              expectedRevision: { kind: 'string', value: revision },
              // The form the draft was read in: the host refuses the object read in another one.
              representation: {
                kind: 'map',
                value: {
                  id: { kind: 'string', value: id },
                  revision: { kind: 'string', value: form_ },
                },
              },
            },
          },
          exactBody(now.record),
        ),
      },
    };
  };

  const editsOfDraft = (submitted: SchemaFormObject | undefined): readonly Edit[] | string => {
    if (submitted !== undefined) {
      return editsOf(jsonToValue(formBase), jsonToValue(submitted));
    }

    const written = parseYaml(text);
    const began = parseYaml(baseText ?? '');
    if ('refusal' in written) {
      return written.refusal;
    }

    return 'refusal' in began ? began.refusal : editsOf(began.value, written.value);
  };

  /** Their value goes into the draft, where the person sees it: of one that is not shown, the typed one leaves it. */
  const take = (conflict: Conflict): void => {
    if (latest === undefined) {
      return;
    }

    const now = withholdWriteOnly(exactBody(latest.record), places).body;
    if (mode === 'yaml') {
      const written = parseYaml(text);
      if ('refusal' in written) {
        return;
      }

      setTyped(yamlTextOf(taken(written.value, now, conflict.path)));
    } else {
      const next = formValueOf(taken(jsonToValue(formDraft), now, conflict.path));
      if (next === undefined) {
        return;
      }

      setFormDraft(next);
      setDrafts(drafts + 1);
    }

    setUndo(undefined);
    flight.current?.abort();
    const others = reviewed?.filter((edit) => pointerOf(edit.path) !== conflict.pointer);
    setReviewed(others?.length === 0 ? undefined : others);
    setProblem(undefined);
  };

  const settle = (
    outcome: ApplyOutcome,
    revision: string,
    submitted: boolean,
    elsewise: (stored: Value) => string | undefined,
  ): void => {
    switch (outcome.status) {
      case 'ok':
        onSaved(revision, elsewise);
        return;
      case 'denied':
        setProblem({ message: 'Not approved.' });
        return;
      case 'cancelled':
        setProblem({ message: outcome.sent ? UNSURE : 'Cancelled before anything was sent.' });
        break;
      case 'conflict':
        setProblem({ message: 'The object changed. Save again.', moved: true });
        break;
      case 'refused':
        setProblem({ message: outcome.message });
        // A refusal of the form's object names no limit: the window reads them. The refusal is said without waiting for that.
        if (submitted) {
          void loadRefused()
            .then((read) => {
              setRefused(read);
            })
            .catch(() => undefined);
        }

        break;
      case 'unknown':
        setProblem({ message: `${UNSURE} ${outcome.message}` });
        break;
    }

    refresh();
  };

  // One snapshot: what is sent is made here, of the record as it is now, and nothing that arrives afterwards changes it.
  const save = async (submitted?: SchemaFormObject): Promise<void> => {
    if (latest === undefined || lost !== undefined || captured === undefined || saving) {
      return;
    }

    asked.current = document.activeElement;
    setProblem(undefined);
    const drafted = editsOfDraft(submitted);
    const edits = typeof drafted === 'string' ? drafted : keeping(latest, drafted);
    if (typeof edits === 'string' || edits.length === 0) {
      setProblem({ message: typeof edits === 'string' ? edits : 'There are no changes to save.' });
      return;
    }

    setReviewed(edits);
    const write = writeOf(latest, edits);
    if (write === undefined) {
      return;
    }

    if ('refusal' in write) {
      setProblem({ message: write.refusal });
      return;
    }

    setSaving(true);
    setRefused(undefined);
    const signal = begin();
    writing.current = true;
    const outcome = await applyResource(plugin, write.request, signal);
    writing.current = false;
    setSaving(false);
    const { sentObject } = write;
    // A value that is not shown is compared on neither side.
    const shown = (body: Value) => withholdWriteOnly(body, places).body;
    settle(outcome, write.revision, submitted !== undefined, (stored) => {
      const at = storedElsewise(edits, shown(sentObject), shown(stored));
      return at.length === 0
        ? undefined
        : at
            .slice(0, NAMED)
            .map((pointer) => shownPath(pointer, say))
            .join(', ');
    });
  };

  const close = (): void => {
    flight.current?.abort();
    onClose(writing.current);
  };

  const said = problem?.moved === true && conflicts.length > 0 ? undefined : problem?.message;
  const commented = mode === 'yaml' && typed !== undefined && holdsComment(typed);
  // The places the text is marked at: the one a refusal names first, and each that changed underneath.
  const markers = useMemo(
    () => (mode !== 'yaml' ? undefined : markersOf(text, problem?.message, conflicts)),
    // The text is read when what is said of it changes: the first key a person types clears the marks in the editor.
    // oxlint-disable-next-line react/exhaustive-deps
    [mode, problem, conflicts],
  );
  const tooLong = baseText !== undefined && baseText.length > DRAFT_TEXT_LIMIT;
  // Said at the command too, which stands where the person is: a word at the foot and the whole in its tip. The head of a long form is out of sight.
  const unanswered: Why | undefined =
    lost ??
    (conflicts.length === 0
      ? undefined
      : {
          word: `${String(conflicts.length)} ${conflicts.length === 1 ? 'conflict' : 'conflicts'}`,
          role: 'attention',
          message: 'Answer what changed underneath first.',
        });
  let off: Why | undefined = unanswered;
  if (captured === undefined) {
    off = {
      word: 'Reading schema',
      role: 'progress',
      message: 'The schema of this type is still being read.',
    };
  } else if (tooLong) {
    off = { word: 'Too large', role: 'error', message: 'This object is too large to edit here.' };
  }

  // One behaviour for Cancel, Escape and Close: a changed draft is asked about.
  const leave = (): void => {
    if (unsaved) {
      setAsking(true);
    } else {
      close();
    }
  };

  const cancel = { label: 'Cancel', onSelect: leave };
  const toConflict = () => {
    const at = body.current?.querySelector<HTMLElement>('[data-conflict]');
    at?.scrollIntoView?.({ block: 'center' });
    at?.querySelector('button')?.focus({ preventScroll: true });
  };

  const restore = (to: Drafted) => {
    changed();
    setTyped(to.typed);
    setFormDraft(to.formDraft);
    setDrafts(drafts + 1);
    setKept(to.kept);
    setReviewed(to.reviewed);
    setUnfinished(false);
  };

  const discard = () => {
    restore({ typed: undefined, formDraft: formBase, kept: new Map(), reviewed: undefined });
    setUndo({ label: 'Undo discard', to: { typed, formDraft, kept, reviewed } });
  };

  // Whether a field of the form says that its text is not a value, once the form has read what was done.
  const sense = () => {
    queueMicrotask(() => {
      setUnfinished(body.current?.querySelector('form [aria-invalid="true"]') != null);
    });
  };

  const unchanged = edited ? undefined : 'There are no changes.';
  const status =
    off === undefined ? undefined : (
      <Status role={off.role} motion="still">
        {off.word}
      </Status>
    );
  // The count of what waits for an answer takes the person to the first.
  const lead =
    off?.role !== 'attention' || conflicts.length === 0 ? (
      status
    ) : (
      <Button variant="ghost" size="compact" icon="status-warning" onClick={toConflict}>
        {off.word}
      </Button>
    );
  let footer: ReactNode;
  if (already) {
    footer = (
      <FormActions
        cancel={cancel}
        primary={{
          label: 'Show current object',
          onSelect: () => {
            close();
            refresh();
          },
        }}
      />
    );
  } else {
    footer = (
      <FormActions
        reasonTips
        // Far from Review: a slip there throws nothing away.
        lead={
          <>
            {undo === undefined ? (
              <Button
                disabledReason={saving ? 'A save is under way.' : unchanged}
                data-ov-tip={unchanged}
                onClick={discard}
              >
                Discard changes
              </Button>
            ) : (
              <Button
                onClick={() => {
                  restore(undo.to);
                }}
              >
                {undo.label}
              </Button>
            )}
            {lead}
            {commented ? (
              <Status role="info" motion="still" data-ov-tip="Comments in the YAML are not saved.">
                Comments
              </Status>
            ) : null}
            {/* Its place is held whether or not it says anything: nothing moves when a save is refused. */}
            <span
              ref={refusal}
              tabIndex={-1}
              role="alert"
              className={styles.refusal}
              data-ov-tip={said}
            >
              {said}
            </span>
          </>
        }
        cancel={cancel}
        primary={{
          label: 'Save',
          icon: 'check',
          busy: saving,
          disabledReason: off?.message ?? unchanged,
          onSelect: () => {
            // The form's own gate reports only a draft it drew and found complete.
            if (mode === 'form') {
              body.current?.querySelector('form')?.requestSubmit();
            } else {
              void save();
            }
          },
        }}
      />
    );
  }

  let formNote: string | undefined;
  const unformed = mask.held && captured !== undefined && form === undefined;
  if (captured !== undefined && form === undefined) {
    if (captured.document === undefined) {
      formNote =
        'The form needs the schema of the type, which is not available. Edit the object as YAML.';
    } else if (captured.form === 'incomplete') {
      formNote =
        'The schema of this type is too complex to read whole, so there is no form and the page may miss a read-only field. Edit the object as YAML.';
    } else {
      formNote =
        formBase === undefined
          ? 'This object holds a whole number that the form cannot keep exactly. Edit the object as YAML.'
          : 'This type has no form. Edit the object as YAML.';
    }
  }

  const confirm = asking ? (
    <Question
      of="draft"
      title="Discard your changes?"
      message="The draft is kept nowhere else."
      confirmLabel="Discard"
      tone="danger"
      onConfirm={close}
      onCancel={() => {
        setAsking(false);
      }}
    />
  ) : null;
  if (stale) {
    return (
      <>
        <Sheet
          title={`Edit ${name}`}
          size="wide"
          data-ov-form=""
          onClose={leave}
          footer={<FormActions cancel={cancel} />}
        >
          <Notice tone="error" live="alert">
            What is write-only of this type changed or is not known, so this draft is not shown and
            cannot be saved. It is kept until you close it.
          </Notice>
        </Sheet>
        {confirm}
      </>
    );
  }

  const uri = `file:///omniview-schema-edit/${encodeURIComponent(JSON.stringify([plugin, connection, base.record.reference, base.record.sourceRevision]))}.yaml`;
  const switching = 'Discard your changes to switch.';
  const answer = {
    mine,
    theirs,
    waiting: saving,
    rewrites: mode === 'yaml',
    onTake: take,
    say,
    onKeep: (conflict: Conflict) => {
      // A review on its way is of the draft before this answer.
      flight.current?.abort();
      setKept(
        new Map(kept).set(conflict.pointer, {
          current: conflict.current,
          orphaned: conflict.orphaned,
        }),
      );
      setProblem(undefined);
    },
  };
  return (
    <>
      <Sheet
        title={`Edit ${name}`}
        actions={
          <SegmentedControl
            label="Edit as"
            value={mode}
            onValueChange={(next) => {
              changed();
              setChosen(next);
            }}
            options={[
              {
                value: 'form',
                label: 'Form',
                disabledReason: formNote ?? (edited && mode !== 'form' ? switching : undefined),
              },
              {
                value: 'yaml',
                label: 'YAML',
                disabledReason: mask.held
                  ? 'This object holds a write-only value, so it is edited in the form only.'
                  : edited && mode !== 'yaml'
                    ? switching
                    : undefined,
              },
            ]}
          />
        }
        size="wide"
        data-ov-form=""
        onClose={leave}
        footer={footer}
      >
        <div
          ref={body}
          onClickCapture={(event) => {
            const button = (event.target as Element).closest('button');
            if (button !== null && button === document.activeElement) {
              const all = [...(body.current?.querySelectorAll<HTMLElement>(CONTROLS) ?? [])].filter(
                (each) => each.tabIndex >= 0,
              );
              const at = all.indexOf(button);
              pressed.current = {
                button,
                next: [...all.slice(at + 1), ...all.slice(0, at).reverse()],
                at: button.closest('[data-ov-at]')?.getAttribute('data-ov-at'),
              };
            }
          }}
          onClick={(event) => {
            sense();
            // A cross in the heading of a whole object or list took it away with what it holds.
            if ((event.target as Element).closest('button')?.parentElement?.tagName === 'LEGEND') {
              setUndo({ label: 'Undo removal', to: { typed, formDraft, kept, reviewed } });
            }
          }}
          onInput={sense}
        >
          <Stack gap={12} align="stretch">
            {lost === undefined ? null : (
              <Notice tone="error" live="alert">
                {lost.message}
              </Notice>
            )}
            {already ? (
              <Notice live="status">
                The object already has your changes. There is nothing to save.
              </Notice>
            ) : null}
            {/* What is on its way is not typed over. */}
            <div inert={saving}>
              <Stack gap={8} align="stretch">
                {unformed ? (
                  <Notice>
                    There is no form for this object, and it holds a write-only value, so it cannot
                    be edited here.
                  </Notice>
                ) : null}
                {mode === 'yaml' ? (
                  captured === undefined ? (
                    <LoadingRegion label="Loading the object" />
                  ) : (
                    <>
                      <div className={styles.editor}>
                        {/* A workspace of no name: the dialog says what the text is of. */}
                        <EditorWorkspace
                          view="source"
                          views={SOURCE}
                          onViewChange={() => undefined}
                        >
                          <CodeEditor
                            uri={uri}
                            language="yaml"
                            value={text}
                            accessibleLabel="Object as YAML"
                            autoFocus
                            markers={markers}
                            schema={captured.document as EditorSchema | undefined}
                            onChange={(next) => {
                              setTyped(next);
                              changed();
                            }}
                          />
                        </EditorWorkspace>
                      </div>
                      {conflicts.length === 0 ? null : (
                        <Conflicts conflicts={conflicts} {...answer} />
                      )}
                    </>
                  )
                ) : form === undefined ? (
                  unformed ? null : (
                    <LoadingRegion label="Loading the form" />
                  )
                ) : (
                  <SchemaForm
                    key={drafts}
                    label="Object"
                    fields={form.fields}
                    value={formDraft}
                    errors={marks}
                    secretsWithheld
                    notes={
                      atFields && conflicts.length > 0
                        ? Object.fromEntries(
                            conflicts.map((conflict) => [
                              conflict.pointer,
                              <Conflicted key={conflict.pointer} {...answer} conflict={conflict} />,
                            ]),
                          )
                        : undefined
                    }
                    onValueChange={(next) => {
                      setFormDraft(next);
                      changed();
                    }}
                    onSubmit={({ value }) => {
                      void save(value);
                    }}
                  />
                )}
              </Stack>
            </div>
          </Stack>
        </div>
      </Sheet>
      {confirm}
    </>
  );
}
