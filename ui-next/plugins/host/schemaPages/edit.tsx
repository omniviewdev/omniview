import { Button, CodeEditor, FormActions, LoadingRegion, Notice, SchemaForm, SegmentedControl, Sheet, Stack, Text, type EditorSchema, type SchemaFormObject } from '@omniviewdev/kit';
import { jsonToValue, type HostRecord, type ResourceType, type Value } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { applyResource, previewAction, type ActionPreview, type ApplyOutcome, type ApplyRequest } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { parseAppError } from '../../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { changedPointers, DRAFT_TEXT_LIMIT, editRefusal, editsOf, parseYaml, rebase, shownPath, shownValue, yamlTextOf, type Conflict, type Edit, type Kept } from './editDraft';
import styles from './edit.module.css';
import { Review } from './review';
import { useVouchedSchema } from './schema';
import { formModelOf, formValueOf, readOnlyChange, type TypeForm } from './typeSchema';

// An edit of one object on the host's page of it, as a form or as YAML. The draft is held here and nowhere else: it goes when the sheet does. It is of the incarnation it began from, and is sent against the latest record of that
// incarnation with only the places the person changed put onto it. Review asks the host what the write would change; Continue runs the host's apply, which asks the person in its own window. Nothing here writes by another path.

const APPLY = 'omniview/resource.apply.v1';
/** The most places named of what changed underneath. */
const NAMED = 10;

const UNSURE = 'The outcome is unknown: the change may have been saved. Check the object before you try again.';

type Step =
  | { readonly kind: 'edit' }
  | { readonly kind: 'previewing' }
  | { readonly kind: 'review' | 'applying'; readonly preview: ActionPreview; readonly edits: readonly Edit[] };

/** What the sheet says went wrong. `since`: the body the write was built on, to name what changed from it. */
type Problem = { readonly message: string; readonly since?: Value };

const EDITING: Step = { kind: 'edit' };

export type EditSheetProps = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: ResourceType;
  /** The record the draft began from, and the one the page holds now. */
  readonly base: HostRecord;
  readonly latest: HostRecord | undefined;
  readonly name: string;
  readonly refresh: () => void;
  /** The draft is thrown away. `unsure`: a write was on its way and the host has not said what came of it. */
  readonly onClose: (unsure: boolean) => void;
  /** The host answered that the object was written. */
  readonly onSaved: () => void;
};

function Conflicts({ conflicts, onKeep }: { readonly conflicts: readonly Conflict[]; readonly onKeep: (conflict: Conflict) => void }) {
  return (
    <ul className={styles.conflicts} aria-label="Changed underneath">
      {conflicts.slice(0, NAMED).map((conflict) => (
        <li key={conflict.pointer}>
          <Stack gap={4} align="start">
            <div className={styles.value}>
              <Text as="p" selectable>
                {`${shownPath(conflict.pointer)} changed underneath. Now: ${conflict.orphaned ? 'what held it is gone' : shownValue(conflict.current)}. Your value: ${shownValue(conflict.mine)}.`}
              </Text>
            </div>
            <Button size="compact" description={shownPath(conflict.pointer)} onClick={() => {
              onKeep(conflict);
            }}>Keep my value</Button>
          </Stack>
        </li>
      ))}
      {conflicts.length > NAMED ? <li><Text tone="muted">{`${String(conflicts.length - NAMED)} more places changed underneath`}</Text></li> : null}
    </ul>
  );
}

export function EditSheet({ plugin, connection, type, base, latest, name, refresh, onClose, onSaved }: EditSheetProps) {
  const schema = useVouchedSchema(plugin, connection, type.type);
  const readOnly = type.presentation?.readOnlyPaths ?? [];
  // The schema is taken once: the form and the checks of one draft are those of one schema.
  const [captured, setCaptured] = useState<{ readonly document: unknown; readonly form: TypeForm | undefined }>();
  if (captured === undefined && !schema.pending) {
    setCaptured({ document: schema.document, form: schema.document === undefined ? undefined : formModelOf(schema.document, readOnly) });
  }

  const [baseText] = useState(() => yamlTextOf(base.record.body));
  const [formBase] = useState(() => formValueOf(base.record.body));
  const [text, setText] = useState(baseText);
  const [formValue, setFormValue] = useState<unknown>(formBase);
  const [chosen, setChosen] = useState<'form' | 'yaml'>();
  const [step, setStep] = useState<Step>(EDITING);
  const [problem, setProblem] = useState<Problem>();
  const [reviewed, setReviewed] = useState<readonly Edit[]>();
  const [kept, setKept] = useState<Kept>(() => new Map());
  const body = useRef<HTMLDivElement>(null);

  // The call in flight ends with the draft: Cancel, another page, or a tab put away.
  const flight = useRef<AbortController>(undefined);
  useEffect(() => () => {
    flight.current?.abort();
  }, []);
  const begin = (): AbortSignal => {
    flight.current?.abort();
    flight.current = new AbortController();
    return flight.current.signal;
  };

  const lost = latest === undefined
    ? 'The object is gone, so this draft cannot be saved.'
    : latest.record.reference.incarnation !== base.record.reference.incarnation
      ? 'The object was replaced since you started editing, so this draft cannot be saved.'
      : editRefusal(type, latest);
  const form = formBase === undefined ? undefined : captured?.form;
  const mode = chosen ?? (captured === undefined || form !== undefined ? 'form' : 'yaml');
  const formEdited = useMemo(
    () => formBase !== undefined && formValue !== formBase && editsOf(jsonToValue(formBase), jsonToValue(formValue)).length > 0,
    [formBase, formValue],
  );
  const edited = mode === 'yaml' ? text !== baseText : formEdited;
  const conflicts = useMemo(
    () => (reviewed === undefined || latest === undefined ? [] : rebase(base.record.body, latest.record.body, reviewed, kept).conflicts),
    [base, latest, reviewed, kept],
  );
  const inReview = step.kind === 'review' || step.kind === 'applying';

  const changed = (): void => {
    flight.current?.abort();
    setReviewed(undefined);
    setProblem(undefined);
    setStep(EDITING);
  };

  /** The write of `edits` onto the latest record, or why none is made. Nothing for a conflict, which the sheet draws. */
  const writeOf = (now: HostRecord, edits: readonly Edit[]): { readonly request: ApplyRequest } | { readonly refusal: string } | undefined => {
    const { document, conflicts: unanswered } = rebase(base.record.body, now.record.body, edits, kept);
    if (unanswered.length > 0) {
      return undefined;
    }

    const owned = readOnlyChange(now.record.body, document, readOnly, captured?.document);
    if (owned !== undefined) {
      return { refusal: `Not sent: this edit changes ${shownPath(owned)}, which the server owns. Put it back as it was.` };
    }

    return {
      request: {
        route: { connection },
        reference: now.record.reference,
        input: { kind: 'map', value: { object: document, expectedRevision: { kind: 'string', value: now.record.sourceRevision ?? '' } } },
      },
    };
  };

  const editsOfDraft = (submitted: SchemaFormObject | undefined): readonly Edit[] | string => {
    if (submitted !== undefined) {
      return editsOf(jsonToValue(formBase), jsonToValue(submitted));
    }

    const typed = parseYaml(text);
    const began = parseYaml(baseText);
    if ('refusal' in typed) {
      return typed.refusal;
    }

    return 'refusal' in began ? began.refusal : editsOf(began.value, typed.value);
  };

  const review = async (submitted?: SchemaFormObject): Promise<void> => {
    if (latest === undefined || lost !== undefined || captured === undefined || step.kind !== 'edit') {
      return;
    }

    setProblem(undefined);
    const edits = editsOfDraft(submitted);
    if (typeof edits === 'string' || edits.length === 0) {
      setProblem({ message: typeof edits === 'string' ? edits : 'There are no changes to review.' });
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

    const signal = begin();
    setStep({ kind: 'previewing' });
    try {
      const preview = await previewAction(plugin, { ...write.request, action: APPLY }, signal);
      if (!signal.aborted) {
        setStep({ kind: 'review', preview, edits });
      }
    } catch (error) {
      // A draft that changed, or a sheet put away, asked for this answer no longer.
      if (!signal.aborted) {
        const { code, detail } = parseAppError(error);
        setStep(EDITING);
        if (code === 'CONFLICT') {
          setProblem({ message: `The object changed since you read it. Your draft is kept: review it again. ${detail}`, since: latest.record.body });
          refresh();
        } else {
          setProblem({ message: `The change could not be reviewed: ${detail}` });
        }
      }
    }
  };

  const settle = (outcome: ApplyOutcome, preview: ActionPreview, edits: readonly Edit[], sent: Value): void => {
    const again: Step = { kind: 'review', preview, edits };
    switch (outcome.status) {
      case 'ok':
        onSaved();
        return;
      case 'denied':
        setStep(again);
        setProblem({ message: 'Not approved. Nothing was changed. Your draft is kept.' });
        return;
      case 'cancelled':
        setStep(outcome.sent ? EDITING : again);
        setProblem({ message: outcome.sent ? UNSURE : 'Cancelled before anything was sent. Your draft is kept.' });
        break;
      case 'conflict':
        setStep(EDITING);
        setProblem({ message: `The object changed since you read it, so the edit was not made. Your draft is kept. ${outcome.message}`, since: sent });
        break;
      case 'refused':
        setStep(again);
        setProblem({ message: `Nothing was changed. ${outcome.message}` });
        return;
      case 'unknown':
        setStep(EDITING);
        setProblem({ message: `${UNSURE} ${outcome.message}` });
        break;
    }

    refresh();
  };

  const apply = async (): Promise<void> => {
    if (step.kind !== 'review' || latest === undefined || lost !== undefined || step.preview.blockers.length > 0) {
      return;
    }

    // One snapshot: what is sent is made here, of the record as it is now, and nothing that arrives afterwards changes it.
    const { preview, edits } = step;
    const write = writeOf(latest, edits);
    if (write === undefined) {
      return;
    }

    if ('refusal' in write) {
      setStep(EDITING);
      setProblem({ message: write.refusal });
      return;
    }

    setProblem(undefined);
    setStep({ kind: 'applying', preview, edits });
    settle(await applyResource(plugin, write.request, begin()), preview, edits, latest.record.body);
  };

  const close = (): void => {
    flight.current?.abort();
    onClose(step.kind === 'applying');
  };

  const since = problem?.since === undefined || latest === undefined ? undefined : changedPointers(problem.since, latest.record.body, NAMED);
  const tooLong = baseText.length > DRAFT_TEXT_LIMIT;
  // The sheet says why in a notice; the command says only that it cannot be used.
  const unanswered = lost !== undefined ? 'This draft cannot be saved.' : conflicts.length > 0 ? 'Answer what changed underneath first.' : undefined;
  const footer: ReactNode = inReview ? (
    <FormActions
      cancel={{ label: 'Cancel', onSelect: close }}
      secondary={step.kind === 'applying' ? undefined : [{
        label: 'Back',
        onSelect: () => {
          setProblem(undefined);
          setStep(EDITING);
        },
      }]}
      primary={{
        label: 'Continue',
        busy: step.kind === 'applying',
        disabledReason: step.preview.blockers.length > 0 ? 'The review has a blocker.' : unanswered,
        onSelect: () => {
          void apply();
        },
      }}
    />
  ) : (
    <FormActions
      cancel={{ label: 'Cancel', onSelect: close }}
      primary={{
        label: 'Review',
        busy: step.kind === 'previewing',
        disabledReason: captured === undefined ? 'The schema of this type is still being read.' : tooLong ? 'This object is too large to edit here.' : unanswered,
        onSelect: () => {
          // The form's own gate reports only a draft it drew and found complete.
          if (mode === 'form') {
            body.current?.querySelector('form')?.requestSubmit();
          } else {
            void review();
          }
        },
      }}
    />
  );

  const formNote = captured === undefined || form !== undefined ? undefined
    : captured.document === undefined ? 'The form needs the schema of the type, which is not available. Edit the object as YAML.'
      : formBase === undefined ? 'This object holds a whole number that the form cannot keep exactly. Edit the object as YAML.'
        : 'This type has no form. Edit the object as YAML.';
  const uri = `file:///omniview-schema-edit/${encodeURIComponent(JSON.stringify([plugin, connection, base.record.reference, base.record.sourceRevision]))}.yaml`;
  return (
    <Sheet title={`Edit ${name}`} meta={inReview ? 'Review' : undefined} size="wide" data-ov-form="" onClose={close} footer={footer}>
      <div ref={body}>
        <Stack gap={12} align="stretch">
          {lost === undefined ? null : <Notice tone="error" live="alert">{lost}</Notice>}
          {problem === undefined ? null : <Notice tone="error" live="alert">{problem.message}</Notice>}
          {since === undefined || since.pointers.length === 0 ? null : (
            <Text as="p" selectable>{`Changed since you read it: ${since.pointers.map(shownPath).join(', ')}${since.more === 0 ? '' : ` and ${String(since.more)} more`}`}</Text>
          )}
          {conflicts.length === 0 ? null : (
            <Conflicts conflicts={conflicts} onKeep={(conflict) => {
              setKept(new Map(kept).set(conflict.pointer, { current: conflict.current, orphaned: conflict.orphaned }));
              setStep(EDITING);
              setProblem(undefined);
            }} />
          )}
          {step.kind === 'review' || step.kind === 'applying' ? <Review preview={step.preview} /> : null}
          {step.kind === 'applying' ? <Text as="p" tone="muted">Waiting for approval in the confirmation window.</Text> : null}
          {/* The draft stays mounted under the review: what was typed stays as it was typed. */}
          <div hidden={inReview}>
            <Stack gap={8} align="stretch">
              <SegmentedControl
                label="Edit as"
                value={mode}
                onValueChange={(next) => {
                  changed();
                  setChosen(next);
                }}
                options={[
                  { value: 'form', label: 'Form', disabledReason: formNote ?? (edited && mode !== 'form' ? 'Discard your changes to switch.' : undefined) },
                  { value: 'yaml', label: 'YAML', disabledReason: edited && mode !== 'yaml' ? 'Discard your changes to switch.' : undefined },
                ]}
              />
              {formNote === undefined ? null : <Text as="p" tone="muted">{formNote}</Text>}
              {mode === 'yaml' ? (
                <div className={styles.editor}>
                  <CodeEditor uri={uri} language="yaml" value={text} accessibleLabel="Object as YAML" schema={captured?.document as EditorSchema | undefined} onChange={(next) => {
                    setText(next);
                    changed();
                  }} />
                </div>
              ) : form === undefined ? <LoadingRegion label="Loading the form" /> : (
                <SchemaForm
                  label="Object"
                  fields={form.fields}
                  value={formValue}
                  onValueChange={(next) => {
                    setFormValue(next);
                    changed();
                  }}
                  onSubmit={({ value }) => {
                    void review(value);
                  }}
                />
              )}
            </Stack>
          </div>
        </Stack>
      </div>
    </Sheet>
  );
}
