import { KeyValue, TagList, Text } from '@omniviewdev/kit';
import type { GraphHistoryDetails } from '@omniviewdev/runtime/models';
import type { Recorded } from '../core/inspector';
import { INSPECTOR } from '../words';
import styles from './Page.module.css';

// What the history recorded of a resource at one time: its labels (those it holds by name only are listed apart, with their values withheld) and the facts of its kind. The inspector of the graph and the version pane of the History view both draw it.

/** `kindDetails`: what the history records of this kind. A kind recorded with no labels or facts says so, and a kind that declares none says why the facts are few. */
export function RecordedFacts({ recorded, kindDetails }: { readonly recorded: Recorded; readonly kindDetails: GraphHistoryDetails | undefined }) {
  if (kindDetails === 'sensitive') {
    return <p className={styles.note}>{INSPECTOR.sensitive}</p>;
  }

  return (
    <>
      <div className={styles.block}>
        <Text as="h3" variant="title">
          {INSPECTOR.labels}
        </Text>
        {recorded.labels.length === 0 && recorded.withheldLabels.length === 0 ? <p className={styles.note}>{INSPECTOR.noLabels}</p> : null}
        {recorded.labels.length === 0 ? null : <TagList label={INSPECTOR.labels} items={recorded.labels} />}
        {recorded.withheldLabels.length === 0 ? null : (
          <>
            <p className={styles.note}>{INSPECTOR.withheldLabels}</p>
            <TagList label={INSPECTOR.withheldList} items={recorded.withheldLabels} />
          </>
        )}
      </div>
      <div className={styles.block}>
        <Text as="h3" variant="title">
          {INSPECTOR.recorded}
        </Text>
        {recorded.attributes === undefined ? (
          <p className={styles.note}>{INSPECTOR.noDetails}</p>
        ) : (
          <>
            <KeyValue
              rows={recorded.attributes.map((fact) => ({
                id: fact.id,
                label: fact.label,
                mono: fact.mono,
                value:
                  fact.items === undefined ? (
                    fact.value
                  ) : (
                    <>
                      <TagList label={fact.label} items={fact.items.map((item) => ({ key: item }))} />
                      {fact.moreItems === undefined || fact.moreItems === 0 ? null : <p className={styles.note}>{INSPECTOR.moreItems(fact.moreItems)}</p>}
                    </>
                  ),
              }))}
            />
            {recorded.moreAttributes === 0 ? null : <p className={styles.note}>{INSPECTOR.moreDetails(recorded.moreAttributes)}</p>}
            {kindDetails === 'undeclared' ? <p className={styles.note}>{INSPECTOR.undeclaredDetails}</p> : null}
          </>
        )}
      </div>
    </>
  );
}
