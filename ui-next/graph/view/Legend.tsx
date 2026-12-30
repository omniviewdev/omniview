import {
  Badge,
  Icon,
  IconButton,
  ListRows,
  menuTrigger,
  Sheet,
  StatusSummary,
  Text,
  tip,
  useMenu,
  type IconName,
  type MenuItem,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import { LEGEND } from '../words';
import styles from './Page.module.css';

// The Legend of the Graph page: one sheet for the whole page, opened from the overflow menu (⋯) at the end of the toolbar of each view. A row is the mark as the page draws it and its name (the same as its tip); a line of at most eight words follows the name only where the
// name does not explain the mark, since a line for each mark reads as a manual. The page itself says no sentence, and a tip is a name: what a mark means beyond its name is read here, once, by the person who wants it.

const glyph = (name: IconName) => <Icon name={name} size={16} />;

/** The swatch of a band of the axis or a ring of the canvas, drawn as the part draws it. */
const swatch = (kind: 'hatch' | 'ring' | 'frame' | 'dashed' | 'dotted' | 'line') => (
  <span className={styles.swatch} data-graph-swatch={kind} />
);

type Row = {
  readonly id: string;
  readonly mark: ReactNode;
  readonly words: { readonly name: string; readonly line?: string };
};
type Section = { readonly id: string; readonly title: string; readonly rows: readonly Row[] };

const { rows } = LEGEND;

const SECTIONS: readonly Section[] = [
  {
    id: 'time',
    title: LEGEND.time,
    rows: [
      { id: 'not-observed', mark: swatch('hatch'), words: rows.notObserved },
      { id: 'range', mark: '~', words: rows.range },
      { id: 'start', mark: glyph('history'), words: rows.start },
      {
        id: 'live',
        mark: <Badge icon="dot" tone="success" pulse label={rows.live.name} focusable={false} />,
        words: rows.live,
      },
    ],
  },
  {
    id: 'graph',
    title: LEGEND.graph,
    rows: [
      { id: 'removed', mark: swatch('dashed'), words: rows.removed },
      { id: 'gap-frame', mark: swatch('frame'), words: rows.gapFrame },
      { id: 'last-seen', mark: swatch('ring'), words: rows.lastSeen },
      { id: 'referenced', mark: swatch('dotted'), words: rows.referenced },
      { id: 'not-readable', mark: glyph('shield-off'), words: rows.notReadable },
      { id: 'probable-link', mark: '\u2013 \u2013 \u2013', words: rows.probableLink },
      { id: 'links-incomplete', mark: glyph('link'), words: rows.linksIncomplete },
      { id: 'no-head', mark: swatch('line'), words: rows.senseNotKnown },
      { id: 'itself', mark: <span className={styles.pill}>+3</span>, words: rows.joinedToItself },
      { id: 'partial', mark: glyph('circle-half'), words: rows.partial },
      { id: 'compared', mark: '+ \u2212 \u2260', words: rows.compared },
      { id: 'replaced', mark: glyph('repeat'), words: rows.replaced },
      { id: 'back', mark: glyph('undo'), words: rows.back },
    ],
  },
  {
    id: 'recorded',
    title: LEGEND.recorded,
    rows: [
      { id: 'not-recorded', mark: glyph('eye-off'), words: rows.notRecorded },
      { id: 'by-name', mark: glyph('lock'), words: rows.byName },
      { id: 'sensitive', mark: glyph('shield'), words: rows.sensitive },
      { id: 'at-least', mark: '12+', words: rows.atLeast },
      {
        id: 'recording',
        mark: <Badge icon="dot" tone="success" label={rows.recording.name} focusable={false} />,
        words: rows.recording,
      },
      { id: 'cant-show', mark: glyph('circle-dashed'), words: rows.cantShow },
      { id: 'no-value', mark: '\u2014', words: rows.noValue },
      {
        id: 'maybe-incomplete',
        mark: (
          <Badge
            icon="circle-dashed"
            tone="warning"
            label={rows.maybeIncomplete.name}
            focusable={false}
          />
        ),
        words: rows.maybeIncomplete,
      },
      {
        id: 'limit-reached',
        mark: (
          <StatusSummary
            label={rows.limitReached.name}
            items={[{ value: '500+', tone: 'warning' }]}
          />
        ),
        words: rows.limitReached,
      },
    ],
  },
  {
    id: 'query',
    title: LEGEND.query,
    rows: [
      {
        id: 'plan-cost',
        mark: (
          <StatusSummary label={rows.planCost.name} items={[{ value: '7/6', tone: 'warning' }]} />
        ),
        words: rows.planCost,
      },
      {
        id: 'preview-cut',
        mark: (
          <Badge
            icon="triangle-alert"
            tone="warning"
            label={rows.previewCut.name}
            focusable={false}
          />
        ),
        words: rows.previewCut,
      },
      {
        id: 'copy-failed',
        mark: <Badge icon="ban" tone="warning" label={rows.copyFailed.name} focusable={false} />,
        words: rows.copyFailed,
      },
    ],
  },
];

/** The Legend sheet: a heading and a list of rows for each part of the page, each row a mark and a name, and a short line where the name needs one. The mark is hidden from assistive technology, since the name beside it says the same. */
function LegendSheet({ onClose }: { readonly onClose: () => void }) {
  return (
    <Sheet title={LEGEND.title} size="narrow" onClose={onClose} data-graph-part="legend">
      <div className={styles.legend}>
        {SECTIONS.map((section) => (
          <div key={section.id} className={styles.section}>
            <Text as="h3" variant="title">
              {section.title}
            </Text>
            <ListRows
              label={section.title}
              rows={section.rows.map((row) => ({
                id: row.id,
                icon: (
                  <span className={styles.legendMark} aria-hidden="true">
                    {row.mark}
                  </span>
                ),
                title: row.words.name,
                detail: row.words.line,
              }))}
            />
          </div>
        ))}
      </div>
    </Sheet>
  );
}

/**
 * The overflow of a view's toolbar: the commands of that view followed by the Legend, the one place a mark is explained.
 * The menu is the window's one `MenuHost`'s, so it needs one around the page.
 */
export function PageMenu({ actions = [] }: { readonly actions?: readonly MenuItem[] }) {
  const [open, setOpen] = useState(false);
  const menu = useMenu([
    ...actions,
    {
      kind: 'action',
      id: 'legend',
      label: LEGEND.title,
      onSelect: () => {
        setOpen(true);
      },
    },
  ]);
  return (
    <>
      <IconButton
        icon="ellipsis"
        label={LEGEND.more}
        variant="ghost"
        {...tip(LEGEND.more)}
        {...menuTrigger(menu)}
      />
      {open ? (
        <LegendSheet
          onClose={() => {
            setOpen(false);
          }}
        />
      ) : null}
    </>
  );
}
