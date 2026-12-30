import { FormActions, Notice, ProgressBar, Sheet, Text } from '@omniviewdev/kit';
import { FREQUENCIES, formatBytes, IMPACTS } from '../model';
import type { Prepared } from '../types';
import type { useReport } from '../useReport';
import styles from './Report.module.css';

const label = (
  options: ReadonlyArray<{ readonly value: string; readonly label: string }>,
  value: string,
): string => options.find((option) => option.value === value)?.label ?? value;

/** One text as the host froze it, scrubbed, with its line breaks. */
function Words({ name, text }: { readonly name: string; readonly text: string }) {
  return text === '' ? null : (
    <section className={styles.section} aria-label={name}>
      <Text variant="caption" tone="muted">
        {name}
      </Text>
      <pre className={styles.text}>{text}</pre>
    </section>
  );
}

function Frozen({
  prepared,
  report,
}: {
  readonly prepared: Prepared;
  readonly report: ReturnType<typeof useReport>;
}) {
  const { form, extra } = prepared;
  const draft = report.draft;
  const items = draft?.items.filter((item) => item.on && !item.empty) ?? [];
  return (
    <div className={styles.section} data-report-part="review">
      <Text>{`Exactly ${prepared.bytes.toLocaleString('en-US')} bytes (${formatBytes(prepared.bytes)}) will be uploaded as one archive. Nothing else is sent.`}</Text>
      <section className={styles.section} aria-label="Always included">
        <Text variant="caption" tone="muted">
          Always included
        </Text>
        <Text>{`${form.category}, ${draft?.environment === '' || draft === undefined ? 'app version, channel, operating system and architecture' : draft.environment}`}</Text>
        <Text variant="caption" tone="muted">
          Sending also identifies this installation to the service to limit how many reports one
          installation can send.
        </Text>
      </section>
      <Words name="Title" text={form.title} />
      <Words name="What went wrong" text={form.description} />
      <Words name="What you expected" text={extra.expected} />
      <Words name="Steps" text={form.steps} />
      <section className={styles.section} aria-label="Details">
        <Text variant="caption" tone="muted">
          Details
        </Text>
        <ul className={styles.consent}>
          {extra.frequency === '' ? null : <li>{label(FREQUENCIES, extra.frequency)}</li>}
          {extra.impact === '' ? null : <li>{label(IMPACTS, extra.impact)}</li>}
          {form.plugin === '' ? null : <li>{`Plugin: ${form.plugin}`}</li>}
          {extra.priorReport === '' ? null : <li>{`Earlier report: ${extra.priorReport}`}</li>}
          <li>
            {extra.email === ''
              ? 'No e-mail: you will not be contacted.'
              : `You may be contacted at ${extra.email}`}
          </li>
          <li>
            {extra.allowAI
              ? 'Your description may be shared with approved AI tools.'
              : 'Not shared with AI tools.'}
          </li>
        </ul>
      </section>
      <section className={styles.section} aria-label="Images">
        <Text variant="caption" tone="muted">
          {extra.images.length === 0
            ? 'No images'
            : `${extra.images.length} image${extra.images.length === 1 ? '' : 's'}, as they will be sent`}
        </Text>
        <ul className={styles.pictures}>
          {extra.images.map((url, index) => (
            <li key={index} className={styles.picture}>
              <img
                src={url}
                alt={`Image ${index + 1} as it will be sent`}
                className={styles.thumbImage}
              />
            </li>
          ))}
        </ul>
      </section>
      <section className={styles.section} aria-label="Evidence">
        <Text variant="caption" tone="muted">
          {items.length === 0 ? 'No evidence items' : 'Evidence you chose'}
        </Text>
        <ul className={styles.consent}>
          {items.map((item) => (
            <li key={item.id}>{`${item.title}: ${formatBytes(item.size)}`}</li>
          ))}
        </ul>
      </section>
    </div>
  );
}

/** The frozen report, as it will be sent: Edit goes back to the form and drops it; Send uploads exactly this revision. */
export function Review({ report }: { readonly report: ReturnType<typeof useReport> }) {
  const { send } = report;
  if (
    send.phase !== 'review' &&
    send.phase !== 'uploading' &&
    !((send.phase === 'failed' || send.phase === 'cancelled') && send.prepared !== undefined)
  ) {
    return null;
  }

  const prepared = send.prepared;
  if (prepared === undefined) {
    return null;
  }

  const uploading = send.phase === 'uploading';
  return (
    <Sheet
      title="Review before sending"
      meta="This is the report as it will be sent."
      size="wide"
      onClose={report.editAgain}
      {...(uploading ? { closeDisabledReason: 'Cancel the upload first.' } : {})}
      footer={
        <FormActions
          primary={{
            label: 'Send',
            onSelect: () => {
              void report.sendNow();
            },
            ...(uploading ? { disabledReason: 'Uploading.' } : {}),
          }}
          secondary={
            uploading
              ? [
                  {
                    label: 'Cancel',
                    onSelect: () => {
                      void report.cancelSend();
                    },
                  },
                ]
              : [{ label: 'Edit', onSelect: report.editAgain }]
          }
        />
      }
    >
      {uploading ? (
        <ProgressBar
          label="Uploading"
          value="indeterminate"
          valueText={`Uploading ${formatBytes(prepared.bytes)}`}
        />
      ) : null}
      {uploading ? (
        <Text variant="caption" tone="muted">{`Uploading ${formatBytes(prepared.bytes)}…`}</Text>
      ) : null}
      {send.phase === 'failed' ? (
        <Notice
          tone="error"
          live="alert"
          title="We couldn’t confirm delivery"
        >{`${send.message} The report may have arrived. Send again sends the same report; Edit goes back to the form.`}</Notice>
      ) : null}
      {send.phase === 'cancelled' ? (
        <Notice tone="info" live="status">
          Cancelled. Anything the service already accepted stays accepted.
        </Notice>
      ) : null}
      <Frozen prepared={prepared} report={report} />
    </Sheet>
  );
}
