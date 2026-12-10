import { Button, Checkbox, Sheet, Status, Text, type StatusRole } from '@omniviewdev/kit';
import { useState, type MouseEvent } from 'react';

import type { FieldChange, ReviewPolicy, ReviewPreview } from './bridge';
import styles from './Editor.module.css';

type Feedback = { readonly role: StatusRole; readonly text: string };

function ChangeTable({ title, changes }: { readonly title: string; readonly changes: readonly FieldChange[] | null }) {
  if (changes === null || changes.length === 0) {
    return null;
  }

  return (
    <table className={styles.changes}>
      <caption>{title}</caption>
      <thead><tr><th scope="col">Field</th><th scope="col">Before</th><th scope="col">After</th></tr></thead>
      <tbody>
        {changes.map(({ path, before, after }) => <tr key={path}>
          <th scope="row"><code>{path}</code></th><td><pre>{before}</pre></td><td><pre>{after}</pre></td>
        </tr>)}
      </tbody>
    </table>
  );
}

export function ReviewSheet({ subject, preview, applying, cancel, apply }: {
  readonly subject: string;
  readonly preview: ReviewPreview;
  readonly applying: boolean;
  readonly cancel: () => void;
  readonly apply: (event: MouseEvent<HTMLButtonElement>) => void;
}) {
  const blocked = applying ? 'Applying changes' : undefined;
  return (
    <Sheet title="Review manifest changes" icon="split" meta={subject} size="wide" onClose={cancel} closeDisabledReason={blocked}
      footer={<div className={styles.actions}>
        <Button disabledReason={blocked} onClick={cancel}>Cancel</Button>
        <Button variant="primary" icon="check" busy={applying} onClick={apply}>Apply changes</Button>
      </div>}>
      <div className={styles.sheetBody}>
        <Text as="p">Review the cluster’s dry-run result before applying these changes.</Text>
        <ChangeTable title="Changes on the cluster" changes={preview.changes} />
        <ChangeTable title="Differences from your draft" changes={preview.differences} />
        {preview.retained !== null && preview.retained.length > 0 ? <section aria-label="Fields kept by the server">
          <Text as="p" variant="title">Fields kept by the server</Text>
          <ul className={styles.retained}>{preview.retained.map(path => <li key={path}><code>{path}</code></li>)}</ul>
        </section> : null}
      </div>
    </Sheet>
  );
}

export function PolicySheet({ policy, gvr, connection, busy, feedback, close, save }: {
  readonly policy: ReviewPolicy;
  readonly gvr: string;
  readonly connection: string;
  readonly busy: boolean;
  readonly feedback: Feedback | undefined;
  readonly close: () => void;
  readonly save: (op: 'setRequireReview' | 'enrollDirect', required: boolean) => void;
}) {
  const [keepReview, setKeepReview] = useState(true);
  const [choice, setChoice] = useState<boolean>();
  const enrolled = policy.directByDefault;
  const required = enrolled ? choice ?? policy.requireReview : keepReview;
  const blocked = busy ? 'Saving preference' : undefined;
  const reason = !policy.policyAvailable ? 'The Keychain or cluster identity is unavailable.' :
    enrolled && required === policy.requireReview ? 'No preference change.' : undefined;
  return (
    <Sheet title="Apply preferences" icon="settings" meta={connection} size="narrow" onClose={close} closeDisabledReason={blocked}
      footer={<div className={styles.actions}>
        <Button disabledReason={blocked} onClick={close}>Close</Button>
        <Button variant="primary" busy={busy} disabledReason={reason} onClick={event => {
          if (event.nativeEvent.isTrusted) {
            save(enrolled ? 'setRequireReview' : 'enrollDirect', required);
            setChoice(undefined);
          }
        }}>{enrolled ? 'Save resource preference' : 'Apply directly by default on this cluster'}</Button>
      </div>}>
      <div className={styles.sheetBody}>
        <Text as="p">{enrolled
          ? 'This setting applies only to this exact resource type on this cluster.'
          : 'Enable one-click Apply for eligible changes on this cluster. Risky changes and server adjustments still require review.'}</Text>
        <Text tone="muted" selectable>{gvr}</Text>
        <Checkbox checked={required} onCheckedChange={enrolled ? setChoice : setKeepReview}
          label="Require review for this resource type" disabledReason={blocked ?? (!policy.policyAvailable ? reason : undefined)} />
        {feedback === undefined ? null : <div role="status"><Status role={feedback.role}>{feedback.text}</Status></div>}
      </div>
    </Sheet>
  );
}
