import { Badge, Guide, GuideHeading, GuideNote, GuideRow, Icon, type IconName } from '@omniviewdev/kit';
import { GUIDE } from '../words';
import styles from './Page.module.css';

// The one details popover of the Graph page: the `i` at the end of the toolbar of a view. It holds what the page does not carry on its surfaces: what each glyph and hatch means, what a limit is, what is not known and why. A surface says no sentence of these.

const glyph = (name: IconName) => <Icon name={name} size={16} />;
const badge = (name: IconName, label: string, count?: number) => <Badge icon={name} label={label} count={count} atLeast={count !== undefined} focusable={false} />;

/** The swatch of a band of the axis or a ring of the canvas, drawn as the part draws it. */
const swatch = (kind: 'hatch' | 'ring' | 'frame' | 'dashed' | 'dotted') => <span className={styles.swatch} data-graph-swatch={kind} />;

export function ExploreGuide() {
  const { rows, notes } = GUIDE;
  return (
    <Guide label={GUIDE.label}>
      <GuideHeading>{GUIDE.time}</GuideHeading>
      <GuideRow mark={swatch('hatch')}>{rows.notObserved}</GuideRow>
      <GuideRow mark={<span aria-hidden="true">~</span>}>{rows.range}</GuideRow>
      <GuideRow mark={glyph('history')}>{rows.start}</GuideRow>
      <GuideRow mark={<Badge icon="dot" tone="success" pulse label="Live" focusable={false} />}>{rows.live}</GuideRow>
      <GuideRow mark={glyph('clock')}>{rows.old}</GuideRow>
      <GuideHeading>{GUIDE.graph}</GuideHeading>
      <GuideRow mark={swatch('dashed')}>{rows.removed}</GuideRow>
      <GuideRow mark={swatch('frame')}>{rows.gapFrame}</GuideRow>
      <GuideRow mark={swatch('ring')}>{rows.lastSeen}</GuideRow>
      <GuideRow mark={swatch('dotted')}>{rows.referred}</GuideRow>
      <GuideRow mark={badge('status-warning', 'Cut', 250)}>{rows.cut}</GuideRow>
      <GuideRow mark={glyph('circle-half')}>{rows.partial}</GuideRow>
      <GuideRow mark={<span aria-hidden="true">+ − ≠</span>}>{rows.marks}</GuideRow>
      <GuideHeading>{GUIDE.recorded}</GuideHeading>
      <GuideRow mark={glyph('lock')}>{rows.byName}</GuideRow>
      <GuideRow mark={glyph('shield')}>{rows.sensitive}</GuideRow>
      <GuideRow mark={glyph('eye-off')}>{rows.notRecorded}</GuideRow>
      <GuideRow mark={glyph('dot')}>{rows.recording}</GuideRow>
      <GuideNote>{notes.finder}</GuideNote>
      <GuideNote>{notes.compare}</GuideNote>
      <GuideNote>{notes.memory}</GuideNote>
    </Guide>
  );
}

/** The Guide of the History view: what its hatch, its tilde and its glyphs mean, and what a version does not hold. */
export function HistoryGuide() {
  const { rows, notes } = GUIDE;
  return (
    <Guide label={GUIDE.label}>
      <GuideHeading>{GUIDE.time}</GuideHeading>
      <GuideRow mark={swatch('hatch')}>{rows.notObserved}</GuideRow>
      <GuideRow mark={<span aria-hidden="true">~</span>}>{rows.range}</GuideRow>
      <GuideRow mark={glyph('history')}>{rows.startList}</GuideRow>
      <GuideHeading>{GUIDE.versions}</GuideHeading>
      <GuideRow mark={<span aria-hidden="true">+</span>}>{rows.replaced}</GuideRow>
      <GuideRow mark={<span aria-hidden="true">+</span>}>{rows.returned}</GuideRow>
      <GuideRow mark={glyph('eye-off')}>{rows.noVersions}</GuideRow>
      <GuideHeading>{GUIDE.recorded}</GuideHeading>
      <GuideRow mark={glyph('lock')}>{rows.byName}</GuideRow>
      <GuideRow mark={glyph('shield')}>{rows.sensitive}</GuideRow>
      <GuideNote>{notes.relationships}</GuideNote>
    </Guide>
  );
}

/** The Guide of the Advanced view: what the marks under an answer and the glyphs in its cells mean, and what a statement can do. */
export function AdvancedGuide() {
  const { rows, notes } = GUIDE;
  return (
    <Guide label={GUIDE.label}>
      <GuideHeading>{GUIDE.statement}</GuideHeading>
      <GuideRow mark={glyph('circle-check')}>{rows.complete}</GuideRow>
      <GuideRow mark={<Badge count={250} atLeast tone="warning" label="Cut" focusable={false} />}>{rows.cut}</GuideRow>
      <GuideRow mark={glyph('circle-half')}>{rows.partial}</GuideRow>
      <GuideRow mark={<Badge icon="sliders-horizontal" count={25} label="Limit" focusable={false} />}>{rows.limit}</GuideRow>
      <GuideRow mark={glyph('clock')}>{rows.outOfDate}</GuideRow>
      <GuideRow mark={glyph('clock')}>{rows.timeNotApplied}</GuideRow>
      <GuideHeading>{GUIDE.cells}</GuideHeading>
      <GuideRow mark={glyph('lock')}>{rows.byName}</GuideRow>
      <GuideRow mark={glyph('circle-dashed')}>{rows.unknownValue}</GuideRow>
      <GuideRow mark={<span aria-hidden="true">—</span>}>{rows.dash}</GuideRow>
      <GuideNote>{notes.statement}</GuideNote>
      <GuideNote>{notes.counts}</GuideNote>
    </Guide>
  );
}
