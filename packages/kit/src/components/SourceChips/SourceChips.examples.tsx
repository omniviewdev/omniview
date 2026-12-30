import {
  Button,
  LogView,
  PagedPicker,
  SourceChips,
  Text,
  type LogFeedDimension,
  type LogFeedSource,
  type MenuItem,
  type PagedPickerRow,
  type PagedPickerState,
  type SourceChipsChange,
} from '@omniviewdev/kit';
import { useState } from 'react';
import { ExampleStage } from '../../shared/ExampleStage';
import { fixedFeed } from './fixedFeed';
import { sourceCatalog } from './sourceCatalog';
import styles from './SourceChips.examples.module.css';

// Each example is a strip written the way a host writes it: the host holds which sources are on, and what the strip reports becomes it. The strip sits in a stand-in for the log's filter row, at a width where the
// state it is named for is what it shows. A press is reported 300 ms after the last; right-press a chip (or focus it and press Shift+F10) for its menu.

const DIMENSIONS: readonly LogFeedDimension[] = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

/** The states of a source as a picker row says them, in the host's words. */
const STATES: readonly PagedPickerState[] = [
  { id: 'streaming', label: 'Streaming', role: 'running' },
  { id: 'connecting', label: 'Connecting', role: 'progress' },
  { id: 'reconnecting', label: 'Reconnecting', role: 'progress' },
  { id: 'waiting', label: 'Waiting', role: 'progress', queued: true },
  { id: 'pending', label: 'Pending', role: 'progress', queued: true },
  { id: 'ended', label: 'Ended', role: 'stopped' },
  { id: 'failed', label: 'Failed', role: 'error' },
  { id: 'available', label: 'Not selected', role: 'stopped' },
];

const source = (
  instance: string,
  part: string,
  over: Partial<LogFeedSource> = {},
): LogFeedSource => ({
  id: `${instance}/${part}`,
  label: `${instance}/${part}`,
  state: 'streaming',
  labels: { instance, part },
  ...over,
});

type Width = 'roomy' | 'wide' | 'medium' | 'narrow';

type SceneProps = {
  readonly sources: readonly LogFeedSource[];
  /** The ids that are on to begin with. */
  readonly on: readonly string[];
  readonly width: Width;
  /** The sources are the whole catalog, and the listing is only the ones that are on: a catalog of more than 50 sources lists only the sources that are selected. */
  readonly partial?: boolean;
  readonly menuItems?: (source: LogFeedSource) => readonly MenuItem[];
};

const say = (change: SourceChipsChange): string =>
  [
    change.on.length === 0 ? '' : `on ${change.on.join(', ')}`,
    change.off.length === 0 ? '' : `off ${change.off.join(', ')}`,
  ]
    .filter((part) => part !== '')
    .join('; ');

/** What every example is: the strip in the row, and a line that says what it reported. */
function Scene({ sources, on, width, partial = false, menuItems }: SceneProps) {
  const [shown, setShown] = useState<ReadonlySet<string>>(() => new Set(on));
  const [reported, setReported] = useState('');
  const [catalog] = useState(() => {
    const rows: PagedPickerRow[] = sources.map((entry) => ({
      id: entry.id,
      label: entry.label ?? entry.id,
      values: entry.labels,
      default: true,
      state: entry.state,
      note: entry.message,
    }));
    return sourceCatalog(rows, 50, DIMENSIONS);
  });
  const listing = partial ? sources.filter((entry) => shown.has(entry.id)) : sources;
  return (
    <div className={styles.scene}>
      <div className={`${styles.row} ${styles[width]}`}>
        <Button size="compact">Since 5m</Button>
        <SourceChips
          label="Sources"
          sources={listing}
          total={partial ? sources.length : undefined}
          dimensions={DIMENSIONS}
          shown={shown}
          menuItems={menuItems}
          onShownChange={(change) => {
            setReported(say(change));
            setShown(
              (previous) =>
                new Set([...previous, ...change.on].filter((id) => !change.off.includes(id))),
            );
          }}
          picker={
            <PagedPicker
              label="Sources"
              trigger={`${shown.size} of ${sources.length} sources`}
              selection={{ rules: [], include: [...shown], exclude: [] }}
              loadPage={catalog.loadPage}
              loadFacetValues={catalog.loadFacetValues}
              dimensions={DIMENSIONS}
              states={STATES}
              footer={`${shown.size} selected`}
              onApply={(result) => {
                setShown(new Set(catalog.ids(result.selection)));
              }}
            />
          }
        />
      </div>
      <output className={styles.said}>
        <Text variant="caption" tone="muted">
          {reported === '' ? 'Nothing reported yet' : `Reported: ${reported}`}
        </Text>
      </output>
    </div>
  );
}

const FEW = [
  source('checkout-7d8c', 'app'),
  source('checkout-7d8c', 'proxy'),
  source('payments-5f4b', 'app'),
];

/** Three sources: a chip each while they fit the row, with the hue and the words the source has in the log's Source column. A chip that is pressed is on; press one and the strip reports it 300 ms after the last press. */
export const FewSources = () => (
  <Scene sources={FEW} on={[FEW[0]?.id ?? '', FEW[1]?.id ?? '']} width="wide" />
);

/** The same three sources in a row with no room for them: one summary button that says how many are on, and opens the picker (search, a button for each dimension, a state filter, a list that pages). */
export const Narrow = () => <Scene sources={FEW} on={[FEW[0]?.id ?? '']} width="narrow" />;

const MANY = Array.from({ length: 20 }, (_, index) => [
  source(`instance-${String(index + 1).padStart(2, '0')}`, 'app'),
  source(`instance-${String(index + 1).padStart(2, '0')}`, 'proxy'),
]).flat();

/** Forty sources, twenty of them on: they do not fit a row, so the strip is one summary button ("20 of 40 sources"), and the picker is where they are chosen. Apply or close the picker to change which are on. */
export const ManySources = () => (
  <Scene sources={MANY} on={MANY.slice(0, 20).map((entry) => entry.id)} width="medium" />
);

const CATALOG = Array.from({ length: 340 }, (_, index) =>
  source(`instance-${String(index + 1).padStart(3, '0')}`, 'app'),
);

/**
 * A catalog of 340 sources of which three are on. A catalog of more than 50 sources lists only the sources that are selected, so the listing the strip is given holds three sources and `total` says there are 340: the strip is
 * the summary ("3 of 340 sources") though three chips would fit, since the chips would be all it had and the picker is the way to the rest. Apply a selection in the picker and the listing follows it.
 */
export const PartOfTheCatalog = () => (
  <Scene
    sources={CATALOG}
    on={CATALOG.slice(0, 3).map((entry) => entry.id)}
    width="roomy"
    partial
  />
);

const STATE_SOURCES: readonly LogFeedSource[] = [
  source('api-1', 'app', { state: 'connecting' }),
  source('api-2', 'app', {
    state: 'reconnecting',
    message: 'the connection was reset, trying again',
  }),
  source('api-3', 'app', { state: 'waiting', message: 'limit 20 reached' }),
  source('api-4', 'app', { state: 'pending', message: 'it has no instance yet' }),
  source('api-5', 'app', { state: 'streaming' }),
  source('api-6', 'app', { state: 'ended', message: 'No previous instance' }),
  source('api-7', 'app', { state: 'failed', message: 'Forbidden' }),
  source('api-8', 'app', { state: 'removed' }),
  source('api-9', 'app', { state: 'available' }),
];

/**
 * A source in every state a chip says: connecting and reconnecting (the loader), waiting and pending (the clock), ended (stopped), failed (an error) and removed (struck through); a source that
 * streams, and one that is only in the catalog, have no glyph. A state is never colour alone: hover or focus a chip for the words, with the producer's reason after them (the names are alike so that the glyph is what tells them apart).
 */
export const States = () => (
  <Scene
    sources={STATE_SOURCES}
    on={STATE_SOURCES.filter(
      (entry) => entry.state !== 'available' && entry.state !== 'removed',
    ).map((entry) => entry.id)}
    width="roomy"
  />
);

const OVER_THE_LIMIT: readonly LogFeedSource[] = [
  source('api-1', 'app'),
  source('api-2', 'app'),
  source('api-3', 'app'),
  source('api-4', 'app', { state: 'failed', message: 'Forbidden' }),
  source('api-5', 'app', { state: 'waiting', message: 'limit 4 reached' }),
  source('api-6', 'app', { state: 'waiting', message: 'limit 4 reached' }),
  source('api-7', 'app', { state: 'waiting', message: 'limit 4 reached' }),
];

/** Four sources stream (the limit), three more that match wait for a slot, and one failed for good: its menu has Try again after "Show only this" and "Show all". Right-press the failed chip. */
export const FailedAndWaiting = () => (
  <Scene
    sources={OVER_THE_LIMIT}
    on={OVER_THE_LIMIT.map((entry) => entry.id)}
    width="wide"
    menuItems={(entry) =>
      entry.state === 'failed'
        ? [{ kind: 'action', id: 'retry', label: 'Try again', onSelect: () => undefined }]
        : []
    }
  />
);

const VIEW_SOURCES = [
  source('web-1', 'app'),
  source('web-1', 'proxy'),
  source('web-2', 'app'),
  source('web-2', 'proxy'),
];
const FIXED_CLOCK = () => Date.UTC(2024, 0, 15, 10, 30, 0);

/** The log the strip is for: its lines come from four sources, and a chip that is off hides its source's lines. The chips and the Source column say the same words in the same hue, because the view gives the strip its own tags. */
function ViewScene() {
  const [feed] = useState(() => fixedFeed(VIEW_SOURCES, DIMENSIONS, 120, FIXED_CLOCK()));
  const [shown, setShown] = useState<ReadonlySet<string>>(
    () => new Set(VIEW_SOURCES.map((entry) => entry.id)),
  );
  const [catalog] = useState(() =>
    sourceCatalog(
      VIEW_SOURCES.map((entry): PagedPickerRow => ({
        id: entry.id,
        label: entry.label ?? entry.id,
        values: entry.labels,
        default: true,
        state: entry.state,
      })),
      50,
      DIMENSIONS,
    ),
  );
  return (
    <LogView
      label="web · all processes"
      feed={feed}
      hiddenSources={new Set(VIEW_SOURCES.map((entry) => entry.id).filter((id) => !shown.has(id)))}
      sources={
        <SourceChips
          label="Sources"
          sources={VIEW_SOURCES}
          dimensions={DIMENSIONS}
          shown={shown}
          onShownChange={(change) => {
            setShown(
              (previous) =>
                new Set([...previous, ...change.on].filter((id) => !change.off.includes(id))),
            );
          }}
          picker={
            <PagedPicker
              label="Sources"
              trigger={`${shown.size} of ${VIEW_SOURCES.length} sources`}
              selection={{ rules: [], include: [...shown], exclude: [] }}
              loadPage={catalog.loadPage}
              loadFacetValues={catalog.loadFacetValues}
              dimensions={DIMENSIONS}
              onApply={(result) => {
                setShown(new Set(catalog.ids(result.selection)));
              }}
            />
          }
        />
      }
    />
  );
}

/** In the filter row of the log it is for, after the find bar and the level filter, in the room they leave (the view here is wide enough for the chips; in a narrower one the strip is its summary). Press a chip: the lines of that source leave the log, and come back when it is pressed again. */
export const InLogView = () => (
  <div className={styles.scroller}>
    <ExampleStage boxClass={styles.view}>
      <ViewScene />
    </ExampleStage>
  </div>
);
