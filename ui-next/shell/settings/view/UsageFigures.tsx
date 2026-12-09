import { Badge, Icon, Meter, MissingValue, Readout, tip } from '@omniviewdev/kit';
import { NEAR_LIMIT, dayText, daysText, sizeText, type ConnectionFigures, type HistoryFigures } from './historyUsage';
import { USAGE } from './historyWords';
import styles from './UsageFigures.module.css';

// How much the history holds, drawn as numbers and marks and no sentence: the gauge of the whole history against its size limit, and for each connection the figures the host reports of it. A figure the host does not say is a dash, never zero. A
// mark is a name of at most three words, and what it means is the page's guide. The size is the whole history's: a connection has no size of its own, so none is drawn for it.

/** The history against its size limit: what it uses of the limit, a line where it is near it, the days the limit keeps at the rate so far (an estimate, so it has a tilde) and, when near or at the limit, its mark. */
export function UsageGauge({ figures }: { readonly figures: HistoryFigures }) {
  const { used, limit, level, keptDays } = figures;
  return (
    <div className={styles.gauge} data-ov-part="usage" data-ov-level={level}>
      <span className={styles.glyph} aria-hidden="true">
        <Icon name="gauge" />
      </span>
      <div className={styles.meter}>
        <Meter
          label={USAGE.meter}
          max={limit}
          valueWidth={18}
          parts={[{ value: used, label: `${USAGE.used} ${sizeText(used)}`, tone: level === 'within' ? undefined : level === 'near' ? 'warning' : 'error' }]}
          marks={[{ at: limit * NEAR_LIMIT, label: USAGE.near, tone: 'warning', dashed: true }]}
          valueText={`${sizeText(used)} / ${sizeText(limit)}`}
        />
      </div>
      {keptDays === undefined ? null : (
        <span data-ov-part="kept" {...tip(USAGE.kept)}>
          <Readout width="short">{daysText(keptDays)}</Readout>
        </span>
      )}
      {level === 'within' ? null : <Badge icon={level === 'at' ? 'triangle-alert' : 'status-warning'} tone={level === 'at' ? 'error' : 'warning'} label={level === 'at' ? USAGE.at : USAGE.near} data-settings-part="usage-mark" />}
    </div>
  );
}

/**
 * What one connection holds: how many live resources it has now, as a bar of its share of the largest (the scale is the largest count of the list, so that equal counts are equal bars) beside the count, and the day its history begins. The count is
 * a lower bound when the host listed only part of what the connection reaches. The bar's tip is the connection's share of all that are counted.
 */
export function RowFigures({ figures, share, largest }: { readonly figures: ConnectionFigures; readonly share: number | undefined; readonly largest: number }) {
  const { resources, atLeast, since } = figures;
  const day = since === undefined ? '' : dayText(since);
  return (
    <span className={styles.figures} data-ov-part="figures">
      {resources === undefined ? (
        <MissingValue name={`${USAGE.resources}: ${USAGE.notKnown}`} />
      ) : (
        <Meter
          label={USAGE.resources}
          size="micro"
          max={largest}
          valueWidth={10}
          parts={[{ value: resources, label: share === undefined ? USAGE.resources : `${USAGE.share} ${String(Math.round(share * 100))}%` }]}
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
