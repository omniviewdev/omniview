import {
  Button,
  Checkbox,
  Field,
  Notice,
  SegmentedControl,
  Select,
  Text,
  TextArea,
  TextInput,
} from '@omniviewdev/kit';
import { useContext, useState } from 'react';
import { TEXT_SIZE_UNSAVED, TextSizeFailures } from '../../../textSizeFailures';
import { platformOf } from '../../core/chords';
import { WindowFrame } from '../../window/WindowFrame';
import type { ImageCodec } from '../images/codec';
import {
  byteLength,
  CATEGORIES,
  categoryOf,
  formatBytes,
  FREQUENCIES,
  IMPACTS,
  LIMITS,
} from '../model';
import type { useReport } from '../useReport';
import { Attachments } from './Attachments';
import { Delivery } from './Delivery';
import { Review } from './Review';
import { IncludeList } from './IncludeList';
import { PreviewSheet } from './PreviewSheet';
import styles from './Report.module.css';

export type ReportViewProps = {
  readonly report: ReturnType<typeof useReport>;
  readonly codec: ImageCodec;
};

const NO_PLUGIN = '';
const MAX_TITLE = 200;

/** The Report a problem window's content: the form, the include list and the two destinations. Nothing leaves the computer until the person acts. */
export function ReportView({ report, codec }: ReportViewProps) {
  const { draft, form, building, busy, error, outcome, preview, details, locked } = report;
  const [hideText, setHideText] = useState('');
  const unsavedTextSize = useContext(TextSizeFailures);
  const [mac] = useState(() => platformOf(navigator) === 'mac');
  const category = categoryOf(form.category);
  const plugins = draft?.plugins ?? [];
  const pluginOptions = [
    { value: NO_PLUGIN, label: 'No plugin' },
    ...plugins.map((plugin) => ({
      value: plugin.id,
      label:
        plugin.version === ''
          ? plugin.name || plugin.id
          : `${plugin.name || plugin.id} ${plugin.version}`,
    })),
    ...(form.plugin !== NO_PLUGIN && !plugins.some((plugin) => plugin.id === form.plugin)
      ? [{ value: form.plugin, label: form.plugin }]
      : []),
  ];
  const crashes = draft?.crashes ?? [];

  return (
    <WindowFrame
      title="Report a problem"
      part="report"
      nativeControls={mac}
      notice={
        unsavedTextSize === 0 ? undefined : (
          <Notice tone="warning" title={TEXT_SIZE_UNSAVED} live="alert" />
        )
      }
    >
      <div
        className={styles.sheet}
        data-ov-area="content"
        data-report-part="window"
        data-category={category}
      >
        <div className={styles.scroll} data-ov-scrolls="pane">
          <Text tone="muted">
            Nothing leaves this computer until you press Send. You choose what goes in and can look
            at every part of it. You can also save the bundle to a file instead.
          </Text>
          {error === undefined ? null : (
            <Notice tone="error" live="alert">
              {error}
            </Notice>
          )}

          <section className={styles.section} aria-label="The report">
            <SegmentedControl
              label="What is this about"
              options={CATEGORIES.map(({ value, label }) => ({ value, label }))}
              value={category}
              onValueChange={(next) => {
                void report.setCategory(next);
              }}
            />
            <Field label="Title" layout="stacked">
              <TextInput
                autoFocus
                value={form.title}
                maxLength={MAX_TITLE}
                readOnly={locked}
                onValueChange={(title) => {
                  report.edit({ title });
                }}
              />
            </Field>
            <Field
              label="What went wrong?"
              required
              layout="stacked"
              help="It is redacted like the rest."
            >
              <TextArea
                value={form.description}
                rows={5}
                maxBytes={LIMITS.description}
                readOnly={locked}
                onValueChange={(description) => {
                  report.edit({ description });
                }}
              />
            </Field>
            <Field label="What did you expect?" layout="stacked" help="Optional.">
              <TextArea
                value={details.expected}
                rows={2}
                maxBytes={LIMITS.expected}
                readOnly={locked}
                onValueChange={(expected) => {
                  report.detail({ expected });
                }}
              />
            </Field>
            <Field label="Steps to reproduce" layout="stacked" help="Optional.">
              <TextArea
                value={form.steps}
                rows={3}
                maxBytes={LIMITS.steps}
                readOnly={locked}
                onValueChange={(steps) => {
                  report.edit({ steps });
                }}
              />
            </Field>
            <div className={styles.twoUp}>
              <Field label="How often" layout="stacked">
                <Select
                  value={details.frequency}
                  options={FREQUENCIES}
                  readOnly={locked}
                  onValueChange={(frequency) => {
                    report.detail({ frequency });
                  }}
                />
              </Field>
              <Field label="Impact" layout="stacked">
                <Select
                  value={details.impact}
                  options={IMPACTS}
                  readOnly={locked}
                  onValueChange={(impact) => {
                    report.detail({ impact });
                  }}
                />
              </Field>
            </div>
            <Field
              label="Plugin"
              layout="stacked"
              help="Its version and, if you include it, its log go in the report."
            >
              <Select
                value={form.plugin}
                options={pluginOptions}
                onValueChange={(plugin) => {
                  void report.setPlugin(plugin);
                }}
              />
            </Field>
            {category === 'crash' && crashes.length > 0 ? (
              <Field
                label="Crash report"
                layout="stacked"
                help="Its fingerprint and top frames go in the report."
              >
                <Select
                  value={report.crashId}
                  options={crashes.map((crash) => ({
                    value: crash.id,
                    label: `${crash.service} ${crash.kind} ${crash.when}`,
                  }))}
                  onValueChange={(id) => {
                    void report.setCrash(id);
                  }}
                />
              </Field>
            ) : null}
            <Field
              label="Earlier report"
              layout="stacked"
              help="Optional. The reference you got when you sent a report before, such as ovr_… . Nothing is loaded from it."
            >
              <TextInput
                value={details.priorReport}
                mono
                maxLength={100}
                readOnly={locked}
                onValueChange={(priorReport) => {
                  report.detail({ priorReport });
                }}
              />
            </Field>
          </section>

          <Attachments attachments={report.attachments} codec={codec} locked={locked} />

          {category === 'slow' ? <SlownessSection report={report} codec={codec} /> : null}

          <section className={styles.section} aria-label="Included in this report">
            <h2 className={styles.heading}>Included in this report</h2>
            <ul className={styles.consent} aria-label="Always included">
              <li data-report-part="environment">{`Always: the category and ${draft?.environment === undefined || draft.environment === '' ? 'the app version and build, channel, operating system family and processor type' : draft.environment}.`}</li>
              <li>{`Your words: ${formatBytes(byteLength(form.title) + byteLength(form.description) + byteLength(form.steps) + byteLength(report.details.expected))}.`}</li>
              <li>
                {report.attachments.pictures.length === 0
                  ? 'No images.'
                  : `${report.attachments.pictures.length} image${report.attachments.pictures.length === 1 ? '' : 's'}: ${formatBytes(report.attachments.pictures.reduce((sum, picture) => sum + picture.bytes, 0))}.`}
              </li>
            </ul>
            <Text tone="muted">
              Switch on only what helps. Evidence is off unless you asked for it, and you can
              preview every part. Sending also identifies this installation to the service, which
              uses it only to limit how many reports one installation can send.
            </Text>
            {draft === undefined ? (
              <Text tone="muted">
                {building ? 'Collecting what the bundle can hold…' : 'Nothing was collected.'}
              </Text>
            ) : (
              <>
                <IncludeList
                  items={draft.items}
                  onToggle={(id, on) => {
                    void report.toggle(id, on);
                  }}
                  onPreview={(item) => {
                    void report.openPreview(item.id, item.title);
                  }}
                />
                <div className={styles.total} data-report-part="total" aria-live="polite">
                  <span>{building ? 'Collecting again…' : 'Total size'}</span>
                  <span>{`${formatBytes(draft.totalBytes)}, ${draft.replaced} replaced`}</span>
                </div>
              </>
            )}
          </section>

          <section className={styles.section} aria-label="Hide more text">
            <h2 className={styles.heading}>Hide more text</h2>
            <Text tone="muted">
              Type a name, host or word to hide. It becomes {'<redacted>'} everywhere in the report
              text and the previews. It does not change screenshots (cover those in the image
              editor) or your reply e-mail.
            </Text>
            <div className={styles.hideRow}>
              <div className={styles.hideField}>
                <Field label="Text to hide" layout="stacked">
                  <TextInput value={hideText} onValueChange={setHideText} maxLength={200} />
                </Field>
              </div>
              <Button
                variant="secondary"
                disabledReason={
                  hideText.trim() === ''
                    ? 'Type the text to hide first.'
                    : building
                      ? 'Collecting.'
                      : undefined
                }
                onClick={() => {
                  void report.hide(hideText);
                  setHideText('');
                }}
              >
                Hide
              </Button>
            </div>
            {draft === undefined || draft.hideMore.length === 0 ? null : (
              <ul className={styles.hidden} aria-label="Hidden texts">
                {draft.hideMore.map((text) => (
                  <li key={text} className={styles.hiddenItem}>
                    <span>{text}</span>
                    <Button
                      variant="ghost"
                      size="compact"
                      description={`Show ${text} again`}
                      onClick={() => {
                        void report.unhide(text);
                      }}
                    >
                      Show again
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className={styles.section} aria-label="Contact and AI tools">
            <h2 className={styles.heading}>Contact and AI tools</h2>
            <Checkbox
              checked={details.contact}
              label="You may e-mail me about this report"
              readOnly={locked}
              onCheckedChange={(contact) => {
                report.detail({ contact });
              }}
            />
            {details.contact ? (
              <Field
                label="Reply e-mail"
                layout="stacked"
                help="Used only to contact you about this report. It is not redacted, and it is kept apart from the description."
              >
                <TextInput
                  value={details.email}
                  maxLength={254}
                  readOnly={locked}
                  onValueChange={(email) => {
                    report.detail({ email });
                  }}
                />
              </Field>
            ) : null}
            <Checkbox
              checked={details.allowAI}
              label="Let maintainers share my description with approved AI tools"
              readOnly={locked}
              onCheckedChange={(allowAI) => {
                report.detail({ allowAI });
              }}
            />
            <Text tone="muted">
              Off by default. Screenshots, e-mail and logs are never shared with AI tools.
            </Text>
          </section>
        </div>

        <footer className={styles.footer}>
          {outcome?.kind === 'saved' ? (
            <Notice
              tone="success"
              live="status"
            >{`Saved ${formatBytes(outcome.result.bytes)} to ${outcome.result.path}.`}</Notice>
          ) : null}
          <Delivery report={report} busy={busy} />
        </footer>
      </div>

      <Review report={report} />

      {preview === undefined ? null : (
        <PreviewSheet state={preview} onClose={report.closePreview} />
      )}
    </WindowFrame>
  );
}

const RECORD_SECONDS = 10;

/** The Slow category's capture: what "It was slow just now" took, and the window of 10 seconds to record while the slow thing is done again. */
function SlownessSection({ report }: ReportViewProps) {
  const { slowness, building } = report;
  const recording = slowness.phase === 'recording';
  const seconds = slowness.windowSeconds > 0 ? slowness.windowSeconds : RECORD_SECONDS;
  return (
    <section className={styles.section} aria-label="Slowness" data-report-part="slowness">
      <h2 className={styles.heading}>Slowness</h2>
      <Text tone="muted">
        {slowness.phase === 'none'
          ? 'Taking what the app holds of the last seconds…'
          : 'It was slow just now: the last seconds of the app are in the list below. To catch it as it happens, record and do the slow thing again.'}
      </Text>
      {slowness.error === undefined ? null : (
        <Notice tone="warning" live="status">
          {slowness.error}
        </Notice>
      )}
      {recording ? (
        <Notice
          tone="info"
          live="status"
        >{`Recording for ${seconds} seconds; keep doing what was slow.`}</Notice>
      ) : null}
      {slowness.phase === 'done' && slowness.error === undefined ? (
        <Notice tone="success" live="status">
          Recording done. Its profiles are in the list below.
        </Notice>
      ) : null}
      {slowness.notes.length === 0 ? null : (
        <ul className={styles.hidden} aria-label="Notes on the capture">
          {slowness.notes.map((note) => (
            <li key={note} className={styles.hiddenItem}>
              <span>{note}</span>
            </li>
          ))}
        </ul>
      )}
      <div className={styles.actions}>
        {recording ? (
          <Button
            variant="secondary"
            onClick={() => {
              void report.stopRecording();
            }}
          >
            Stop recording
          </Button>
        ) : (
          <Button
            variant="secondary"
            disabledReason={building ? 'Collecting.' : undefined}
            onClick={() => {
              void report.record();
            }}
          >
            {slowness.phase === 'done' ? 'Record again' : `Record ${RECORD_SECONDS} seconds`}
          </Button>
        )}
      </div>
    </section>
  );
}
