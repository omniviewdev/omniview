import { Badge, Notice, Stack, Status, Text, type IconName } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import type {
  ActionChangeOp,
  ActionPreview,
  ActionPreviewChange,
} from '../../../../packages/omniviewdev-runtime/src/action/host';
import styles from './ActionPreview.module.css';

/** What the step shows. The state of the step is a mark, not a sentence; plugin text is drawn as inert data. */
export type PreviewStep =
  | { readonly status: 'idle' }
  | { readonly status: 'loading' }
  | { readonly status: 'ready'; readonly preview: ActionPreview; readonly restored?: boolean }
  | { readonly status: 'unknown'; readonly restored?: boolean }
  | { readonly status: 'failed'; readonly message: string; readonly restored?: boolean };

const unknownOutcome = "The preview's outcome is unknown. Check the target before trying again.";

const OPERATIONS: Readonly<
  Record<
    ActionChangeOp,
    {
      readonly label: string;
      readonly icon: IconName;
      readonly tone: 'success' | 'warning' | 'error';
    }
  >
> = {
  add: { label: 'Add', icon: 'plus', tone: 'success' },
  replace: { label: 'Replace', icon: 'replace', tone: 'warning' },
  remove: { label: 'Remove', icon: 'minus', tone: 'error' },
};

/** A side of a change: its value, or that the value is withheld, as the host's question says it. */
function Value({ text }: { readonly text: string | undefined }) {
  return text === undefined ? (
    <Text tone="muted">Value withheld</Text>
  ) : (
    <code className={styles.value}>{text}</code>
  );
}

function Change({ change }: { readonly change: ActionPreviewChange }) {
  const { label, icon, tone } = OPERATIONS[change.op];
  return (
    <li className={styles.change}>
      <Badge label={label} icon={icon} tone={tone} focusable={false} />
      <code className={styles.path}>{change.path === '' ? '(the object)' : change.path}</code>
      {change.op === 'add' ? null : <Value text={change.before} />}
      {change.op === 'replace' ? (
        <span role="img" aria-label="becomes">
          →
        </span>
      ) : null}
      {change.op === 'remove' ? null : <Value text={change.after} />}
    </li>
  );
}

/** What the host says as the last warning of a preview that it took values out of (`backend/pkg/actions`, preview.go). */
const WITHHELD_NOTICES = [
  'Values that may be secrets are withheld.',
  'Values are withheld for this sensitive resource type.',
  'Values are withheld: the object could not be read as it was previewed.',
];

/** What the host adds to that notice when it left something out to make room for it. */
const CUT_NOTES = [
  '',
  ' Some warnings were omitted.',
  ' Some changes were omitted.',
  ' Some warnings and changes were omitted.',
];

/** The host's own warning among those of a preview, or nothing. It is the last one, and it is the host's only where the preview has a value to withhold. */
function hostNotice({ changes, warnings }: ActionPreview): string | undefined {
  const last = warnings.at(-1);
  const withheld =
    changes.length === 0 ||
    changes.some(
      (change) =>
        (change.op !== 'add' && change.before === undefined) ||
        (change.op !== 'remove' && change.after === undefined),
    );
  return withheld &&
    WITHHELD_NOTICES.some((notice) => CUT_NOTES.some((cut) => last === `${notice}${cut}`))
    ? last
    : undefined;
}

const saidByPlugin = (preview: ActionPreview): readonly string[] =>
  hostNotice(preview) === undefined ? preview.warnings : preview.warnings.slice(0, -1);

/** Why a preview stops the run, or undefined when it does not. */
export function previewBlock(step: PreviewStep): string | undefined {
  switch (step.status) {
    case 'idle':
      return undefined;
    case 'loading':
      return 'The preview is still running.';
    case 'unknown':
      return unknownOutcome;
    case 'failed':
      return step.message;
    case 'ready': {
      const { blockers } = step.preview;
      if (blockers.length === 0) {
        return undefined;
      }

      const more = blockers.length === 1 ? '' : ` (${blockers.length - 1} more)`;
      return `Plugin blocker: “${blockers[0]}”${more}`;
    }
  }
}

function summary(preview: ActionPreview): string {
  const { changes, blockers } = preview;
  const warnings = saidByPlugin(preview);
  const count = (n: number, noun: string) => `${n} ${noun}${n === 1 ? '' : 's'}`;
  // A dry run that was refused lists no change because nothing was tried, which is not that there is none.
  const listed =
    changes.length === 0 && blockers.length > 0
      ? []
      : [count(changes.length, 'change'), count(warnings.length, 'warning')];
  return [...listed, ...(blockers.length ? [count(blockers.length, 'blocker')] : [])].join(', ');
}

export function ActionPreviewResult({
  step,
  pluginName,
}: {
  readonly step: PreviewStep;
  readonly pluginName: string;
}) {
  const result = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    // Editing back to a blocked value must not take focus away from the field.
    if (!('restored' in step && step.restored)) {
      result.current?.focus();
    }
  }, [step]);

  return (
    <Stack gap={8} align="stretch">
      <div role="status" aria-live="polite">
        {step.status === 'loading' ? (
          <Status role="progress">Previewing</Status>
        ) : step.status === 'ready' ? (
          <Text>{summary(step.preview)}</Text>
        ) : null}
      </div>
      {step.status === 'idle' || step.status === 'loading' ? null : (
        <section aria-label="Preview" className={styles.result} ref={result} tabIndex={-1}>
          {step.status === 'ready' ? (
            <Stack gap={8} align="stretch">
              {hostNotice(step.preview) === undefined ? null : (
                <Text as="p">{hostNotice(step.preview)}</Text>
              )}
              <Text as="p">
                Omniview cannot verify that <bdi>{pluginName}</bdi> changed nothing.
              </Text>
              <Text variant="caption" tone="muted">
                {step.restored ? 'Previewed earlier' : 'Previewed just now'}
              </Text>
              {step.preview.blockers.map((text, index) => (
                <div key={`b${index}`} role="alert">
                  <Badge label="Blocker" icon="status-error" tone="error" focusable={false} />{' '}
                  <Text selectable>
                    <q>{text}</q>
                  </Text>
                </div>
              ))}
              {saidByPlugin(step.preview).map((text, index) => (
                <div key={`w${index}`}>
                  <Badge label="Warning" icon="triangle-alert" tone="warning" focusable={false} />{' '}
                  <Text selectable>
                    <q>{text}</q>
                  </Text>
                </div>
              ))}
              {step.preview.changes.length === 0 ? (
                step.preview.blockers.length > 0 ? null : (
                  <Text tone="muted">The plugin reported no changes.</Text>
                )
              ) : (
                <ul className={styles.changes}>
                  {step.preview.changes.map((change, index) => (
                    <Change key={index} change={change} />
                  ))}
                </ul>
              )}
              {step.preview.server === undefined ? null : (
                <>
                  <Text as="p">The server would also change, or would not keep:</Text>
                  <ul
                    className={styles.changes}
                    aria-label="The server would also change, or would not keep"
                  >
                    {step.preview.server.map((change, index) => (
                      <Change key={index} change={change} />
                    ))}
                  </ul>
                </>
              )}
            </Stack>
          ) : (
            <Notice tone="error" live="alert">
              {step.status === 'unknown' ? unknownOutcome : step.message}
            </Notice>
          )}
        </section>
      )}
    </Stack>
  );
}
