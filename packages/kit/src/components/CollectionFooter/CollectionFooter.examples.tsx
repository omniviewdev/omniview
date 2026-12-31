import { CollectionFooter, type CollectionFooterAction } from '@omniviewdev/kit';
import styles from './CollectionFooter.examples.module.css';

// The footer sits at the bottom of a pane, so each example is the lane alone, at the width of the page it would close.

/** Everything shown, nothing selected: the count and nothing else. A healthy collection has nothing more to say (design 13 FT1). */
export const Default = () => (
  <CollectionFooter shown={89} total={{ kind: 'exact', value: 89 }} noun="item" plural="items" />
);

/** A search or a filter hides some: "12 of 89 items". Zero is a count: "0 of 24 items" is what a search that matched nothing reads. */
export const Filtered = () => (
  <CollectionFooter shown={12} total={{ kind: 'exact', value: 89 }} noun="item" plural="items" />
);

/** The set is still arriving (decision A10): how many are in hand, and no total that could be wrong. */
export const Loaded = () => (
  <CollectionFooter shown={89} total={{ kind: 'unknown' }} noun="item" plural="items" />
);

/** While the set loads, a search shows how many of the loaded items match. */
export const LoadedAndFiltered = () => (
  <CollectionFooter shown={50} total={{ kind: 'unknown', loaded: 89 }} noun="item" plural="items" />
);

/** A source that can only estimate its size says so. */
export const Estimated = () => (
  <CollectionFooter
    shown={120}
    total={{ kind: 'estimate', value: 120 }}
    noun="item"
    plural="items"
  />
);

const COPY: CollectionFooterAction = {
  id: 'copy',
  label: 'Copy names',
  icon: 'copy',
  onSelect: () => undefined,
};
const DELETE: CollectionFooterAction = {
  id: 'delete',
  label: 'Delete selected',
  icon: 'trash',
  tone: 'danger',
  onSelect: () => undefined,
};

/** The selection follows the count in the same cluster, 12 px apart, in the default text colour where the count is muted, and "Clear selection" follows it, quieter. Nothing else is drawn for a selection that has no commands. */
export const Selected = () => (
  <div className={styles.frame}>
    <CollectionFooter
      shown={89}
      total={{ kind: 'exact', value: 89 }}
      noun="item"
      plural="items"
      selection={{ count: 3, onClear: () => undefined }}
    />
  </div>
);

/**
 * The selection has commands: row-size buttons at the end of the lane, so the 33 px lane stays as tall as it is without a selection. With nothing selected the
 * same lane is the count alone, and the table above it keeps its height. When the lane cannot hold them beside the count and Clear selection they are one "Actions" menu (this example, in a narrow frame, shows it).
 */
export const SelectedWithActions = () => (
  <div className={styles.frame}>
    <CollectionFooter
      shown={535}
      total={{ kind: 'exact', value: 535 }}
      noun="item"
      plural="items"
      selection={{ count: 4, onClear: () => undefined, actions: [COPY, DELETE] }}
    />
  </div>
);

/** Four commands: the lane holds them as buttons only as far as they fit, however wide it is, and then they are one "Actions" menu. At about 700 px these four are already a menu. */
export const SelectedWithManyActions = () => (
  <div className={styles.frame}>
    <CollectionFooter
      shown={535}
      total={{ kind: 'exact', value: 535 }}
      noun="item"
      plural="items"
      selection={{
        count: 4,
        onClear: () => undefined,
        actions: [
          COPY,
          { id: 'inspect', label: 'Inspect selected', icon: 'eye', onSelect: () => undefined },
          { id: 'restart', label: 'Restart selected', icon: 'undo', onSelect: () => undefined },
          DELETE,
        ],
      }}
    />
  </div>
);

/** The commands share the trailing cluster with the notes: the width note, the state of the data, then the commands at the very end. While rows are selected the width note gives way to the state of the data, which says why a command is unavailable. A note that does not fit is cut with an ellipsis and keeps its tip. */
export const SelectedWithActionsAndStatus = () => (
  <div className={styles.frame}>
    <CollectionFooter
      shown={535}
      total={{ kind: 'exact', value: 535 }}
      noun="item"
      plural="items"
      hiddenColumns={{ names: ['Node', 'Address'] }}
      status={{ text: 'Some selected rows are hidden, changed, or unavailable.' }}
      selection={{
        count: 4,
        onClear: () => undefined,
        actions: [{ ...DELETE, disabledReason: 'Select rows again to delete them.' }],
      }}
    />
  </div>
);

/** The collection has no count to report yet, but a selection is held: the lane carries the selection alone. */
export const SelectedWithoutCount = () => (
  <div className={styles.frame}>
    <CollectionFooter
      shown={0}
      total={{ kind: 'unknown' }}
      noun="item"
      plural="items"
      withoutCount
      selection={{ count: 2, onClear: () => undefined, actions: [COPY] }}
    />
  </div>
);

/** The width dropped two columns the person did not choose: one muted note, and its tip names them. */
export const HiddenColumns = () => (
  <CollectionFooter
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    hiddenColumns={{ names: ['Node', 'Address'] }}
  />
);

/** The data is being read again: one muted item at the end of the lane. It is not announced here: the page's operation slot says it once. */
export const Refreshing = () => (
  <CollectionFooter
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    status={{ text: 'Refreshing…', busy: true }}
  />
);

/** The read is done: the same item says so, for a while, and then the caller takes it away. */
export const Updated = () => (
  <CollectionFooter
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    status={{ text: 'Updated just now' }}
  />
);

/** The two ambient items share the trailing cluster, 12 px apart: the note about the width first, the state of the data last. */
export const StatusWithHiddenColumns = () => (
  <CollectionFooter
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    hiddenColumns={{ names: ['Node', 'Address'] }}
    status={{ text: 'Refreshing…', busy: true }}
  />
);

/** One of the places that the items are from gives none: the count says whose they are, and beside it stands who is missing and the press that ends it. */
export const CoverageOneMissing = () => (
  <CollectionFooter
    shown={52}
    total={{ kind: 'exact', value: 52 }}
    noun="item from north"
    plural="items from north"
    coverage={{
      text: 'south gives no rows: not connected',
      mark: 'attention',
      action: { label: 'Connect', onSelect: () => undefined },
    }}
  />
);

/** A state that needs nothing of the person has no button, and the lane is as high as with one. */
export const CoverageReading = () => (
  <CollectionFooter
    shown={52}
    total={{ kind: 'exact', value: 52 }}
    noun="item from north"
    plural="items from north"
    coverage={{ text: 'Reading south: 12,000 of 40,000', mark: 'progress' }}
    status={{ text: '47 items from west', action: { label: 'Show', onSelect: () => undefined } }}
  />
);
