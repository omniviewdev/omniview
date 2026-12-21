import { Button, Field, FormActions, Notice, Select, Sheet, Stack, Text, TextArea, TextInput, type FieldMessage } from '@omniviewdev/kit';
import { parseAppError, type SchemaProperty, type Value } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { ActionPreviewResult, previewBlock, type PreviewStep } from './ActionPreview';
import {
  emptyParameters, EXPECTED_SOURCE_REVISION, MAX_PARAMETER_DEPTH, objectDraft, parameterDraft, readParameters, requiresSourceRevision,
  type ObjectDraft, type ParameterDraft, type ParameterIssue, type ParameterPath, type TypedDraft,
} from './parameters';
import type { ActionItemV1 } from './types';
import styles from './ActionParameters.module.css';

/** Asks the host what the action would do with exactly this input. It never runs the action. */
export type PreviewAsk = (input: Value, signal: AbortSignal) => Promise<ActionPreview>;

type IssueMap = ReadonlyMap<string, ParameterIssue>;
type SubmissionProblem = { readonly kind: 'fields'; readonly issues: IssueMap } | { readonly kind: 'envelope' };
type EditorContext = { readonly issues: IssueMap | undefined; readonly submit: () => void };
type EditorProps<Draft> = {
  readonly draft: Draft;
  readonly onChange: (draft: Draft) => void;
  readonly path: ParameterPath;
  readonly label: string;
  readonly required?: boolean | undefined;
  readonly description?: string | undefined;
  readonly context: EditorContext;
};

const BOOLEANS = [{ value: 'true', label: 'True' }, { value: 'false', label: 'False' }];
const NESTING_LIMIT = <Text variant="caption" tone="muted">Maximum nesting depth reached.</Text>;
const VALUE_TYPES: ReadonlyArray<{ readonly value: string; readonly label: string; readonly schema?: SchemaProperty }> = [
  { value: 'string', label: 'String', schema: { type: 'string' } },
  { value: 'integer', label: 'Integer', schema: { type: 'integer' } },
  { value: 'number', label: 'Number', schema: { type: 'number' } },
  { value: 'boolean', label: 'Boolean', schema: { type: 'boolean' } },
  { value: 'object', label: 'Object', schema: { type: 'object' } },
  { value: 'array', label: 'Array', schema: { type: 'array' } },
  { value: 'null', label: 'Null' },
];

function issueText(issue: ParameterIssue): string {
  switch (issue.code) {
    case 'required': return 'Enter a value.';
    case 'closed': return 'This schema requires a property it does not allow.';
    case 'choice': return 'Choose a value.';
    case 'enum': return 'Choose an allowed value.';
    case 'integer': return 'Enter a whole number.';
    case 'number': return 'Enter a decimal number.';
    case 'finite': return 'Enter a finite number.';
    case 'integer-range': return 'Enter a whole number in the signed or unsigned 64-bit range.';
    case 'min-length': return `Enter at least ${issue.limit} ${issue.limit === '1' ? 'character' : 'characters'}.`;
    case 'minimum': return `Enter a number at or above the minimum (${issue.limit}).`;
    case 'maximum': return `Enter a number at or below the maximum (${issue.limit}).`;
    case 'invalid-key': return 'Enter a property name with valid Unicode text.';
    case 'duplicate-key': return 'A property with this name already exists.';
    case 'unicode': return 'Enter valid Unicode text.';
    case 'depth': return 'This value is nested too deeply.';
  }
}

function fieldMessage(context: EditorContext, path: ParameterPath): FieldMessage | undefined {
  const issue = context.issues?.get(JSON.stringify(path));
  return issue === undefined ? undefined : { kind: 'error', text: issueText(issue) };
}

function Group({ label, description, required, children }: {
  readonly label: string;
  readonly description?: string | undefined;
  readonly required?: boolean | undefined;
  readonly children: ReactNode;
}) {
  const helpId = useId();
  return (
    <fieldset className={styles.group} aria-describedby={description ? helpId : undefined}>
      <legend><Text variant="title">{label}{required && <span aria-hidden="true"> *</span>}</Text></legend>
      <Stack gap={8} align="stretch">
        {description ? <div id={helpId}><Text variant="caption" tone="muted">{description}</Text></div> : null}
        {children}
      </Stack>
    </fieldset>
  );
}

function ObjectFields({ draft, onChange, path, context, expectedSourceRevision }: {
  readonly draft: ObjectDraft;
  readonly onChange: (draft: ObjectDraft) => void;
  readonly path: ParameterPath;
  readonly context: EditorContext;
  readonly expectedSourceRevision?: string | undefined;
}) {
  return (
    <Stack gap={12} align="stretch">
      {draft.fields.map(({ name, schema, required, value }) => {
        if (name === EXPECTED_SOURCE_REVISION && expectedSourceRevision !== undefined) {
          return (
            <Field key={name} label={name} required layout="stacked" help={schema?.description ?? 'From the displayed resource.'} message={fieldMessage(context, [name])}>
              <TextArea rows={1} mono readOnly value={expectedSourceRevision} onValueChange={() => undefined} />
            </Field>
          );
        }

        const change = (next: ParameterDraft | undefined) => {
          onChange({
            ...draft, fields: draft.fields.map((field) => field.name === name ? { ...field, value: next } : field),
          }); 
        };

        if (value === undefined && required) {
          return <Notice key={name} tone="error">{`${name}: ${issueText({ code: 'closed', path })}`}</Notice>;
        }

        return (
          <Stack key={name} gap={4} align="stretch">
            {!required && (
              <div><Button variant="ghost" onClick={() => {
                change(value === undefined ? parameterDraft(schema) : undefined); 
              }}>
                {`${value === undefined ? 'Add' : 'Remove'} ${name}`}
              </Button></div>
            )}
            {value !== undefined
              ? <ParameterEditor draft={value} onChange={change} path={[...path, name]} label={name} required={required} description={schema?.description} context={context} />
              : schema?.description ? <Text variant="caption" tone="muted">{schema.description}</Text> : null}
          </Stack>
        );
      })}
      {draft.extras.map(({ id, name, value }, index) => {
        const label = `Property ${index + 1}`;
        const valuePath = [...path, id];
        return (
          <Group key={id} label={label}>
            <Field label={`${label} name`} required layout="stacked" message={fieldMessage(context, [...valuePath, 'name'])}>
              <TextArea rows={1} value={name ?? ''} onValueChange={(next) => {
                onChange({
                  ...draft, extras: draft.extras.map((extra) => extra.id === id ? { ...extra, name: next } : extra),
                }); 
              }} onCommit={context.submit} />
            </Field>
            <ChoiceEditor draft={value} onChange={(next) => {
              onChange({
                ...draft, extras: draft.extras.map((extra) => extra.id === id ? { ...extra, value: next } : extra),
              }); 
            }} path={valuePath} label={`${label} value`} required context={context} />
            <div><Button variant="ghost" onClick={() => {
              onChange({ ...draft, extras: draft.extras.filter((extra) => extra.id !== id) }); 
            }}>{`Remove property ${index + 1}`}</Button></div>
          </Group>
        );
      })}
      {!draft.open ? null : path.length >= MAX_PARAMETER_DEPTH ? NESTING_LIMIT : (
        <div><Button variant="ghost" onClick={() => {
          onChange({
            ...draft,
            nextID: draft.nextID + 1,
            extras: [...draft.extras, { id: draft.nextID, name: undefined, value: parameterDraft(undefined) }],
          }); 
        }}>Add property</Button></div>
      )}
    </Stack>
  );
}

function ArrayFields({ draft, onChange, path, context }: EditorProps<Extract<TypedDraft, { kind: 'array' }>>) {
  return (
    <>
      {draft.rows.map(({ id, value }, index) => (
        <Stack key={id} gap={4} align="stretch">
          <ParameterEditor draft={value} onChange={(next) => {
            onChange({
              ...draft, rows: draft.rows.map((row) => row.id === id ? { ...row, value: next } : row),
            }); 
          }} path={[...path, id]} label={`Item ${index + 1}`} required description={draft.schema.items?.description} context={context} />
          <div><Button variant="ghost" onClick={() => {
            onChange({ ...draft, rows: draft.rows.filter((row) => row.id !== id) }); 
          }}>{`Remove item ${index + 1}`}</Button></div>
        </Stack>
      ))}
      {path.length >= MAX_PARAMETER_DEPTH ? NESTING_LIMIT : (
        <div><Button variant="ghost" onClick={() => {
          onChange({
            ...draft,
            nextID: draft.nextID + 1,
            rows: [...draft.rows, { id: draft.nextID, value: parameterDraft(draft.schema.items) }],
          }); 
        }}>Add item</Button></div>
      )}
    </>
  );
}

function ChoiceEditor({ draft, onChange, path, label, required, description, context }: EditorProps<Extract<ParameterDraft, { kind: 'choice' }>>) {
  const value = draft.value;
  return (
    <Stack gap={4} align="stretch">
      <Field label={`${label} type`} required={required} layout="stacked" help={description} message={value === undefined ? fieldMessage(context, path) : undefined}>
        <Select value={value?.kind === 'numeric' ? value.schema.type : value?.kind ?? ''} placeholder="Choose a type" options={VALUE_TYPES} onValueChange={(next) => {
          const choice = VALUE_TYPES.find((type) => type.value === next);
          if (choice !== undefined) {
            onChange({ ...draft, value: choice.schema === undefined ? { kind: 'null' } : parameterDraft(choice.schema) });
          }
        }} />
      </Field>
      {value === undefined || value.kind === 'null' ? null : (
        <TypedEditor draft={value} onChange={(next) => {
          onChange({ ...draft, value: next }); 
        }} path={path} label={label} required={required} context={context} />
      )}
    </Stack>
  );
}

function TypedEditor({ draft, onChange, path, label, required, description, context }: EditorProps<TypedDraft>) {
  if (draft.kind === 'object' || draft.kind === 'array') {
    return (
      <Group label={label} required={required} description={description}>
        {draft.kind === 'object'
          ? <ObjectFields draft={draft} onChange={onChange} path={path} context={context} />
          : <ArrayFields draft={draft} onChange={onChange} path={path} label={label} context={context} />}
      </Group>
    );
  }

  if (draft.kind === 'null') {
    return null;
  }

  const message = fieldMessage(context, path);
  const help = description ?? (draft.kind === 'numeric' && draft.schema.type === 'number' ? 'Use a decimal point or exponent for a floating-point value.' : undefined);
  let control: ReactNode;
  if (draft.kind === 'boolean') {
    control = <Select value={draft.value === undefined ? '' : String(draft.value)} placeholder="Choose true or false" options={BOOLEANS} onValueChange={(next) => {
      onChange({ ...draft, value: next === 'true' }); 
    }} />;
  } else if (draft.kind === 'numeric') {
    control = <TextInput mono value={draft.text} onValueChange={(text) => {
      onChange({ ...draft, text }); 
    }} onCommit={context.submit} />;
  } else {
    const choices = draft.schema.enum;
    control = choices === undefined
      ? <TextArea rows={2} value={draft.text ?? ''} onValueChange={(text) => {
        onChange({ ...draft, text }); 
      }} onCommit={context.submit} />
      : <Select
        value={draft.text === undefined ? '' : String(choices.indexOf(draft.text))}
        options={choices.map((text, index) => ({ label: JSON.stringify(text), value: String(index) }))}
        placeholder="Choose a value"
        onValueChange={(next) => {
          onChange({ ...draft, text: choices[Number(next)] }); 
        }}
      />;
  }

  return <Field label={label} required={required} layout="stacked" help={help} message={message}>{control}</Field>;
}

function ParameterEditor(props: EditorProps<ParameterDraft>) {
  return props.draft.kind === 'choice' ? <ChoiceEditor {...props} draft={props.draft} /> : <TypedEditor {...props} draft={props.draft} />;
}

function previewFailure(error: unknown): string {
  switch (parseAppError(error).code) {
    case 'FORBIDDEN': case 'DECLINED': return 'The preview was refused.';
    case 'RESET_REQUIRED': return 'The available actions changed. Close this dialog and select the action again.';
    default: return 'The preview could not be completed.';
  }
}

export function ActionParameters({ item, validateInput, preview, autoPreview = false, onSubmit, onCancel }: {
  readonly item: ActionItemV1;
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
  const [draft, setDraft] = useState(() => schema === undefined ? undefined : objectDraft(schema, revision));
  const [problem, setProblem] = useState<SubmissionProblem>();
  const [step, setStep] = useState<PreviewStep>({ status: 'idle' });
  // The step is `unsupported` once the host says this action cannot preview here: the step then goes away and the run is the ordinary one.
  const [previewable, setPreviewable] = useState(preview !== undefined);
  const inFlight = useRef<AbortController | undefined>(undefined);
  const root = useRef<HTMLDivElement>(null);
  const descriptionId = useId();
  const issues = problem?.kind === 'fields' ? problem.issues : undefined;

  useLayoutEffect(() => {
    if (issues !== undefined) {
      root.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    }
  }, [issues]);

  // Closing the dialog, or leaving it for another, drops the question and its answer.
  useEffect(() => () => {
    inFlight.current?.abort();
  }, []);

  /** The exact input of the dialog now, or nothing after showing why not. */
  const readInput = (): Value | undefined => {
    const result = draft === undefined ? { input: emptyParameters(descriptor) } : readParameters(draft);
    if ('issues' in result) {
      setProblem({ kind: 'fields', issues: new Map(result.issues.map((issue) => [JSON.stringify(issue.path), issue])) });
      return undefined;
    }

    try {
      validateInput?.(result.input);
    } catch (error) {
      if (!(error instanceof RangeError || error instanceof TypeError)) {
        throw error;
      }

      setProblem({ kind: 'envelope' });
      return undefined;
    }

    return result.input;
  };

  const startPreview = () => {
    const input = readInput();
    if (input === undefined || preview === undefined) {
      return;
    }

    inFlight.current?.abort();
    const abort = new AbortController();
    inFlight.current = abort;
    setStep({ status: 'loading' });
    const key = JSON.stringify(input);
    preview(input, abort.signal).then(
      (answer) => {
        if (inFlight.current === abort) {
          setStep({ status: 'ready', input: key, preview: answer });
        }
      },
      (error: unknown) => {
        if (inFlight.current !== abort) {
          return;
        }

        // The host answers UNSUPPORTED when the plugin does not state the dry-run trait: this action has no preview arm here.
        if (parseAppError(error).code === 'UNSUPPORTED') {
          setPreviewable(false);
          setStep({ status: 'idle' });
        } else {
          setStep({ status: 'failed', message: previewFailure(error) });
        }
      },
    );
  };

  useEffect(() => {
    if (autoPreview) {
      startPreview();
    }
    // The first draft is the one the person chose to preview; later edits clear it instead.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const block = previewable ? previewBlock(step) : undefined;

  const submit = () => {
    const input = readInput();
    if (input === undefined) {
      return;
    }

    // A confirmation is for the inputs that were previewed, and for nothing a preview did not cover.
    if (block !== undefined) {
      return;
    }

    if (step.status === 'ready' && step.input !== JSON.stringify(input)) {
      inFlight.current?.abort();
      setStep({ status: 'idle' });
      return;
    }

    onSubmit(input);
  };

  const change = (next: ObjectDraft) => {
    // An edit makes any preview stale: drop the answer and the question before the person can continue.
    inFlight.current?.abort();
    inFlight.current = undefined;
    setStep({ status: 'idle' });
    setDraft(next);
    setProblem(undefined);
  };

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
          secondary={previewable ? [{ label: 'Preview', onSelect: startPreview, busy: step.status === 'loading' }] : undefined}
          primary={{ label: 'Continue', onSelect: submit, disabledReason: block }}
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
          {draft === undefined || (!draft.open && draft.fields.length === 0)
            ? <Text as="p" tone="muted">This action has no parameters.</Text>
            : <ObjectFields draft={draft} onChange={change} path={[]} context={{ issues, submit }} expectedSourceRevision={revision} />}
          {previewable ? <ActionPreviewResult step={step} /> : null}
        </Stack>
      </div>
    </Sheet>
  );
}
