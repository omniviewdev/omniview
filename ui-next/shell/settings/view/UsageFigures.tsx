import { Badge, Meter, MissingValue, Readout, tip } from '@omniviewdev/kit';
import {
  NEAR_LIMIT,
  dayText,
  daysText,
  sizeText,
  type ConnectionFigures,
  type HistoryFigures,
  type Level,
} from './historyUsage';
import { USAGE } from './historyWords';
import styles from './UsageFigures.module.css';

// How much a connection's history holds, drawn as numbers and marks and no sentence: what it uses of its size limit (the history keeps each connection's within it, and tells the page how much it holds), the live resources it has now and the day its
// history begins. A figure the host does not say is a dash, never zero. A mark is a name of at most three words, and what it means is the page's guide. A connection that reads the same cluster or account as another holds the same size.

const TONE: Readonly<Record<Level, 'warning' | 'error' | undefined>> = {
  within: undefined,
  near: 'warning',
  at: 'error',
  over: 'error',
};

/** The mark of a connection whose history is near its limit, at it, or over it: none while it is within, and none when the host sets no limit. */
export function SizeMark({ held }: { readonly held: HistoryFigures | undefined }) {
  if (held === undefined || held.level === 'within') {
    return null;
  }

  const near = held.level === 'near';
  return (
    <Badge
      icon={near ? 'status-warning' : 'triangle-alert'}
      tone={near ? 'warning' : 'error'}
      label={near ? USAGE.near : held.level === 'at' ? USAGE.at : USAGE.over}
      data-settings-part="usage-mark"
    />
  );
}

/**
 * What one connection holds: how much its history uses of its limit, as a bar and beside it the days the limit keeps at the rate so far (an estimate, so it has a tilde); how many live resources it has now, as a bar of its share of the largest (the
 * scale is the largest count of the list, so that equal counts are equal bars) beside the count; and the day its history begins. The size is a number alone when the host sets no limit. The count is a lower bound when the host listed only part of what the
 * connection reaches. The bar of the resources has the connection's share of all that are counted for its tip.
 */
export function RowFigures({
  figures,
  share,
  largest,
  held,
}: {
  readonly figures: ConnectionFigures;
  readonly share: number | undefined;
  readonly largest: number;
  readonly held: HistoryFigures | undefined;
}) {
  const { resources, atLeast, since, size } = figures;
  const day = since === undefined ? '' : dayText(since);
  return (
    <span className={styles.figures} data-ov-part="figures">
      {size === undefined ? (
        <MissingValue name={`${USAGE.size}: ${USAGE.notKnown}`} />
      ) : held === undefined ? (
        <span data-ov-part="size" {...tip(USAGE.size)}>
          <Readout width="short">{sizeText(size.used)}</Readout>
        </span>
      ) : (
        <span className={styles.size} data-ov-part="size" data-ov-level={held.level}>
          <Meter
            label={USAGE.size}
            size="micro"
            max={held.limit}
            valueWidth={18}
            parts={[
              {
                value: held.used,
                label: `${USAGE.used} ${sizeText(held.used)}`,
                tone: TONE[held.level],
              },
            ]}
            marks={[
              { at: held.limit * NEAR_LIMIT, label: USAGE.near, tone: 'warning', dashed: true },
            ]}
            valueText={`${sizeText(held.used)} / ${sizeText(held.limit)}`}
          />
          {held.keptDays === undefined ? null : (
            <span data-ov-part="kept" {...tip(USAGE.kept)}>
              <Readout width="short">{daysText(held.keptDays)}</Readout>
            </span>
          )}
        </span>
      )}
      {resources === undefined ? (
        <MissingValue name={`${USAGE.resources}: ${USAGE.notKnown}`} />
      ) : (
        <Meter
          label={USAGE.resources}
          size="micro"
          max={largest}
          valueWidth={10}
          parts={[
            {
              value: resources,
              label:
                share === undefined
                  ? USAGE.resources
                  : `${USAGE.share} ${String(Math.round(share * 100))}%`,
            },
          ]}
          valueText={`${resources.toLocaleString('en-US')}${atLeast ? '+' : ''}`}
        />
      )}
      {day === '' ? (
        <MissingValue name={`${USAGE.since}: ${USAGE.notKnown}`} />
      ) : (
        <span {...tip(USAGE.since)}>
          <Readout width="long">{day}</Readout>
        </span>
      )}
    </span>
  );
}
