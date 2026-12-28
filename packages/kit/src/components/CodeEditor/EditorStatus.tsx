import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import type { EditorProblems } from './editorState';
import styles from './Editor.module.css';

export function EditorPlaceholder({
  phase,
  kind,
}: {
  readonly phase: 'loading' | 'ready' | 'error';
  readonly kind: 'editor' | 'comparison';
}) {
  if (phase === 'ready') {
    return null;
  }

  const failed = phase === 'error';
  const label = failed
    ? `Could not load the ${kind}. Reopen this view to try again.`
    : `Loading ${kind}`;
  return (
    <div className={styles.placeholder}>
      <span className={styles.statusMessage} role="status">
        {label}
      </span>
      <span
        className={styles.phaseIcon}
        role="img"
        aria-label={label}
        data-ov-tip={label}
        tabIndex={failed ? 0 : undefined}
        data-ov-tip-target={failed ? '' : undefined}
      >
        <Icon
          name={failed ? 'status-error' : 'loader'}
          size={20}
          data-ov-editor-loading={failed ? undefined : 'true'}
        />
      </span>
    </div>
  );
}

export function EditorProblemIndicator({ problems }: { readonly problems: EditorProblems }) {
  const { errors, warnings, schemaUnavailable, goToFirst } = problems;
  const count = errors + warnings;
  const summary =
    count > 0
      ? `${errors} ${errors === 1 ? 'error' : 'errors'}, ${warnings} ${warnings === 1 ? 'warning' : 'warnings'}`
      : 'No problems reported';
  const reason = schemaUnavailable
    ? 'Schema unavailable: references must stay inside the document.'
    : undefined;
  const message = reason && count > 0 ? `${summary}. ${reason}` : (reason ?? summary);
  return (
    <div className={styles.diagnostics}>
      <span role="status" className={styles.statusMessage}>
        {message}
      </span>
      <IconButton
        variant="ghost"
        icon={
          errors > 0
            ? 'status-error'
            : warnings > 0 || schemaUnavailable
              ? 'status-warning'
              : 'status-success'
        }
        label={count > 0 ? 'Go to problem' : 'Document diagnostics'}
        disabledReason={count > 0 ? undefined : message}
        data-ov-tip={count > 0 ? `Go to problem\n${message}` : message}
        onClick={goToFirst}
      />
      {count > 0 && <span aria-hidden="true">{count}</span>}
    </div>
  );
}
