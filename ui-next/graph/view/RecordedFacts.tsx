import { Badge, KeyValue, TagList, Text } from '@omniviewdev/kit';
import type { GraphHistoryDetails } from '@omniviewdev/runtime/models';
import type { RecordedVersion } from '@omniviewdev/runtime/api';
import { INSPECTOR } from '../words';
import { Marks } from './Marks';
import styles from './Page.module.css';

// What the history recorded of a resource at one time: its labels (those it holds by name only are listed apart, behind a lock) and the facts of its kind. The inspector of the graph and the version pane of the History view both draw it. It says no sentence: a kind that is
// sensitive is a shield, labels held by name only are a lock, details as of the last change are a half circle, and each has its name as its tip.

/** `kindDetails`: what the history records of this kind. A kind recorded with no labels or facts has no such section, and a kind that is sensitive has a shield and nothing else. */
export function RecordedFacts({
  recorded,
  kindDetails,
}: {
  readonly recorded: RecordedVersion;
  readonly kindDetails: GraphHistoryDetails | undefined;
}) {
  if (kindDetails === 'sensitive') {
    return <Marks marks={[{ icon: 'shield', ...INSPECTOR.marks.sensitive }]} />;
  }

  const hasLabels = recorded.labels.length > 0 || recorded.withheldLabels.length > 0;
  return (
    <>
      {hasLabels ? (
        <div className={styles.block}>
          <Text as="h3" variant="title">
            {INSPECTOR.labels}
          </Text>
          {recorded.labels.length === 0 ? null : (
            <TagList label={INSPECTOR.labels} items={recorded.labels} />
          )}
          {recorded.withheldLabels.length === 0 ? null : (
            <div className={styles.withheld}>
              <Badge icon="lock" {...INSPECTOR.marks.withheld} />
              <TagList label={INSPECTOR.withheldList} items={recorded.withheldLabels} />
            </div>
          )}
        </div>
      ) : null}
      {recorded.attributes === undefined ? null : (
        <div className={styles.block}>
          <Text as="h3" variant="title">
            {INSPECTOR.recorded}
          </Text>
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
                    {fact.moreItems === undefined || fact.moreItems === 0 ? null : (
                      <span className={styles.more}>{INSPECTOR.moreItems(fact.moreItems)}</span>
                    )}
                  </>
                ),
            }))}
          />
          <Marks
            marks={[
              ...(recorded.moreAttributes === 0
                ? []
                : [
                    {
                      icon: 'plus' as const,
                      count: recorded.moreAttributes,
                      ...INSPECTOR.marks.moreDetails(recorded.moreAttributes),
                    },
                  ]),
              ...(kindDetails === 'undeclared'
                ? [{ icon: 'circle-half' as const, ...INSPECTOR.marks.undeclared }]
                : []),
            ]}
          />
        </div>
      )}
    </>
  );
}
