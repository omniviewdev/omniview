import { Badge, Notice, Stack, Status, Text, type IconName } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import type { ActionChangeOp, ActionPreview, ActionPreviewChange } from '../../../../packages/omniviewdev-runtime/src/action/host';
import styles from './ActionPreview.module.css';

/** What the step shows. The state of the step is a mark, not a sentence; plugin text is drawn as inert data. */
export type PreviewStep =
  | { readonly status: 'idle' }
  | { readonly status: 'loading' }
  | { readonly status: 'ready'; readonly preview: ActionPreview; readonly restored?: boolean }
  | { readonly status: 'unknown'; readonly restored?: boolean }
  | { readonly status: 'failed'; readonly message: string; readonly restored?: boolean };

const unknownOutcome = 'The preview\'s outcome is unknown. Check the target before trying again.';

const OPERATIONS: Readonly<Record<ActionChangeOp, { readonly label: string; readonly icon: IconName; readonly tone: 'success' | 'warning' | 'error' }>> = {
  add: { label: 'Add', icon: 'plus', tone: 'success' },
  replace: { label: 'Replace', icon: 'replace', tone: 'warning' },
  remove: { label: 'Remove', icon: 'minus', tone: 'error' },
};

function Change({ change }: { readonly change: ActionPreviewChange }) {
  const { label, icon, tone } = OPERATIONS[change.op];
  return (
    <li className={styles.change}>
      <Badge label={label} icon={icon} tone={tone} focusable={false} />
      <code className={styles.path}>{change.path === '' ? '(the object)' : change.path}</code>
      {change.before === undefined ? null : <code className={styles.value}>{change.before}</code>}
      {change.before !== undefined && change.after !== undefined ? <span role="img" aria-label="becomes">→</span> : null}
      {change.after === undefined ? null : <code className={styles.value}>{change.after}</code>}
    </li>
  );
}

/** Why a preview stops the run, or undefined when it does not. */
export function previewBlock(step: PreviewStep): string | undefined {
  switch (step.status) {
    case 'idle': return undefined;
    case 'loading': return 'The preview is still running.';
    case 'unknown': return unknownOutcome;
    case 'failed': return step.message;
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

function summary({ changes, warnings, blockers }: ActionPreview): string {
  const count = (n: number, noun: string) => `${n} ${noun}${n === 1 ? '' : 's'}`;
  return [count(changes.length, 'change'), count(warnings.length, 'warning'), ...(blockers.length ? [count(blockers.length, 'blocker')] : [])].join(', ');
}

export function ActionPreviewResult({ step, pluginName }: { readonly step: PreviewStep; readonly pluginName: string }) {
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
        {step.status === 'idle' ? <Text tone="muted">Not previewed</Text>
          : step.status === 'loading' ? <Status role="progress">Previewing</Status>
            : step.status === 'ready' ? <Text>{summary(step.preview)}</Text> : null}
      </div>
      {step.status === 'idle' || step.status === 'loading' ? null : (
        <section aria-label="Preview" className={styles.result} ref={result} tabIndex={-1}>
          {step.status === 'ready' ? (
            <Stack gap={8} align="stretch">
              <Text as="p">Preview from <bdi>{pluginName}</bdi>: the plugin was asked for a dry run. Omniview cannot verify that nothing changed.</Text>
              <Text variant="caption" tone="muted">{step.restored ? 'Previewed earlier' : 'Previewed just now'}</Text>
              {step.preview.blockers.map((text, index) => <div key={`b${index}`} role="alert">
                <Badge label="Blocker" icon="status-error" tone="error" focusable={false} /> <Text selectable><q>{text}</q></Text>
              </div>)}
              {step.preview.warnings.map((text, index) => <div key={`w${index}`}>
                <Badge label="Warning" icon="triangle-alert" tone="warning" focusable={false} /> <Text selectable><q>{text}</q></Text>
              </div>)}
              {step.preview.changes.length === 0
                ? <Text tone="muted">The plugin reported no changes.</Text>
                : <ul className={styles.changes}>{step.preview.changes.map((change, index) => <Change key={index} change={change} />)}</ul>}
              {step.preview.server === undefined ? null : <>
                <Text as="p">The server would also change, or would not keep:</Text>
                <ul className={styles.changes} aria-label="The server would also change, or would not keep">
                  {step.preview.server.map((change, index) => <Change key={index} change={change} />)}
                </ul>
              </>}
            </Stack>
          ) : <Notice tone="error" live="alert">{step.status === 'unknown' ? unknownOutcome : step.message}</Notice>}
        </section>
      )}
    </Stack>
  );
}
