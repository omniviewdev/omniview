import { MissingValue, Popover, menuTrigger, tip } from '@omniviewdev/kit';
import { memo, useCallback, useSyncExternalStore, type ReactNode } from 'react';
import { PlacementBoundary } from '../../page/PlacementBoundary';
import type { BarKind } from './kinds';
import type { ChromeBar, ChromeEntry, ChromeFace } from './types';

/** What a failed item says in its tip: the host's own sentence. The cause is in the Problems tool. */
export const UNAVAILABLE = 'Information unavailable.';

/** What an item says of its state, for assistive technology and its tooltip: the value it shows, what it says of it and how many (none for 0). The words are the plugin's own. */
export const describe = (face: ChromeFace | undefined): string =>
  [
    face?.text,
    face?.tip,
    face?.count === undefined || face.count === 0 ? undefined : String(face.count),
  ]
    .filter((part) => part !== undefined && part !== '')
    .join(', ');

/** What the popover of an item holds: what a host item draws, else the item's own tip. Nothing when it has neither, and then the item is a mark, never a button that opens nothing. */
export function popoverContent(entry: ChromeEntry): ReactNode {
  return (
    entry.content ??
    (entry.face?.tip === undefined ? undefined : <span data-ov-prose="data">{entry.face.tip}</span>)
  );
}

/** What makes an item the trigger of the bar's menu (Hide, Customize layout) for a right click and for the menu key: the item is the control that has the focus, so the menu comes back to it. */
const triggerOf = (menu: string, entry: ChromeEntry) => ({
  ...menuTrigger(menu, entry.id, 'context'),
  'data-ov-menu-label': `${entry.label} actions`,
});

/** An item that failed keeps its place and shows the kit's dash with the host's sentence as its tip. It is a mark: nothing to press. */
function Failed({
  entry,
  menu,
  kind,
}: {
  readonly entry: ChromeEntry;
  readonly menu: string;
  readonly kind: BarKind;
}) {
  return (
    <span
      role="img"
      aria-label={`${entry.label}, ${UNAVAILABLE}`}
      className={kind.item}
      data-roving-item=""
      data-failed=""
      {...tip(UNAVAILABLE)}
      {...triggerOf(menu, entry)}
    >
      <MissingValue name={entry.label} reason={UNAVAILABLE} />
    </span>
  );
}

/**
 * What one item is, by what a press on it does: a popover that draws its tip (or what the host says) for an item that has something to show; a button for an item that acts; and, for an item that only shows a value, a mark that is
 * still a stop of the toolbar, named by its label and its value, so that the keyboard reaches what the eye reads. The plugin's words (the text, the tip) are data: the page's rule about prose does not count them. What the item looks like
 * is the bar's (`kind`): the status bar draws a glyph and a caption in a 24 px target, the top row a glyph with a badge in a 30 px square.
 */
function Item({
  entry,
  bar,
  menu,
  kind,
}: {
  readonly entry: ChromeEntry;
  readonly bar: ChromeBar;
  readonly menu: string;
  readonly kind: BarKind;
}) {
  const { face } = entry;
  if (entry.failed || face === undefined) {
    return <Failed entry={entry} menu={menu} kind={kind} />;
  }

  const description = describe(face);
  const tooltip = description === '' ? entry.label : `${entry.label}, ${description}`;
  // Busy is the item's own value or its command running: the mark is the same.
  const busy = entry.busy === true || face.busy === true;
  const content = entry.press === 'popover' ? popoverContent(entry) : undefined;
  const { Face } = kind;
  if (content !== undefined) {
    return (
      <Popover
        label={entry.label}
        description={description === '' ? undefined : description}
        align="end"
        width={entry.width ?? 'narrow'}
        iconOnly={kind.iconOnly}
        busy={busy}
        face={<Face face={face} />}
        data-tone={face.tone}
        data-ov-prose="data"
        {...(description === '' ? tip(entry.label) : {})}
        {...triggerOf(menu, entry)}
      >
        {content}
      </Popover>
    );
  }

  if (entry.press === 'press') {
    return (
      <button
        type="button"
        className={kind.item}
        aria-label={tooltip}
        aria-busy={busy ? 'true' : undefined}
        data-tone={face.tone}
        data-busy={busy ? 'true' : undefined}
        data-ov-prose="data"
        {...tip(tooltip)}
        {...triggerOf(menu, entry)}
        onClick={() => {
          bar.activate(entry.id);
        }}
      >
        <Face face={face} />
      </button>
    );
  }

  return (
    <span
      role="img"
      aria-label={tooltip}
      className={kind.item}
      data-roving-item=""
      data-tone={face.tone}
      data-busy={busy ? 'true' : undefined}
      data-ov-prose="data"
      {...tip(tooltip)}
      {...triggerOf(menu, entry)}
    >
      <Face face={face} />
    </span>
  );
}

type BarItemProps = {
  readonly bar: ChromeBar;
  readonly kind: BarKind;
  readonly id: string;
  /** The id of the bar's menu, which an item is the trigger of. */
  readonly menu: string;
  /** Tells the bar where this item's box is, so that it can measure it: called with the element when it is attached and with `null` when it goes. */
  readonly measure: (key: string, element: HTMLElement | null) => void;
};

/**
 * One item of a bar. It reads its own entry from the bar, so a change to another item, to the path or to the panel's toggle draws nothing here, and a change to this one draws this one alone. A fault in what it draws takes this item and not the bar
 * (`PlacementBoundary`): the item then shows its failure look and the fault is recorded under its contributor's name.
 */
export const BarItem = memo(function BarItem({ bar, kind, id, menu, measure }: BarItemProps) {
  const entry = useSyncExternalStore(bar.subscribe, () => bar.entry(id));
  const attach = useCallback(
    (element: HTMLElement | null) => {
      measure(id, element);
    },
    [measure, id],
  );
  if (entry === undefined) {
    return null;
  }

  return (
    <span ref={attach} className={kind.slot} data-shell-part="barItem" data-bar-item={id}>
      <PlacementBoundary
        placement={kind.placement}
        resetKey={entry}
        onError={(error) => {
          bar.failed(id, error);
        }}
        fallback={() => <Failed entry={entry} menu={menu} kind={kind} />}
      >
        <Item entry={entry} bar={bar} menu={menu} kind={kind} />
      </PlacementBoundary>
    </span>
  );
});
