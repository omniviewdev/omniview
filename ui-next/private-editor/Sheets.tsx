import { Button, DiffEditor, SegmentedControl, Sheet, Status, Text, type DiffEditorProps, type SegmentedOption, type StatusRole } from '@omniviewdev/kit';
import { useState, type MouseEvent } from 'react';

import type { FieldChange, ManifestReviewRule, PolicyIntent, ReviewPolicy, ReviewPreview } from './bridge';
import styles from './Editor.module.css';

type Feedback = { readonly role: StatusRole; readonly text: string };
type Comparison = Parameters<NonNullable<DiffEditorProps['onComparisonChange']>>[0];

const ruleOptions: ReadonlyArray<SegmentedOption<ManifestReviewRule>> = [
  { value: 'inherit', label: 'Cluster default' },
  { value: 'require', label: 'Require review' },
  { value: 'direct', label: 'Apply directly' },
];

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
  const [comparison, setComparison] = useState<Comparison>('pending');
  const blocked = applying ? 'Applying changes' : undefined;
  const notReady = comparison === 'ready' ? undefined : comparison === 'pending'
    ? 'Wait for the complete server comparison.' : 'The complete server comparison could not be displayed.';
  return (
    <Sheet title="Review manifest changes" icon="split" meta={subject} size="wide" onClose={cancel} closeDisabledReason={blocked}
      footer={<div className={styles.actions}>
        <Button disabledReason={blocked} onClick={cancel}>Cancel</Button>
        <Button variant="primary" icon="check" busy={applying} disabledReason={notReady} onClick={apply}>Apply changes</Button>
      </div>}>
      <div className={styles.sheetBody}>
        <Text as="p">Review the cluster’s dry-run result before applying these changes.</Text>
        <div className={styles.reviewDiff}>
          <DiffEditor uri={`file:///omniview/server-review/${encodeURIComponent(preview.previewId)}.yaml`}
            language="yaml" original={preview.beforeText} modified={preview.effectiveText}
            accessibleLabel="Saved YAML and server dry-run" onComparisonChange={setComparison} />
        </div>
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
  readonly save: (intent: PolicyIntent) => void;
}) {
  const [choice, setChoice] = useState<{ stamp: string; rule: ManifestReviewRule }>();
  const rule = choice?.stamp === policy.policyStamp ? choice.rule : policy.rule;
  const blocked = busy ? 'Saving preference' : undefined;
  const unavailable = policy.policyAvailable ? undefined : 'The Keychain or cluster identity is unavailable.';
  const disabled = blocked ?? unavailable;
  return (
    <Sheet title="Apply preferences" icon="settings" meta={connection} size="narrow" onClose={close} closeDisabledReason={blocked}
      footer={<div className={styles.actions}><Button disabledReason={blocked} onClick={close}>Close</Button></div>}>
      <div className={styles.sheetBody}>
        <Text variant="title">This resource type</Text>
        <Text tone="muted" selectable>{gvr}</Text>
        <SegmentedControl label="Review preference for this resource type" value={rule}
          options={disabled === undefined ? ruleOptions : ruleOptions.map(option => ({ ...option, disabledReason: disabled }))}
          onValueChange={rule => {
            setChoice({ stamp: policy.policyStamp, rule });
          }} />
        <Button disabledReason={disabled ?? (rule === policy.rule ? 'No preference change.' : undefined)} onClick={event => {
          if (event.nativeEvent.isTrusted) {
            save({ op: 'setRule', rule, policyStamp: policy.policyStamp });
          }
        }}>Save resource preference</Button>
        <Text variant="title">Cluster default</Text>
        <Text as="p">Unlisted resource types use this default. Server adjustments still require review.</Text>
        <Button disabledReason={disabled} onClick={event => {
          if (event.nativeEvent.isTrusted) {
            save({ op: 'setDefault', direct: !policy.directByDefault, policyStamp: policy.policyStamp });
          }
        }}>{policy.directByDefault ? 'Require review by default on this cluster' : 'Apply directly by default on this cluster'}</Button>
        {feedback === undefined ? null : <div role="status"><Status role={feedback.role}>{feedback.text}</Status></div>}
      </div>
    </Sheet>
  );
}
