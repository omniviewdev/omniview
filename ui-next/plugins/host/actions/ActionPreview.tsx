import { Badge, Notice, Stack, Status, Text, type IconName } from '@omniviewdev/kit';
import type { ActionChangeOp, ActionPreview, ActionPreviewChange } from '../../../../packages/omniviewdev-runtime/src/action/host';
import styles from './ActionPreview.module.css';

/** What the step shows. The state of the step is a mark, not a sentence; plugin text is drawn as inert data. */
export type PreviewStep =
  | { readonly status: 'idle' }
  | { readonly status: 'loading' }
  | { readonly status: 'ready'; readonly input: string; readonly preview: ActionPreview }
  | { readonly status: 'failed'; readonly message: string };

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
    case 'failed': return 'The preview did not complete. Preview again or change the parameters.';
    case 'ready': {
      const [first, ...rest] = step.preview.blockers;
      return first === undefined ? undefined : rest.length === 0 ? first : `${first} (${rest.length} more)`;
    }
  }
}

export function ActionPreviewResult({ step }: { readonly step: PreviewStep }) {
  if (step.status === 'idle') {
    return null;
  }

  if (step.status === 'loading') {
    return <div role="status"><Status role="progress">Previewing</Status></div>;
  }

  if (step.status === 'failed') {
    return <Notice tone="error" live="alert">{step.message}</Notice>;
  }

  const { changes, warnings, blockers } = step.preview;
  return (
    <section aria-label="Preview" className={styles.result}>
      <Stack gap={8} align="stretch">
        {blockers.map((text, index) => <Notice key={`b${index}`} tone="error" live="alert">{text}</Notice>)}
        {warnings.map((text, index) => <Notice key={`w${index}`} tone="warning">{text}</Notice>)}
        {changes.length === 0
          ? <Text tone="muted">This action would change nothing.</Text>
          : <ul className={styles.changes}>{changes.map((change, index) => <Change key={index} change={change} />)}</ul>}
      </Stack>
    </section>
  );
}
