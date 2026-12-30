import { Button, Notice, ProgressBar, Text } from '@omniviewdev/kit';
import { formatBytes } from '../model';
import { SAVE_ONLY } from './IncludeList';
import type { Receipt } from '../types';
import type { useReport } from '../useReport';
import styles from './Report.module.css';

export type DeliveryProps = {
  readonly report: ReturnType<typeof useReport>;
  readonly busy: 'save' | undefined;
};

async function copy(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // The text is on the page and selectable: it can be copied by hand.
  }
}

/** Saves the deletion code as a small text file. The code is the only proof that a report is the person's to delete; it is never in the report itself. */
function saveCode(receipt: Receipt): void {
  const blob = new Blob(
    [`Omniview report ${receipt.reportId}\nDeletion code: ${receipt.deletionCode}\n`],
    { type: 'text/plain' },
  );
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = `${receipt.reportId}-deletion-code.txt`;
  link.click();
  setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 0);
}

/** The footer: what is shared with whom, the progress of a send, its receipt, and the two ways out: Send and Save bundle…. */
export function Delivery({ report, busy }: DeliveryProps) {
  const { draft, send, problem, oversize, building, locked } = report;
  const unavailable = draft?.unavailable ?? '';
  const total =
    draft === undefined
      ? 0
      : draft.totalBytes +
        report.attachments.pictures.reduce((sum, picture) => sum + picture.bytes, 0);
  const saveOnly = draft?.items.find((item) => item.on && SAVE_ONLY.has(item.id));
  const sendReason =
    problem ??
    (saveOnly === undefined
      ? undefined
      : `${saveOnly.title} can only be saved, not sent. Switch it off to send.`) ??
    (draft === undefined
      ? 'Wait for the bundle to be collected.'
      : unavailable !== ''
        ? unavailable
        : oversize !== undefined
          ? 'An image is over 2 MiB. Make it smaller or remove it.'
          : building
            ? 'Collecting.'
            : report.attachments.busy
              ? 'An image is being prepared.'
              : undefined);
  const saveReason =
    problem ?? (draft === undefined ? 'Wait for the bundle to be collected.' : undefined);

  if (send.phase === 'sent') {
    const { receipt } = send;
    return (
      <div className={styles.section} data-report-part="receipt">
        <Notice
          tone="success"
          live="status"
          title="Sent"
        >{`Your report was received (${formatBytes(send.bytes)}). Keep this reference: ask about this report by sending a new one that names it.`}</Notice>
        <Text>Reference</Text>
        <span className={styles.receipt} data-report-part="reference">
          <Text selectable>{receipt.reportId}</Text>
        </span>
        <Text>Deletion code</Text>
        <span className={styles.receipt} data-report-part="deletion">
          <Text selectable>{receipt.deletionCode}</Text>
        </span>
        <Text variant="caption" tone="muted">
          The code is shown once and is not kept here. To ask for deletion, e-mail
          jpare@omniview.dev with the reference and this code. The reference alone gives no access
          to the report.
        </Text>
        <div className={styles.actions}>
          <Button
            variant="secondary"
            onClick={() => {
              void copy(receipt.reportId);
            }}
          >
            Copy reference
          </Button>
          <Button
            variant="secondary"
            onClick={() => {
              void copy(receipt.deletionCode);
            }}
          >
            Copy deletion code
          </Button>
          <Button
            variant="secondary"
            onClick={() => {
              saveCode(receipt);
            }}
          >
            Save deletion code…
          </Button>
        </div>
      </div>
    );
  }

  const failed = send.phase === 'failed' && send.prepared === undefined ? send : undefined;
  return (
    <div className={styles.section} data-report-part="delivery">
      {unavailable === '' ? (
        <Text variant="caption" tone="muted">
          Send shares this report with Omniview maintainers only, over an encrypted connection. It
          is kept for 14 days, read by people, and never published or sent to a public tracker.
          Follow-up happens only if you gave an e-mail. You review the exact report before it goes.
        </Text>
      ) : (
        <Notice tone="warning" live="status">
          {unavailable}
        </Notice>
      )}
      {send.phase === 'preparing' ? (
        <ProgressBar label="Preparing" value="indeterminate" valueText="Preparing the report" />
      ) : null}
      {send.phase === 'preparing' ? (
        <Text variant="caption" tone="muted">
          Preparing…
        </Text>
      ) : null}
      {failed === undefined ? null : (
        <Notice tone="error" live="alert" title="Not sent">
          {failed.message}
        </Notice>
      )}
      {send.phase === 'cancelled' && send.prepared === undefined ? (
        <Notice tone="info" live="status">
          Cancelled.
        </Notice>
      ) : null}
      <div className={styles.actions}>
        {send.phase === 'preparing' ? (
          <Button
            variant="secondary"
            onClick={() => {
              void report.cancelSend();
            }}
          >
            Cancel
          </Button>
        ) : (
          <Button
            variant="primary"
            {...(sendReason === undefined ? {} : { disabledReason: sendReason })}
            onClick={() => {
              void report.review();
            }}
          >
            Review
          </Button>
        )}
        <Button
          busy={busy === 'save'}
          disabledReason={saveReason ?? (locked ? 'The report is being sent.' : undefined)}
          onClick={() => {
            void report.save();
          }}
        >
          Save bundle…
        </Button>
        <Text variant="caption" tone="muted">
          {draft === undefined ? '' : `About ${formatBytes(total)} in all.`}
        </Text>
      </div>
    </div>
  );
}
