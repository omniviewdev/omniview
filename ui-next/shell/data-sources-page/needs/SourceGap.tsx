import { Button, LineChart, LoadingRegion, SectionCard, SegmentedControl, Stack, StatusMark, Text } from '@omniviewdev/kit';
import type { DetailChartSection } from '@omniviewdev/runtime/ui/pages/v1';
import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import { openHostPage } from '../../../plugins/host/hostPages';
import type { TabId, TabsStore } from '../../../shell';
import type { ConnectionSource } from '../../credentials-page/store';
import { dataSourcesPage } from '../lazyPage';
import { askDataSources, type Ask } from './ask';
import type { DatasourcesClient, Target } from '../types';
import { sentenceOf } from '../words';
import { needOf, type Need, type Offer } from './needed';
import styles from './SourceGap.module.css';

const VIEWS = [{ value: 'chart', label: 'Chart' }, { value: 'table', label: 'Table' }] as const;
// The page's charts show the time that is inspected, which takes them a line: without it the unseen chart would be a line shorter than the drawn one.
const NO_TIME = { timeMs: null, onChange: () => undefined };

export type SourceGapProps = {
  /** The connection the chart is read in. */
  readonly about: Target;
  readonly client: DatasourcesClient;
  readonly connections: ConnectionSource;
  readonly tabs: TabsStore;
  /** The tab the chart is in, which the person comes back to. */
  readonly tabId: TabId;
  /** The section of the chart, and its card as the page draws it with no reading. */
  readonly section: DetailChartSection;
  readonly drawn: ReactNode;
  /** How long a busy connection is waited for, each time it is asked again. */
  readonly delays?: readonly number[] | undefined;
};

/** What the host draws for a chart that needs a source: the card itself where there is nothing to say, and else a card of its height with one line and one button. The chart and the card's switch are there unseen: they are what its height comes from. */
export function SourceGap({ about: { plugin, connection }, client, connections, tabs, tabId, section, drawn, delays }: SourceGapProps): ReactNode {
  const { connections: listed } = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  // `null`: it could not be read, which is said; it is never taken for nothing to say.
  const [need, setNeed] = useState<Need | null | undefined>(undefined);
  const [heard, setHeard] = useState(0);
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [using, setUsing] = useState(false);
  const readAgain = useCallback(() => {
    setHeard((before) => before + 1);
  }, []);
  useEffect(() => client.onHealth(readAgain), [client, readAgain]);
  const shape = listed.map((each) => `${each.plugin}\n${each.key}`).join('\n');
  const waiting = section.loading === true;
  useEffect(() => {
    if (waiting) {
      return undefined;
    }

    let current = true;
    needOf(client, connections.getSnapshot().connections, { plugin, connection }, delays).then(
      (next) => {
        if (current) {
          setNeed(next);
        }
      },
      (error: unknown) => {
        console.warn('[data-sources] what a chart needs could not be read', error);
        if (current) {
          setNeed(null);
        }
      },
    );
    return () => {
      current = false;
    };
  }, [client, connections, plugin, connection, delays, shape, heard, waiting]);

  /** Shares the saved source with this connection; the host asks first. */
  const use = ({ target, id }: Offer): void => {
    setUsing(true);
    setRefused(undefined);
    client.addBinding({ plugin, connection }, target, id)
      .then(readAgain, (error: unknown) => {
        setRefused(sentenceOf(error));
      })
      .finally(() => {
        setUsing(false);
      });
  };

  const go = (ask: Ask): void => {
    askDataSources(ask);
    // A tab of its own: the page with the chart stays where it is.
    openHostPage(tabs, dataSourcesPage, 'chart', 'new');
  };

  // While the readings are on their way nothing is said of a source.
  const said = waiting ? undefined : need;
  if (said?.kind === 'none') {
    return drawn;
  }

  const { range, format, min, max, thresholds, height, series } = section;
  const offered = said?.kind === 'add' ? said.use : undefined;
  return (
    <SectionCard title={section.title} count={section.count} actions={<span className={styles.unseen} inert aria-hidden="true"><SegmentedControl label={`${section.title} view`} options={VIEWS} value="chart" onValueChange={() => undefined} /></span>} pad data-detail-section={section.id}>
      <div className={styles.gap}>
        <div className={styles.unseen} inert aria-hidden="true">
          <LineChart label={section.label ?? section.title} view="chart" inspection={NO_TIME} series={series} range={range} format={format} min={min} max={max} thresholds={thresholds} height={height} />
        </div>
        {said === undefined ? <LoadingRegion label={waiting ? 'history' : 'data sources'} lines={5} /> : (
          <div className={styles.said}>
            <Stack gap={8}>
              {said === null ? <Text as="p" variant="title">Could not read the data sources</Text> : said.kind === 'add' ? <Text as="p" variant="title">No history yet</Text> : (
                <>
                  <Text as="p" variant="title"><bdi>{said.name}</bdi></Text>
                  <Text as="p" tone="muted">
                    <StatusMark role={said.standing.role} />
                    {` ${said.standing.word}`}
                  </Text>
                </>
              )}
              <div className={styles.ways}>
                {said === null ? <Button onClick={() => {
                  setNeed(undefined);
                  readAgain();
                }}>Try again</Button> : said.kind === 'add' ? (
                  <>
                    {offered === undefined ? null : <Button variant="primary" busy={using} onClick={() => {
                      use(offered);
                    }}>{offered.maker === undefined ? `Use ${offered.name}` : `Use ${offered.name} ${offered.maker}`}</Button>}
                    <Button variant={offered === undefined ? 'primary' : undefined} icon="plus" onClick={() => {
                      go({ kind: 'add', about: { plugin, connection }, back: () => {
                        tabs.activate(tabId);
                      } });
                    }}>Add source</Button>
                  </>
                ) : (
                  <Button onClick={() => {
                    go({ kind: 'open', target: said.target, id: said.id });
                  }}>Open source</Button>
                )}
              </div>
              {refused === undefined ? null : <Text as="p" tone="muted">{refused}</Text>}
            </Stack>
          </div>
        )}
      </div>
    </SectionCard>
  );
}
