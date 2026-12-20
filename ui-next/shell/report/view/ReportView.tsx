import { Button, Field, Notice, SegmentedControl, Select, Text, TextArea, TextInput } from '@omniviewdev/kit';
import { useState } from 'react';
import { CATEGORIES, categoryOf, formatBytes } from '../model';
import type { useReport } from '../useReport';
import { IncludeList } from './IncludeList';
import { PreviewSheet } from './PreviewSheet';
import styles from './Report.module.css';

export type ReportViewProps = { readonly report: ReturnType<typeof useReport> };

const NO_PLUGIN = '';
const MAX_TITLE = 200;

/** The Report a problem window's content: the form, the include list and the two destinations. Nothing leaves the computer until the person acts. */
export function ReportView({ report }: ReportViewProps) {
  const { draft, form, building, busy, error, outcome, preview, problem } = report;
  const [hideText, setHideText] = useState('');
  const category = categoryOf(form.category);
  const plugins = draft?.plugins ?? [];
  const pluginOptions = [
    { value: NO_PLUGIN, label: 'No plugin' },
    ...plugins.map((plugin) => ({ value: plugin.id, label: plugin.version === '' ? plugin.name || plugin.id : `${plugin.name || plugin.id} ${plugin.version}` })),
    ...(form.plugin !== NO_PLUGIN && !plugins.some((plugin) => plugin.id === form.plugin) ? [{ value: form.plugin, label: form.plugin }] : []),
  ];
  const crashes = draft?.crashes ?? [];

  return (
    <div className={styles.window} data-report-part="window" data-category={category}>
      <div className={styles.scroll}>
        <Text as="h1" variant="heading">Report a problem</Text>
        <Text tone="muted">Nothing is sent from here. You choose what goes in, look at every part of it, and then open a GitHub issue or save the bundle.</Text>
        {error === undefined ? null : <Notice tone="error" live="alert">{error}</Notice>}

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
            <TextInput autoFocus value={form.title} maxLength={MAX_TITLE} onValueChange={(title) => {
              report.edit({ title }); 
            }} />
          </Field>
          <Field label="Description" required layout="stacked" help="What happened, and what you expected. It is redacted like the rest.">
            <TextArea value={form.description} rows={5} onValueChange={(description) => {
              report.edit({ description }); 
            }} />
          </Field>
          <Field label="Steps to reproduce" layout="stacked">
            <TextArea value={form.steps} rows={3} onValueChange={(steps) => {
              report.edit({ steps }); 
            }} />
          </Field>
          <Field label="Plugin" layout="stacked" help="Its log is included, and a plugin problem goes to its own tracker when it has one.">
            <Select
              value={form.plugin}
              options={pluginOptions}
              onValueChange={(plugin) => {
                void report.setPlugin(plugin);
              }}
            />
          </Field>
          {category === 'crash' && crashes.length > 0 ? (
            <Field label="Crash report" layout="stacked" help="Its fingerprint and top frames go in the issue.">
              <Select
                value={report.crashId}
                options={crashes.map((crash) => ({ value: crash.id, label: `${crash.service} ${crash.kind} ${crash.when}` }))}
                onValueChange={(id) => {
                  void report.setCrash(id);
                }}
              />
            </Field>
          ) : null}
        </section>

        {category === 'slow' ? <SlownessSection report={report} /> : null}

        <section className={styles.section} aria-label="What to include">
          <h2 className={styles.heading}>What to include</h2>
          {draft === undefined ? (
            <Text tone="muted">{building ? 'Collecting what the bundle can hold…' : 'Nothing was collected.'}</Text>
          ) : (
            <>
              <IncludeList items={draft.items} onToggle={(id, on) => {
                void report.toggle(id, on); 
              }} onPreview={(item) => {
                void report.openPreview(item.id, item.title); 
              }} />
              <div className={styles.total} data-report-part="total" aria-live="polite">
                <span>{building ? 'Collecting again…' : 'Total size'}</span>
                <span>{`${formatBytes(draft.totalBytes)}, ${draft.replaced} replaced`}</span>
              </div>
            </>
          )}
        </section>

        <section className={styles.section} aria-label="Hide more text">
          <h2 className={styles.heading}>Hide more text</h2>
          <Text tone="muted">Type a name, host or word to hide. It becomes {'<redacted>'} everywhere in the bundle and the previews.</Text>
          <div className={styles.hideRow}>
            <div className={styles.hideField}>
              <Field label="Text to hide" layout="stacked">
                <TextInput value={hideText} onValueChange={setHideText} maxLength={200} />
              </Field>
            </div>
            <Button
              variant="secondary"
              disabledReason={hideText.trim() === '' ? 'Type the text to hide first.' : building ? 'Collecting.' : undefined}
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
                  <Button variant="ghost" size="compact" description={`Show ${text} again`} onClick={() => {
                    void report.unhide(text); 
                  }}>
                    Show again
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>

      <footer className={styles.footer}>
        {outcome?.kind === 'issue' ? (
          <Notice tone={outcome.link.opened ? 'success' : 'warning'} live="status">
            {outcome.link.prefilled
              ? `Opened ${outcome.link.destination}. The text holds no logs${outcome.link.truncated ? ' and was cut to fit' : ''}. Save the bundle and attach it by hand.`
              : `Opened ${outcome.link.destination}. That tracker does not take prefilled text: copy it from your description. Save the bundle and attach it by hand.`}
          </Notice>
        ) : null}
        {outcome?.kind === 'saved' ? <Notice tone="success" live="status">{`Saved ${formatBytes(outcome.result.bytes)} to ${outcome.result.path}.`}</Notice> : null}
        <div className={styles.actions}>
          <Button
            variant="primary"
            busy={busy === 'issue'}
            disabledReason={problem ?? (draft === undefined ? 'Wait for the bundle to be collected.' : undefined)}
            description={draft === undefined ? undefined : `Goes to ${draft.destination}`}
            onClick={() => {
              void report.openIssue();
            }}
          >
            Open a GitHub issue
          </Button>
          <Button
            busy={busy === 'save'}
            disabledReason={problem ?? (draft === undefined ? 'Wait for the bundle to be collected.' : undefined)}
            onClick={() => {
              void report.save();
            }}
          >
            Save bundle…
          </Button>
          <Text variant="caption" tone="muted">{draft === undefined ? '' : `The issue goes to ${draft.destination}.`}</Text>
        </div>
      </footer>

      {preview === undefined ? null : <PreviewSheet state={preview} onClose={report.closePreview} />}
    </div>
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
        {slowness.phase === 'none' ? 'Taking what the app holds of the last seconds…' : 'It was slow just now: the last seconds of the app are in the list below. To catch it as it happens, record and do the slow thing again.'}
      </Text>
      {slowness.error === undefined ? null : <Notice tone="warning" live="status">{slowness.error}</Notice>}
      {recording ? <Notice tone="info" live="status">{`Recording for ${seconds} seconds; keep doing what was slow.`}</Notice> : null}
      {slowness.phase === 'done' && slowness.error === undefined ? <Notice tone="success" live="status">Recording done. Its profiles are in the list below.</Notice> : null}
      {slowness.notes.length === 0 ? null : (
        <ul className={styles.hidden} aria-label="Notes on the capture">
          {slowness.notes.map((note) => (
            <li key={note} className={styles.hiddenItem}><span>{note}</span></li>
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
