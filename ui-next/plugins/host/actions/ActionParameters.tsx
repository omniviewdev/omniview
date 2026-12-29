import {
  Field,
  FormActions,
  KeyValue,
  MiddleEllipsis,
  Notice,
  SchemaForm,
  Stack,
  Status,
  Text,
  TextArea,
  type SchemaFormObject,
} from '@omniviewdev/kit';
import { parseAppError, type SchemaProperty, type Value } from '@omniviewdev/runtime/ui/v2';
import {
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { pointerOf } from '../../../shell/core/actions/pointer';
import type { FormStateSource } from './run';
import { ActionPreviewResult, previewBlock, type PreviewStep } from './ActionPreview';
import {
  emptyParameters,
  EXPECTED_SOURCE_REVISION,
  readParameters,
  requiresSourceRevision,
  type ParameterIssue,
} from '../../../shell/core/actions/parameters';
import { placeRefusal, refusalText, type FieldRefusal, type Refused } from './refusal';
import {
  chosenOnly,
  fillOf,
  liveLeft,
  liveOf,
  parseFormFacts,
  parseFormState,
  touchedBy,
  type Fact,
  type FormState,
} from './formState';
import { createHeld } from './held';
import { ActionSheet, useActionTitle } from './ActionPlace';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import { actionVerb } from './title';
import { defaultOf, schemaAdditional, schemaFields } from '../../../shell/core/actions/schemaModel';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import { worded } from '../../../consent/words';
import type { ActionItemV1 } from './types';
import styles from './ActionParameters.module.css';

/** Asks the host what the action would do with exactly this input. It never runs the action. */
export type PreviewAsk = (input: Value, signal: AbortSignal) => Promise<ActionPreview | 'unknown'>;

/** The sentences of the fields that stand in the way, by JSON Pointer. */
type Errors = Readonly<Record<string, string>>;
type SubmissionProblem =
  | { readonly kind: 'fields'; readonly errors: Errors }
  | { readonly kind: 'envelope' }
  /** The plugin refused the input by field. */
  | ({ readonly kind: 'refused' } & FieldRefusal);
/** An input that Continue stays blocked for, and the fields the plugin marked for it. */
type Stopped = { readonly step: PreviewStep; readonly problem?: SubmissionProblem | undefined };

const EMPTY: SchemaFormObject = Object.freeze({});
const EMPTY_STATE: FormState = Object.freeze({});

function issueText(issue: ParameterIssue): string {
  switch (issue.code) {
    case 'required':
      return 'Enter a value.';
    case 'closed':
      return 'This schema requires a property it does not allow.';
    case 'type':
      return 'This value is not what the schema says it is.';
    case 'enum':
      return 'Choose an allowed value.';
    case 'integer':
      return 'Enter a whole number.';
    case 'number':
      return 'Enter a decimal number.';
    case 'finite':
      return 'Enter a finite number.';
    case 'inexact':
      return 'This number cannot be sent exactly. Enter fewer digits.';
    case 'integer-range':
      return 'Enter a whole number in the signed or unsigned 64-bit range.';
    case 'min-length':
      return `Enter at least ${issue.limit} ${issue.limit === '1' ? 'character' : 'characters'}.`;
    case 'minimum':
      return `Enter a number at or above the minimum (${issue.limit}).`;
    case 'maximum':
      return `Enter a number at or below the maximum (${issue.limit}).`;
    case 'unicode':
      return 'Enter valid Unicode text.';
    case 'depth':
      return 'This value is nested too deeply.';
  }
}

// Compare the tagged input, not draft text or property insertion order. The
// transport distinguishes double -0 from 0, unlike plain JSON.stringify.
function previewKey(input: Value): string {
  return JSON.stringify(input, function (this: { kind?: string }, key, value: unknown) {
    if (key === 'value' && this.kind === 'map') {
      const entries = Object.entries(value as Record<string, Value>);
      return Object.fromEntries(entries.sort(([a], [b]) => (a < b ? -1 : a === b ? 0 : 1)));
    }

    return Object.is(value, -0) ? '-0' : value;
  });
}

/** Read a draft of the form as the run would send it, or say why it cannot be sent. Reads and sets nothing. */
function inputOf(
  descriptor: ActionItemV1['descriptor'],
  draft: SchemaFormObject,
  validateInput: ((input: Value) => void) | undefined,
  revision: string | undefined,
): { readonly input: Value } | { readonly problem: SubmissionProblem } {
  const { paramsSchema } = descriptor;
  const result =
    paramsSchema === undefined
      ? { input: emptyParameters(descriptor) }
      : readParameters(paramsSchema, draft, revision);
  if ('issues' in result) {
    return {
      problem: {
        kind: 'fields',
        errors: Object.fromEntries(
          result.issues.map((issue) => [pointerOf(issue.path), issueText(issue)]),
        ),
      },
    };
  }

  try {
    validateInput?.(result.input);
  } catch (error) {
    if (!(error instanceof RangeError || error instanceof TypeError)) {
      throw error;
    }

    return { problem: { kind: 'envelope' } };
  }

  return { input: result.input };
}

function previewFailure(code: string): string {
  switch (code) {
    case 'FORBIDDEN':
    case 'DECLINED':
    case 'UNAUTHORIZED':
      return 'The preview was refused.';
    case 'UNSUPPORTED':
      return 'This action cannot preview here.';
    case 'RESOURCE_LIMIT':
      return 'Too many active actions.';
    case 'RESET_REQUIRED':
      return 'The available actions changed. Close this dialog and select the action again.';
    default:
      return 'The preview could not be completed.';
  }
}

function problemText(problem: SubmissionProblem): string {
  switch (problem.kind) {
    case 'fields':
      return 'Correct the highlighted parameters.';
    case 'envelope':
      return 'The parameters exceed an action request limit or cannot be encoded. Shorten or simplify them.';
    case 'refused':
      return refusalText(problem);
  }
}

const UNDRAWN = 'The parameters cannot be shown.';
const AWAITED = 'Waiting for the answer.';

/** How long after an answer the lines about what an action would hit are read again: what they count moves while the form stands. */
export const FACTS_AGAIN_MS = 5_000;

/** One line about what the action would hit. Until the read answers the line stands, and one the answer did not say is not known. */
function factValue(fact: Fact | undefined, answered: boolean): ReactNode {
  if (fact === undefined) {
    return <Text tone="muted">{answered ? 'Not known' : '…'}</Text>;
  }

  // One line, so that the answer makes no line higher: a detail too long for it is cut in the middle.
  return (
    <span className={styles.fact}>
      {fact.tone === undefined ? (
        <span>{fact.value}</span>
      ) : (
        <Status role={fact.tone === 'error' ? 'error' : 'attention'}>{fact.value}</Status>
      )}
      {fact.detail === undefined ? null : (
        <span className={styles.factDetail}>
          <MiddleEllipsis>{fact.detail}</MiddleEllipsis>
        </span>
      )}
    </span>
  );
}

/**
 * Whether a person put something into the form: a value that is not what its field starts with. A field starts with what the action's own read put there (`fill`), else with the default its
 * schema states, so that a switch pressed and pressed back is no change.
 */
function typedInto(
  value: unknown,
  schema: SchemaProperty | undefined,
  fill: Readonly<Record<string, string | boolean>> | undefined,
  path: ReadonlyArray<string | number> = [],
): boolean {
  if (typeof value === 'object' && value !== null) {
    return Object.entries(value).some(([key, member]) =>
      Array.isArray(value)
        ? typedInto(member, schema?.type === 'array' ? schema.items : undefined, fill, [
            ...path,
            Number(key),
          ])
        : typedInto(
            member,
            schema?.type === 'object' ? schema.properties?.[key] : undefined,
            fill,
            [...path, key],
          ),
    );
  }

  return (
    value !== undefined &&
    value !== '' &&
    value !== (fill?.[pointerOf(path)] ?? defaultOf(schema?.default))
  );
}

/** What a press of Continue or Preview asks of the one draft the form reports. */
type Intent = 'continue' | 'preview';

export function ActionParameters({
  item,
  subject,
  targets = 1,
  items = [item],
  names,
  pluginName,
  blocked,
  validateInput,
  preview,
  autoPreview = false,
  refused,
  sending = false,
  stops = false,
  failure,
  again,
  typed,
  state,
  keep,
  onEdit,
  onSubmit,
  onCancel,
}: {
  readonly item: ActionItemV1;
  /** Names what the action runs on, when the form is opened away from the resource's own page. */
  readonly subject?: string | undefined;
  /** How many objects the input is sent for. */
  readonly targets?: number | undefined;
  /** The action's items, several for a batch, and the window's names of its connections: what says where it runs (`ActionSheet`). */
  readonly items?: readonly ActionItemV1[] | undefined;
  readonly names?: ConnectionNames | undefined;
  readonly pluginName?: string | undefined;
  /** Why the action cannot be sent now. The form stays with what was typed. */
  readonly blocked?: string | undefined;
  /** Preflight the exact dispatch envelope without closing or dispatching. */
  readonly validateInput?: ((input: Value) => void) | undefined;
  /** Present only for an action that can preview. Without it the dialog has no Preview step. */
  readonly preview?: PreviewAsk | undefined;
  /** Start the preview when the dialog opens: the person chose to preview, not to run. */
  readonly autoPreview?: boolean | undefined;
  /** The run of this form's last input, refused by field: the form opens on what was typed. */
  readonly refused?: Refused | undefined;
  /** The form was sent and waits for the first answer: its command is busy, nothing is sent twice, and Close leaves the run alone. */
  readonly sending?: boolean | undefined;
  /** While sending, the way out stops the run rather than leaving it to go on. */
  readonly stops?: boolean | undefined;
  /** Why the server refused what was sent last. */
  readonly failure?: string | undefined;
  /** In place of the submit of a form that can no longer be sent: opens it anew with what was typed. `null`: not yet. */
  readonly again?: ((typed: SchemaFormObject) => void) | null | undefined;
  /** What the form starts with. */
  readonly typed?: SchemaFormObject | undefined;
  /** Reads what stands in the fields now; made again when `version` changes, and dropped with the form. */
  readonly state?: FormStateSource | undefined;
  /** Hears every change of the draft. */
  readonly onEdit?: (() => void) | undefined;
  /** Hears the draft that the submitted input was read from. */
  readonly keep?: ((draft: SchemaFormObject) => void) | undefined;
  readonly onSubmit: (input: Value) => void;
  readonly onCancel: () => void;
}) {
  const { descriptor } = item;
  const schema = descriptor.paramsSchema;
  const revision = requiresSourceRevision(descriptor) ? item.expectedSourceRevision : undefined;
  const fields = useMemo(
    () => (schema === undefined ? [] : schemaFields(schema, revision !== undefined)),
    [schema, revision],
  );
  const additional = useMemo(
    () => (schema === undefined ? undefined : schemaAdditional(schema)),
    [schema],
  );
  // Without a field the person can fill, no form is drawn and the input is the empty one. An open schema takes members by name.
  const editable = additional !== undefined || fields.some((field) => field.readOnly !== true);
  const [draft, setDraft] = useState(refused?.draft ?? typed ?? EMPTY);
  // The fields the person changed: what a form opens with again was sent by them.
  const [touched] = useState(() => new Set(Object.keys(refused?.draft ?? typed ?? EMPTY)));
  const read = state?.read;
  const version = state?.version;
  const host = state?.host === true;
  // The newest answer, and whether the object had changed again before it arrived; `fresh` is the last one that arrived in time, which alone fills fields.
  const [answer, setAnswer] = useState<{
    readonly stands: FormState;
    readonly facts: Readonly<Record<string, Fact>>;
    readonly of: string | undefined;
    readonly round: number;
    readonly old: boolean;
  }>();
  const declared = state?.facts;
  const [round, setRound] = useState(0);
  const [fresh, setFresh] = useState<FormState>();
  // Where nothing can be sent (the object is gone, the action withdrawn), nothing is said to stand.
  // An answer is old from the moment the object moves on from the version it was read for, not only once the next one arrives.
  const old = answer !== undefined && (answer.old || answer.of !== version);
  const said = useMemo(
    () => (blocked === undefined && answer !== undefined ? liveOf(answer.stands, old) : undefined),
    [answer, blocked, old],
  );
  const live = useMemo(
    () => (schema === undefined ? said : liveLeft(schema, said)),
    [schema, said],
  );
  const fill = useMemo(() => fresh && schema && fillOf(fresh, schema), [fresh, schema]);
  // One read is in flight at a time, so that an object that changes faster than the read answers is not left with none: the next is made once this one answered,
  // for the version the object has then.
  const [asked, setAsked] = useState(version);
  if (answer !== undefined && answer.of === asked && answer.round === round && version !== asked) {
    setAsked(version);
  }

  // A read that declares lines counts what moves: it is made again a while after it settled, while the form can be sent. What a person holds down is known from the form's first moment.
  const counts = declared !== undefined && declared.length > 0;
  const [held] = useState(createHeld);
  useEffect(() => (counts ? held.listen() : undefined), [counts, held]);
  const newest = useRef(version);
  const open = useRef(blocked === undefined);
  useLayoutEffect(() => {
    newest.current = version;
    open.current = blocked === undefined;
  });
  // A read that fails, or answers what cannot be read, says nothing new: what an earlier one answered stays, as of when it was read.
  useEffect(() => {
    if (read === undefined || schema === undefined) {
      return undefined;
    }

    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The next read by the clock, armed only once this one has settled: none while something is held, for a window nobody sees, or for a form that cannot be sent.
    const again = () => {
      if (!open.current || held.any() || document.visibilityState === 'hidden') {
        timer = setTimeout(again, FACTS_AGAIN_MS);
      } else {
        setRound((last) => last + 1);
      }
    };

    // What a read says is shown once nothing is held, so that no number changes under a finger.
    const settle = (show: () => void) => {
      const apply = () => {
        if (!abort.signal.aborted) {
          show();
          if (counts) {
            timer = setTimeout(again, FACTS_AGAIN_MS);
          }
        }
      };

      if (counts) {
        held.after(apply);
      } else {
        apply();
      }
    };

    const answered = (stands: FormState, facts: Readonly<Record<string, Fact>>) => {
      settle(() => {
        const old = newest.current !== asked;
        setAnswer({ stands, facts, of: asked, round, old });
        if (!old) {
          setFresh(stands);
        }
      });
    };

    const nothingNew = () => {
      // A count that could not be read again is not the count that stands: its line says so.
      settle(() => {
        setAnswer((last) => ({
          stands: last?.stands ?? EMPTY_STATE,
          facts: {},
          of: asked,
          round,
          old: true,
        }));
      });
    };

    read(abort.signal).then((value) => {
      const stands = parseFormState(value, schema, host);
      if (stands === undefined) {
        nothingNew();
      } else {
        answered(stands, parseFormFacts(value, declared ?? []));
      }
    }, nothingNew);
    return () => {
      abort.abort();
      clearTimeout(timer);
    };
  }, [read, host, asked, schema, declared, round, counts, held]);
  /** The plugin's map against the form that draws `value`. */
  const refusalOf = (map: Refused['fields'], value: SchemaFormObject): SubmissionProblem => ({
    kind: 'refused',
    ...placeRefusal(
      map,
      { fields: editable ? fields : [], additional, draft: value },
      revision !== undefined,
      pluginName ?? item.ref.target.pluginID,
    ),
  });
  // A dialog opened to preview starts from the answer to its first question, so no effect has to set it.
  const [opening] = useState(() => {
    if (!autoPreview || preview === undefined || refused !== undefined) {
      return undefined;
    }

    return inputOf(descriptor, EMPTY, validateInput, revision);
  });
  const [problem, setProblem] = useState<SubmissionProblem | undefined>(() => {
    if (refused !== undefined) {
      return refusalOf(refused.fields, refused.draft);
    }

    return opening !== undefined && 'problem' in opening ? opening.problem : undefined;
  });
  // A refusal that arrives while the form stands, which kept what was typed, is marked as one it opens with; an answer
  // that names no field takes the marks of the one before.
  const [told, setTold] = useState(refused);
  if (told !== refused) {
    setTold(refused);
    setProblem(refused === undefined ? undefined : refusalOf(refused.fields, refused.draft));
  }

  const [step, setStep] = useState<PreviewStep>(
    opening !== undefined && 'input' in opening ? { status: 'loading' } : { status: 'idle' },
  );
  const [previewable, setPreviewable] = useState(preview !== undefined);
  // The schema needs a form that the form itself refused to draw (too large, or a shape it does not accept): nothing it could report is what a person saw.
  const [undrawn, setUndrawn] = useState(false);
  const question = useRef<{ key: string; abort: AbortController } | undefined>(undefined);
  // Only remember inputs that must remain blocked, and only for this dialog.
  const stopped = useRef<Map<string, Stopped> | undefined>(undefined);
  const intent = useRef<Intent>('continue');
  const root = useRef<HTMLDivElement>(null);
  const descriptionId = useId();
  const errors = problem === undefined || problem.kind === 'envelope' ? undefined : problem.errors;
  // A revision that moves under the form is said, and the last answer was for the revision before.
  const [opened] = useState(revision);
  const [basis, setBasis] = useState(revision);
  if (basis !== revision) {
    setBasis(revision);
    setStep({ status: 'idle' });
    setProblem(undefined);
  }

  // Only the person's own missing or unreadable values take the focus: nothing a plugin says moves it.
  useLayoutEffect(() => {
    if (problem?.kind === 'fields') {
      root.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    }
  }, [problem]);

  // The form refuses a schema it cannot draw (its budgets, a shape it does not accept) when it is given: the fields, not the draft, decide it.
  useLayoutEffect(() => {
    setUndrawn(editable && root.current?.querySelector('form') === null);
  }, [editable, fields]);

  // Closing the dialog, leaving it for another, or a new revision drops the question and its answer.
  useEffect(
    () => () => {
      question.current?.abort.abort();
      question.current = undefined;
    },
    [revision],
  );

  /** The exact input of this draft, or nothing after showing why not. */
  const readInput = (value: SchemaFormObject): Value | undefined => {
    const result = inputOf(descriptor, value, validateInput, revision);
    if ('problem' in result) {
      setProblem(result.problem);
      return undefined;
    }

    return result.input;
  };

  /** Ask the host about this input, read from `value`. The caller says "loading" if it is not already. */
  const ask = (input: Value, value: SchemaFormObject, asked: PreviewAsk) => {
    question.current?.abort.abort();
    const abort = new AbortController();
    const key = previewKey(input);
    question.current = { key, abort };
    asked(input, abort.signal).then(
      (answer) => {
        if (question.current?.abort !== abort) {
          return;
        }

        // The accepted answer replaces the last one, and with it the fields that one marked: an edit that changed nothing sent may have restored them.
        setProblem(undefined);
        if (answer === 'unknown') {
          (stopped.current ??= new Map()).set(key, { step: { status: 'unknown', restored: true } });
          setStep({ status: 'unknown' });
          return;
        }

        if (answer.blockers.length > 0) {
          (stopped.current ??= new Map()).set(key, {
            step: { status: 'ready', preview: answer, restored: true },
          });
        } else {
          stopped.current?.delete(key);
        }

        setStep({ status: 'ready', preview: answer });
      },
      (error: unknown) => {
        if (question.current?.abort !== abort) {
          return;
        }

        const parsed = parseAppError(error);
        const code = parsed.code ?? '';
        if (code === 'UNSUPPORTED' && !autoPreview) {
          // Dropping an optional step must not erase an earlier blocker.
          setPreviewable(false);
          const earlier = stopped.current?.get(key);
          setStep(earlier?.step ?? { status: 'idle' });
          setProblem(earlier?.problem);
          return;
        }

        const message = previewFailure(code);
        // Changed actions leave no field to mark: this form is the old action's.
        const marked =
          parsed.fields === undefined || code === 'RESET_REQUIRED'
            ? undefined
            : refusalOf(parsed.fields, value);
        (stopped.current ??= new Map()).set(key, {
          step: { status: 'failed', message, restored: true },
          problem: marked,
        });
        setStep({ status: 'failed', message });
        setProblem(marked);
      },
    );
  };

  // The first draft is the one the person chose to preview; later edits clear it instead.
  const openWithPreview = useEffectEvent(() => {
    if (opening !== undefined && 'input' in opening && preview !== undefined) {
      ask(opening.input, EMPTY, preview);
    }
  });
  useEffect(() => {
    openWithPreview();
  }, []);

  const block = previewBlock(step);
  // What was sent waits for its answer; what was typed and not sent is asked about before the window goes.
  const title = useActionTitle(items, targets, subject);
  useHeldDraft(!sending && typedInto(draft, schema, fill) ? title : undefined);

  /** Act on the draft the form reported, and on no other: what is read here is what is previewed or dispatched. */
  /** The draft as it is sent: what was left as it stood is not in it. */
  const sent = (value: SchemaFormObject) =>
    schema === undefined ? value : chosenOnly(value, schema, touched);

  const act = (mode: Intent, typedValue: SchemaFormObject) => {
    // Nothing is sent while the last send waits for its answer, by the button or by Enter in a field.
    if (sending) {
      return;
    }

    const value = sent(typedValue);

    const input = readInput(value);
    if (input === undefined) {
      return;
    }

    if (mode === 'preview') {
      if (preview !== undefined) {
        // The next answer replaces the last, and with it the fields the last one marked.
        setStep({ status: 'loading' });
        setProblem(undefined);
        ask(input, value, preview);
      }

      return;
    }

    if (block === undefined) {
      keep?.(value);
      onSubmit(input);
    }
  };

  /** A command of the footer goes through the form's own gate, so that it reports only a draft the form drew and found complete. */
  const request = (mode: Intent) => {
    if (!editable) {
      act(mode, EMPTY);
      return;
    }

    const form = root.current?.querySelector('form');
    if (form === null || form === undefined) {
      return;
    }

    intent.current = mode;
    try {
      form.requestSubmit();
    } finally {
      intent.current = 'continue';
    }
  };

  const change = (next: SchemaFormObject) => {
    onEdit?.();
    let known: SubmissionProblem | undefined;
    if (question.current !== undefined || stopped.current?.size) {
      const result = schema === undefined ? undefined : readParameters(schema, next, revision);
      const key = result !== undefined && 'input' in result ? previewKey(result.input) : undefined;
      const previous = key === undefined ? undefined : stopped.current?.get(key);
      known = previous?.problem;
      if (question.current === undefined || key !== question.current.key) {
        question.current?.abort.abort();
        question.current = undefined;
        setStep(previous?.step ?? { status: 'idle' });
      }
    }

    for (const name of touchedBy(draft, next, fill)) {
      touched.add(name);
    }

    setDraft(next);
    setProblem(known);
  };

  const revisionHelp = schema?.properties?.[EXPECTED_SOURCE_REVISION]?.description;
  const revisionError =
    problem?.kind === 'refused'
      ? problem.revision
      : errors?.[pointerOf([EXPECTED_SOURCE_REVISION])];
  return (
    <ActionSheet
      title={title}
      items={items}
      names={names}
      meta={autoPreview ? 'Preview' : undefined}
      data-ov-form=""
      describedBy={schema?.description ? descriptionId : undefined}
      onClose={onCancel}
      holdTop={sending || failure !== undefined}
      footer={
        // The refusal stands with the buttons, outside what scrolls: in view wherever the person is in a long form. What was typed, and the way to close, stay where they are (the sheet holds its top edge from the send on).
        <Stack gap={8} align="stretch">
          {failure === undefined || sending ? null : (
            <div className={styles.refusal}>
              <Notice tone="error" live="alert">
                {failure}
              </Notice>
            </div>
          )}
          <FormActions
            tone={descriptor.effect === 'destructive' ? 'danger' : undefined}
            cancel={{ label: sending && !stops ? 'Close' : 'Cancel', onSelect: onCancel }}
            secondary={
              again === undefined && previewable && step.status !== 'unknown'
                ? [
                    {
                      label: 'Preview',
                      onSelect: () => {
                        request('preview');
                      },
                      busy: step.status === 'loading',
                      disabledReason: sending
                        ? AWAITED
                        : (blocked ?? (undrawn ? UNDRAWN : undefined)),
                    },
                  ]
                : undefined
            }
            primary={
              again === undefined
                ? {
                    label: actionVerb(items[0], targets, subject),
                    onSelect: () => {
                      request('continue');
                    },
                    busy: sending,
                    disabledReason: sending ? AWAITED : (blocked ?? (undrawn ? UNDRAWN : block)),
                  }
                : {
                    label: 'Open again',
                    onSelect: () => {
                      again?.(sent(draft));
                    },
                    disabledReason: again === null ? 'Not ready yet.' : undefined,
                  }
            }
          />
        </Stack>
      }
    >
      <div
        ref={root}
        className={styles.body}
        // An Enter still held from the press that opened the form, or from before its plan was shown, submits nothing.
        onKeyDownCapture={(event) => {
          if (event.key === 'Enter' && event.repeat) {
            event.preventDefault();
            event.stopPropagation();
          }
        }}
      >
        <Stack gap={12} align="stretch">
          {schema?.description ? (
            <div id={descriptionId}>
              <Text as="p">{schema.description}</Text>
            </div>
          ) : null}
          {blocked !== undefined && (
            <Notice tone="error" live="alert">
              {blocked}
            </Notice>
          )}
          {blocked === undefined && opened !== revision && (
            <Notice tone="warning" live="status">
              This resource changed after the form opened. Check what you typed.
            </Notice>
          )}
          {problem !== undefined && (
            <Notice tone="error" live="alert">
              {problemText(problem)}
            </Notice>
          )}
          {revision === undefined ? null : (
            <Field
              label={worded(EXPECTED_SOURCE_REVISION)}
              required
              layout="stacked"
              help={revisionHelp}
              message={
                revisionError === undefined ? undefined : { kind: 'error', text: revisionError }
              }
            >
              <TextArea rows={1} mono readOnly value={revision} onValueChange={() => undefined} />
            </Field>
          )}
          {declared === undefined || declared.length === 0 ? null : (
            <KeyValue
              rows={declared.map(({ key, label }) => ({
                id: key,
                label,
                value: factValue(
                  blocked === undefined ? answer?.facts[key] : undefined,
                  blocked !== undefined || answer !== undefined,
                ),
              }))}
            />
          )}
          {editable ? (
            <SchemaForm
              label="Parameters"
              unsetLabel="Default"
              live={live}
              fill={fill}
              fields={fields}
              additional={additional}
              // The form is the yes: a run that destroys is sent by a press of its button, never by a key that was on its way to a field.
              enterSubmits={descriptor.effect !== 'destructive'}
              value={draft}
              onValueChange={change}
              errors={errors}
              onSubmit={({ value }) => {
                act(intent.current, value);
              }}
            />
          ) : null}
          {previewable || step.status !== 'idle' ? (
            <ActionPreviewResult step={step} pluginName={pluginName ?? item.ref.target.pluginID} />
          ) : null}
        </Stack>
      </div>
    </ActionSheet>
  );
}
