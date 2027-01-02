import { useEffect, useState } from 'react';
import { CopyButton } from '../../shared/CopyButton';
import { entryText, type LineDetails as OpenLine } from '../../log/logViewModel';
import { paintOf } from '../../log/spans';
import { formatDated, lineInstant } from '../../log/time';
import type { LogFeed, LogFeedField, LogFeedLineDetail, LogTimestamps } from '../../log/types';
import { Icon } from '../Icon';
import { InspectorPanel } from '../InspectorPanel';
import { KeyValue, type KeyValueRow } from '../KeyValue';
import { LEVELS, Text } from './LogRow';
import styles from './LogView.module.css';

const FORMATS: Readonly<Record<string, string>> = {
  json: 'JSON',
  logfmt: 'logfmt',
  klog: 'klog',
  access: 'Access log',
};
const COPY_FAILED = 'Could not copy.';

/** What the feed answered for a line, and undefined while it has not. */
type Read = { readonly seq: number; readonly feed: LogFeed; readonly says: Said };
type Said = LogFeedLineDetail | 'gone' | 'failed';

/** What the line says, as its feed reads it. */
function useLine(feed: LogFeed, seq: number): Said | undefined {
  const [read, setRead] = useState<Read>();
  useEffect(() => {
    let left = false;
    const take = (says: Said) => {
      if (!left) {
        setRead({ seq, feed, says });
      }
    };

    feed.readLine?.(seq).then(
      (line) => {
        take(line ?? 'gone');
      },
      () => {
        take('failed');
      },
    );
    return () => {
      left = true;
    };
  }, [feed, seq]);
  return read?.seq === seq && read.feed === feed ? read.says : undefined;
}

function FieldValue({ field: { name, value, color } }: { readonly field: LogFeedField }) {
  const { syntax } = paintOf(color);
  return (
    <span className={styles.fieldValue}>
      <span data-ov-syntax={syntax} data-ov-selectable>
        {value}
      </span>
      <span className={styles.fieldActions}>
        <CopyButton
          text={value}
          label={`Copy value of ${name}`}
          tip="Copy value"
          copied="Value copied"
          failed={COPY_FAILED}
        />
        <CopyButton
          text={`${name}=${value}`}
          label={`Copy ${name} and value`}
          tip="Copy name and value"
          icon="braces"
          copied="Name and value copied"
          failed={COPY_FAILED}
        />
      </span>
    </span>
  );
}

type LineDetailsProps = {
  readonly feed: LogFeed;
  readonly line: OpenLine;
  readonly timestamps: LogTimestamps;
  readonly onClose: () => void;
};

/** One line of the log: when and where it was written, how serious it is, what it says, and its fields. */
export function LineDetails({
  feed,
  line: { entry, source },
  timestamps,
  onClose,
}: LineDetailsProps) {
  const says = useLine(feed, entry.seq);
  const said = typeof says === 'object' ? says : undefined;
  const level = entry.level === undefined ? undefined : LEVELS[entry.level];
  const message = said === undefined || said.message === '' ? entry.text : said.message;
  const time = formatDated(lineInstant(entry), timestamps);
  const names = new Map(feed.getSnapshot().dimensions?.map(({ key, label }) => [key, label]));
  const facts: KeyValueRow[] = [
    ...(source === undefined ? [] : [{ id: 'source', label: 'Source', value: source.label }]),
    ...Object.entries(source?.labels ?? {}).map(([key, value]) => ({
      id: `label ${key}`,
      label: names.get(key) ?? key,
      value,
    })),
    ...(said === undefined || FORMATS[said.format] === undefined
      ? []
      : [{ id: 'format', label: 'Format', value: FORMATS[said.format] }]),
  ];
  const note =
    says === 'gone'
      ? 'This line is no longer held, so its fields cannot be read.'
      : says === 'failed'
        ? 'The fields of this line could not be read.'
        : said?.cut === true
          ? 'The line has more than is listed here.'
          : undefined;
  return (
    <aside
      className={styles.details}
      aria-label="Line details"
      data-ov-part="log-details"
      data-ov-level={entry.level}
    >
      <InspectorPanel
        title="Line details"
        stateMark={
          level === undefined ? undefined : (
            <span className={styles.detailsLevel}>
              <Icon name={level.glyph} />
              {level.word}
            </span>
          )
        }
        meta={time}
        onClose={onClose}
      >
        <div className={styles.message}>
          <span className={styles.messageText} data-ov-selectable>
            <Text
              text={message}
              spans={message === entry.text ? entry.spans : undefined}
              current={false}
              pattern={undefined}
            />
          </span>
          <CopyButton
            text={entryText(entry, source?.label, timestamps)}
            label="Copy line"
            tip="Copy line"
            copied="Line copied"
            failed={COPY_FAILED}
          />
        </div>
        {facts.length === 0 ? null : <KeyValue rows={facts} labelWidth={96} />}
        {said === undefined || said.fields.length === 0 ? null : (
          <section className={styles.fields} aria-label="Fields">
            <h3>Fields</h3>
            <KeyValue
              labelWidth={130}
              rows={said.fields.map((field, index) => ({
                id: `${String(index)} ${field.name}`,
                label: field.name,
                mono: true,
                value: field.value === '' ? undefined : <FieldValue field={field} />,
              }))}
            />
          </section>
        )}
        {note === undefined ? null : <p className={styles.detailsNote}>{note}</p>}
      </InspectorPanel>
    </aside>
  );
}
