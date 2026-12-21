import { Field, FormActions, Notice, SchemaForm, Sheet, Stack, Text, TextArea, type SchemaFormObject } from '@omniviewdev/kit';
import { parseAppError, type Value } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useEffectEvent, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { ActionPreviewResult, previewBlock, type PreviewStep } from './ActionPreview';
import {
  emptyParameters, EXPECTED_SOURCE_REVISION, pointerOf, readParameters, requiresSourceRevision, type ParameterIssue,
} from './parameters';
import { schemaAdditional, schemaFields } from './schemaModel';
import type { ActionItemV1 } from './types';
import styles from './ActionParameters.module.css';

/** Asks the host what the action would do with exactly this input. It never runs the action. */
export type PreviewAsk = (input: Value, signal: AbortSignal) => Promise<ActionPreview | 'unknown'>;

/** The sentences of the fields that stand in the way, by JSON Pointer. */
type Errors = Readonly<Record<string, string>>;
type SubmissionProblem = { readonly kind: 'fields'; readonly errors: Errors } | { readonly kind: 'envelope' };

const EMPTY: SchemaFormObject = Object.freeze({});

function issueText(issue: ParameterIssue): string {
  switch (issue.code) {
    case 'required': return 'Enter a value.';
    case 'closed': return 'This schema requires a property it does not allow.';
    case 'type': return 'This value is not what the schema says it is.';
    case 'enum': return 'Choose an allowed value.';
    case 'integer': return 'Enter a whole number.';
    case 'number': return 'Enter a decimal number.';
    case 'finite': return 'Enter a finite number.';
    case 'inexact': return 'This number cannot be sent exactly. Enter fewer digits.';
    case 'integer-range': return 'Enter a whole number in the signed or unsigned 64-bit range.';
    case 'min-length': return `Enter at least ${issue.limit} ${issue.limit === '1' ? 'character' : 'characters'}.`;
    case 'minimum': return `Enter a number at or above the minimum (${issue.limit}).`;
    case 'maximum': return `Enter a number at or below the maximum (${issue.limit}).`;
    case 'unicode': return 'Enter valid Unicode text.';
    case 'depth': return 'This value is nested too deeply.';
  }
}

// Compare the tagged input, not draft text or property insertion order. The
// transport distinguishes double -0 from 0, unlike plain JSON.stringify.
function previewKey(input: Value): string {
  return JSON.stringify(input, function (this: { kind?: string }, key, value: unknown) {
    if (key === 'value' && this.kind === 'map') {
      const entries = Object.entries(value as Record<string, Value>);
      return Object.fromEntries(entries.sort(([a], [b]) => a < b ? -1 : a === b ? 0 : 1));
    }

    return Object.is(value, -0) ? '-0' : value;
  });
}

/** Read a draft of the form as the run would send it, or say why it cannot be sent. Reads and sets nothing. */
function inputOf(
  descriptor: ActionItemV1['descriptor'], draft: SchemaFormObject, validateInput: ((input: Value) => void) | undefined, revision: string | undefined,
): { readonly input: Value } | { readonly problem: SubmissionProblem } {
  const { paramsSchema } = descriptor;
  const result = paramsSchema === undefined ? { input: emptyParameters(descriptor) } : readParameters(paramsSchema, draft, revision);
  if ('issues' in result) {
    return { problem: { kind: 'fields', errors: Object.fromEntries(result.issues.map((issue) => [pointerOf(issue.path), issueText(issue)])) } };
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
    case 'FORBIDDEN': case 'DECLINED': case 'UNAUTHORIZED': return 'The preview was refused.';
    case 'UNSUPPORTED': return 'This action cannot preview here.';
    case 'RESOURCE_LIMIT': return 'Too many active actions.';
    case 'RESET_REQUIRED': return 'The available actions changed. Close this dialog and select the action again.';
    default: return 'The preview could not be completed.';
  }
}

const UNDRAWN = 'The parameters cannot be shown.';

/** What a press of Continue or Preview asks of the one draft the form reports. */
type Intent = 'continue' | 'preview';

export function ActionParameters({ item, pluginName, validateInput, preview, autoPreview = false, onSubmit, onCancel }: {
  readonly item: ActionItemV1;
  readonly pluginName?: string | undefined;
  /** Preflight the exact dispatch envelope without closing or dispatching. */
  readonly validateInput?: ((input: Value) => void) | undefined;
  /** Present only for an action that can preview. Without it the dialog has no Preview step. */
  readonly preview?: PreviewAsk | undefined;
  /** Start the preview when the dialog opens: the person chose to preview, not to run. */
  readonly autoPreview?: boolean | undefined;
  readonly onSubmit: (input: Value) => void;
  readonly onCancel: () => void;
}) {
  const { descriptor } = item;
  const schema = descriptor.paramsSchema;
  const revision = requiresSourceRevision(descriptor) ? item.expectedSourceRevision : undefined;
  const fields = useMemo(() => schema === undefined ? [] : schemaFields(schema, revision !== undefined), [schema, revision]);
  const additional = useMemo(() => schema === undefined ? undefined : schemaAdditional(schema), [schema]);
  // Without a field the person can fill, no form is drawn and the input is the empty one. An open schema takes members by name.
  const editable = additional !== undefined || fields.some((field) => field.readOnly !== true);
  const [draft, setDraft] = useState(EMPTY);
  // A dialog opened to preview starts from the answer to its first question, so no effect has to set it.
  const [opening] = useState(() => {
    if (!autoPreview || preview === undefined) {
      return undefined;
    }

    return inputOf(descriptor, EMPTY, validateInput, revision);
  });
  const [problem, setProblem] = useState<SubmissionProblem | undefined>(opening !== undefined && 'problem' in opening ? opening.problem : undefined);
  const [step, setStep] = useState<PreviewStep>(opening !== undefined && 'input' in opening ? { status: 'loading' } : { status: 'idle' });
  const [previewable, setPreviewable] = useState(preview !== undefined);
  // The schema needs a form that the form itself refused to draw (too large, or a shape it does not accept): nothing it could report is what a person saw.
  const [undrawn, setUndrawn] = useState(false);
  const question = useRef<{ key: string; abort: AbortController } | undefined>(undefined);
  // Only remember inputs that must remain blocked, and only for this dialog.
  const stopped = useRef<Map<string, PreviewStep> | undefined>(undefined);
  const intent = useRef<Intent>('continue');
  const root = useRef<HTMLDivElement>(null);
  const descriptionId = useId();
  const errors = problem?.kind === 'fields' ? problem.errors : undefined;

  useLayoutEffect(() => {
    if (errors !== undefined) {
      root.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    }
  }, [errors]);

  // The form refuses a schema it cannot draw (its budgets, a shape it does not accept) when it is given: the fields, not the draft, decide it.
  useLayoutEffect(() => {
    setUndrawn(editable && root.current?.querySelector('form') === null);
  }, [editable, fields]);

  // Closing the dialog, or leaving it for another, drops the question and its answer.
  useEffect(() => () => {
    question.current?.abort.abort();
    question.current = undefined;
  }, []);

  /** The exact input of this draft, or nothing after showing why not. */
  const readInput = (value: SchemaFormObject): Value | undefined => {
    const result = inputOf(descriptor, value, validateInput, revision);
    if ('problem' in result) {
      setProblem(result.problem);
      return undefined;
    }

    return result.input;
  };

  /** Ask the host about this input. The caller says "loading" if it is not already. */
  const ask = (input: Value, asked: PreviewAsk) => {
    question.current?.abort.abort();
    const abort = new AbortController();
    const key = previewKey(input);
    question.current = { key, abort };
    asked(input, abort.signal).then(
      (answer) => {
        if (question.current?.abort !== abort) {
          return;
        }

        if (answer === 'unknown') {
          (stopped.current ??= new Map()).set(key, { status: 'unknown', restored: true });
          setStep({ status: 'unknown' });
          return;
        }

        if (answer.blockers.length > 0) {
          (stopped.current ??= new Map()).set(key, { status: 'ready', preview: answer, restored: true });
        } else {
          stopped.current?.delete(key);
        }

        setStep({ status: 'ready', preview: answer });
      },
      (error: unknown) => {
        if (question.current?.abort !== abort) {
          return;
        }

        const code = parseAppError(error).code ?? '';
        if (code === 'UNSUPPORTED' && !autoPreview) {
          // Dropping an optional step must not erase an earlier blocker.
          setPreviewable(false);
          setStep(stopped.current?.get(key) ?? { status: 'idle' });
          return;
        }

        const message = previewFailure(code);
        (stopped.current ??= new Map()).set(key, { status: 'failed', message, restored: true });
        setStep({ status: 'failed', message });
      },
    );
  };

  // The first draft is the one the person chose to preview; later edits clear it instead.
  const openWithPreview = useEffectEvent(() => {
    if (opening !== undefined && 'input' in opening && preview !== undefined) {
      ask(opening.input, preview);
    }
  });
  useEffect(() => {
    openWithPreview();
  }, []);

  const block = previewBlock(step);

  /** Act on the draft the form reported, and on no other: what is read here is what is previewed or dispatched. */
  const act = (mode: Intent, value: SchemaFormObject) => {
    const input = readInput(value);
    if (input === undefined) {
      return;
    }

    if (mode === 'preview') {
      if (preview !== undefined) {
        setStep({ status: 'loading' });
        ask(input, preview);
      }

      return;
    }

    if (block === undefined) {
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
    if (question.current !== undefined || stopped.current?.size) {
      const result = schema === undefined ? undefined : readParameters(schema, next, revision);
      const key = result !== undefined && 'input' in result ? previewKey(result.input) : undefined;
      if (question.current === undefined || key !== question.current.key) {
        question.current?.abort.abort();
        question.current = undefined;
        const previous = key === undefined ? undefined : stopped.current?.get(key);
        setStep(previous ?? { status: 'idle' });
      }
    }

    setDraft(next);
    setProblem(undefined);
  };

  const revisionHelp = schema?.properties?.[EXPECTED_SOURCE_REVISION]?.description ?? 'From the displayed resource.';
  const revisionError = errors?.[pointerOf([EXPECTED_SOURCE_REVISION])];
  return (
    <Sheet
      title={descriptor.label || descriptor.id}
      meta={autoPreview ? 'Preview' : 'Action parameters'}
      data-ov-form=""
      size="narrow"
      describedBy={schema?.description ? descriptionId : undefined}
      onClose={onCancel}
      footer={(
        <FormActions
          cancel={{ label: 'Cancel', onSelect: onCancel }}
          secondary={previewable && step.status !== 'unknown' ? [{
            label: 'Preview',
            onSelect: () => {
              request('preview');
            },
            busy: step.status === 'loading',
            disabledReason: undrawn ? UNDRAWN : undefined,
          }] : undefined}
          primary={{
            label: 'Continue',
            onSelect: () => {
              request('continue');
            },
            disabledReason: undrawn ? UNDRAWN : block,
          }}
        />
      )}
    >
      <div ref={root} className={styles.body}>
        <Stack gap={12} align="stretch">
          {schema?.description ? <div id={descriptionId}><Text as="p">{schema.description}</Text></div> : null}
          {problem !== undefined && (
            <Notice tone="error" live="alert">
              {problem.kind === 'fields'
                ? 'Correct the highlighted parameters before continuing.'
                : 'The parameters exceed an action request limit or cannot be encoded. Shorten or simplify them.'}
            </Notice>
          )}
          {revision === undefined ? null : (
            <Field
              label={EXPECTED_SOURCE_REVISION} required layout="stacked" help={revisionHelp}
              message={revisionError === undefined ? undefined : { kind: 'error', text: revisionError }}
            >
              <TextArea rows={1} mono readOnly value={revision} onValueChange={() => undefined} />
            </Field>
          )}
          {editable
            ? (
              <SchemaForm
                label="Parameters"
                fields={fields}
                additional={additional}
                value={draft}
                onValueChange={change}
                errors={errors}
                onSubmit={({ value }) => {
                  act(intent.current, value);
                }}
              />
            )
            : revision === undefined ? <Text as="p" tone="muted">This action has no parameters.</Text> : null}
          {previewable || step.status !== 'idle' ? <ActionPreviewResult step={step} pluginName={pluginName ?? item.ref.target.pluginID} /> : null}
        </Stack>
      </div>
    </Sheet>
  );
}
