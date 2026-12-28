import { Button, Divider, GroupHeader } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './GroupHeader.examples.module.css';

const Row = ({
  label,
  last = false,
  inset = 0,
}: {
  readonly label: string;
  readonly last?: boolean;
  readonly inset?: 0 | 1 | 2;
}) => (
  <>
    <div className={styles.row}>{label}</div>
    {last ? null : <Divider bleed="end" inset={inset} />}
  </>
);

/** A group that does not fold: the title and the line to the edge of the pane, then its rows. */
export const Plain = () => (
  <div className={styles.pane}>
    <GroupHeader title="Theme">
      <Row label="Color theme" />
      <Row label="Dark theme" last />
    </GroupHeader>
  </div>
);

/** A group that folds, open: the chevron points down and the rows follow. */
export const CollapsibleOpen = () => (
  <div className={styles.pane}>
    <GroupHeader title="Window Material" collapsible defaultOpen>
      <Row label="Window material" />
      <Row label="Glass style" last />
    </GroupHeader>
  </div>
);

/** A group that folds, folded: the chevron points right, the body is not mounted, and the count says how many rows changed. */
export const CollapsibleFolded = () => (
  <div className={styles.pane}>
    <GroupHeader title="Export Endpoints" collapsible count={2}>
      <Row label="Traces endpoint" last />
    </GroupHeader>
  </div>
);

/** A control after the title, before the line. */
export const WithAside = () => (
  <div className={styles.pane}>
    <GroupHeader
      title="Layout and Text"
      aside={
        <Button variant="ghost" size="compact" onClick={() => undefined}>
          Restore defaults
        </Button>
      }
    >
      <Row label="Density" />
      <Row label="Text size" last />
    </GroupHeader>
  </div>
);

/** A nested group sits in its parent's body: its chevron is under the parent's title, its rows one step further in. */
export const Nested = () => (
  <div className={styles.pane}>
    <GroupHeader title="Window Material" collapsible defaultOpen>
      <Row label="Window material" />
      <GroupHeader title="Opacity" level={4} collapsible defaultOpen>
        <Row label="Window chrome" />
        <Row label="Content" last />
      </GroupHeader>
    </GroupHeader>
  </div>
);

/** The caller owns the state: `open` and `onOpenChange`, here kept in a hook. */
export const Controlled = () => {
  const [open, setOpen] = useState(true);
  return (
    <div className={styles.pane}>
      <GroupHeader title="Profiling" collapsible open={open} onOpenChange={setOpen}>
        <Row label="Host profiling" last />
      </GroupHeader>
    </div>
  );
};
