import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { flushSync } from 'react-dom';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { focusEntry, requestFocus, tryFocus } from '../../shared/entry';
import { watchSizes } from '../../shared/useMeasure';
import { Count } from '../Count';
import type { FacetVisual } from '../FacetLabel';
import { Icon, type IconName } from '../Icon';
import { menuTrigger, useMenu } from '../Menu';
import { PluginIcon } from '../PluginIcon';
import type { StatusIndicator } from '../Status/roles';
import { folded, leastWidth, wholeWidth } from './folded';
import { PanelStop } from './panelStop';
import styles from './Tabs.module.css';

export type TabsItem = {
  readonly id: string;
  readonly label: string;
  /** A glyph before the label. */
  readonly icon?: IconName | undefined;
  /** Whose the tab is, where it is another's than the page's: that owner's mark before the label, in a box of 16 px from the start, so that an image that arrives moves nothing. Decoration: `note` says the name. */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /** A number after the label, in the count box of the kit: how many things the section holds. Zero is a value. */
  readonly count?: number | undefined;
  /** What the name of the tab does not say of it (whose it is): its tip, and its description for assistive technology. */
  readonly note?: string | undefined;
};

/**
 * How the strip is drawn. `plain` (the default) is the detail page's row of free faces. `segmented` closes the faces in one well of the
 * control height, as tall as a button beside it, with a thumb that slides to the selected face: the strip reads as one control.
 */
export type TabsVariant = 'plain' | 'segmented';

/** How the strip stands in its room: its width with every tab, the least it can have, and the places of the tabs that are folded, as one string, so that an equal reading is no change. */
type Fit = { readonly whole: number; readonly least: number; readonly out: string };
const WHOLE: Fit = { whole: 0, least: 0, out: '' };

/** The gap between the faces of the plain strip, in px (`gap` in the stylesheet). */
const GAP = 4;

export type TabsProps = {
  /** Names the strip: what the tabs are sections of ("Item sections"). */
  readonly label: string;
  readonly tabs: readonly TabsItem[];
  /** The id of the selected tab. */
  readonly selected: string;
  readonly onSelect: (id: string) => void;
  /** The base id the parts' ids derive from: the strip's tab is `<id>-tab-<tab id>`, the one panel it switches is `<id>-panel`. */
  readonly id: string;
  readonly variant?: TabsVariant | undefined;
} & DataAttributes;

/** Where the thumb sits: the selected face's offset from the strip's padding edge and its width, in pixels. */
type Thumb = { readonly x: number; readonly w: number };

const tabId = (base: string, id: string) => `${base}-tab-${id}`;
const panelId = (base: string) => `${base}-panel`;

function enterPanel(panel: Element): boolean {
  if (focusEntry(panel)) {
    return true;
  }

  // Only an explicit activation enters a writable editor. Merely mounting the
  // panel (including arrow navigation) must not start editing.
  return tryFocus(panel, '[data-ov-editor-input][tabindex="-1"]');
}

/**
 * The in-page tabs of a detail page (design 14 P4): a strip of buttons that switches the sections of one object, as ONE tab stop
 * (the selected tab; the others are reached with the arrows). Left and Right move to the neighbour and wrap, Home and End go to the
 * ends, and a tab that gets the focus this way is selected (automatic activation). Enter enters the selected panel's primary control when it has one. The strip
 * does not wrap or scroll: tabs that do not fit are in a menu after it, which says how many they are; the selected one is always in the strip. Pair it with a `TabPanel` of the same `id`. With no tabs it draws
 * nothing. The segmented variant draws its selection as one thumb under the faces, placed from the selected face's layout and moved
 * with the motion tokens; before there is a layout (the first paint, an engine with none) the selected face paints itself. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 * @category Navigation
 * @icon folder
 */
export function Tabs({
  label,
  tabs,
  selected,
  onSelect,
  id,
  variant = 'plain',
  ...attributes
}: TabsProps): ReactElement | null {
  const strip = useRef<HTMLDivElement>(null);
  // A click requests entry after the controlled selection commits. Arrows only
  // browse: taking focus from the strip would break consecutive arrow presses.
  const pending = useRef<HTMLButtonElement | null>(null);
  const cancelEntry = useRef<(() => void) | undefined>(undefined);
  const activate = useCallback(
    (face: HTMLElement) => {
      const panel = face.ownerDocument.getElementById(panelId(id));
      cancelEntry.current?.();
      cancelEntry.current = panel ? requestFocus(panel, enterPanel) : undefined;
      return panel !== null && cancelEntry.current === undefined;
    },
    [id],
  );
  useLayoutEffect(() => {
    const face = pending.current;
    pending.current = null;
    if (face?.id === tabId(id, selected) && face.ownerDocument.activeElement === face) {
      activate(face);
    }

    return () => {
      cancelEntry.current?.();
    };
  }, [activate, id, selected]);
  // The arrows went to a tab that is folded: it takes the focus once it is in the strip.
  const browsed = useRef<string | null>(null);
  useLayoutEffect(() => {
    if (browsed.current === selected) {
      const face = strip.current?.ownerDocument.getElementById(tabId(id, selected));
      if (face?.hasAttribute('data-ov-folded') === false) {
        browsed.current = null;
        face.focus({ preventScroll: true });
      }
    }
  });
  const [thumb, setThumb] = useState<Thumb | undefined>(undefined);
  const segmented = variant === 'segmented';
  // A selected id that names no tab leaves the strip without a stop; the first tab is it then.
  const stopIndex = Math.max(
    0,
    tabs.findIndex((tab) => tab.id === selected),
  );
  const box = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState<Fit>(WHOLE);
  // The faces are read, folded or not: one that is folded stays drawn out of the flow, so that its width is known. The box is as wide as all of them where there is room, whatever is folded, so what folds cannot change what is read.
  useLayoutEffect(() => {
    const element = box.current;
    if (element === null) {
      return undefined;
    }

    const faces = [...element.querySelectorAll<HTMLElement>('[role="tab"]')];
    const gap = segmented ? 0 : GAP;
    const read = () => {
      const widths = faces.map((face) => Math.ceil(face.getBoundingClientRect().width));
      const room = Math.floor(element.getBoundingClientRect().width);
      // Out of sight, or in an engine with no layout, nothing is known and nothing changes.
      if (room <= 0 || widths.some((width) => width <= 0)) {
        return;
      }

      const next = {
        whole: wholeWidth(widths, gap),
        least: leastWidth(widths, gap, stopIndex),
        out: folded(widths, gap, stopIndex, room).join(),
      };
      setFit((now) =>
        now.whole === next.whole && now.least === next.least && now.out === next.out ? now : next,
      );
    };

    read();
    // Drawn before the frame that has the new width is painted.
    return watchSizes([element, ...faces], () => {
      flushSync(read);
    });
    // `whole` is the box's own width, which the next reading needs.
  }, [stopIndex, tabs.length, segmented, fit.whole]);
  const out = new Set(fit.out === '' ? [] : fit.out.split(',').map(Number));
  const rest = tabs.filter((_, index) => out.has(index));
  const latest = useRef(onSelect);
  useLayoutEffect(() => {
    latest.current = onSelect;
  });
  const menu = useMenu(
    () =>
      rest.map((tab) => ({
        kind: 'action' as const,
        id: tab.id,
        label: tab.label,
        icon: tab.icon,
        mark: tab.mark,
        count: tab.count,
        tip: tab.note,
        onSelect: () => {
          latest.current(tab.id);
        },
      })),
    JSON.stringify(rest.map(({ id: key, label: name }) => [key, name])),
  );

  // The thumb follows the selected face: placed before the paint when the selection changes, and again when any face or the strip
  // changes size (a font arrives, a count grows, the text size changes). The faces are observed, not only the strip: a face before
  // the selected one that grows moves it while the strip, clamped to its box, may keep its size.
  useLayoutEffect(() => {
    const element = strip.current;
    if (!segmented || element === null) {
      return undefined;
    }

    const faces = element.querySelectorAll<HTMLElement>('[role="tab"]');
    const place = () => {
      const face = faces[stopIndex];
      const w = face?.offsetWidth ?? 0;
      const x = face?.offsetLeft ?? 0;
      // A face with no width has no layout yet: no thumb, so the selected face paints itself.
      setThumb((previous) =>
        w <= 0 ? undefined : previous?.x === x && previous.w === w ? previous : { x, w },
      );
    };

    place();
    return watchSizes([element, ...faces], () => {
      flushSync(place);
    });
  }, [segmented, stopIndex, tabs.length, fit.out]);

  const first = tabs[0];
  if (first === undefined) {
    return null;
  }

  const stop = tabs[stopIndex]?.id ?? first.id;
  const drawn = segmented ? thumb : undefined;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // A key that something else took, a composition, and a chord are not the strip's.
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return;
    }

    const { key } = event;
    if (
      key === 'Enter' &&
      event.target instanceof HTMLElement &&
      event.target.id === tabId(id, selected)
    ) {
      if (activate(event.target)) {
        event.preventDefault();
      }

      return;
    }

    if (key !== 'ArrowLeft' && key !== 'ArrowRight' && key !== 'Home' && key !== 'End') {
      return;
    }

    const faces = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')];
    const at = faces.indexOf(event.target as HTMLElement);
    if (at < 0) {
      return;
    }

    event.preventDefault();
    const last = faces.length - 1;
    const to =
      key === 'Home'
        ? 0
        : key === 'End'
          ? last
          : key === 'ArrowLeft'
            ? (at + last) % faces.length
            : (at + 1) % faces.length;
    const face = faces[to];
    const tab = tabs[to];
    if (face === undefined || tab === undefined || to === at) {
      return;
    }

    browsed.current = null;
    if (face.hasAttribute('data-ov-folded')) {
      browsed.current = tab.id;
    } else {
      face.focus({ preventScroll: true });
    }

    if (tab.id !== selected) {
      onSelect(tab.id);
    }
  };

  return (
    <div
      {...dataAttributes(attributes)}
      ref={box}
      className={styles.box}
      data-ov-part="tabs-box"
      style={{
        '--_whole': fit.whole === 0 ? undefined : `${String(fit.whole)}px`,
        '--_least': fit.whole === 0 ? undefined : `${String(fit.least)}px`,
      }}
    >
      <div
        ref={strip}
        className={styles.root}
        role="tablist"
        aria-label={label}
        data-ov-part="tabs"
        data-ov-variant={segmented ? 'segmented' : undefined}
        data-ov-thumb={drawn === undefined ? undefined : 'true'}
        onKeyDown={onKeyDown}
      >
        {drawn === undefined ? null : (
          <span
            className={styles.thumb}
            aria-hidden="true"
            data-ov-part="tab-thumb"
            style={{ '--_thumb-x': `${drawn.x}px`, '--_thumb-w': `${drawn.w}px` }}
          />
        )}
        {tabs.map((tab, index) => {
          const isSelected = tab.id === selected;
          return (
            <button
              key={tab.id}
              type="button"
              role="tab"
              id={tabId(id, tab.id)}
              className={styles.tab}
              aria-selected={isSelected}
              aria-controls={isSelected ? panelId(id) : undefined}
              tabIndex={tab.id === stop ? 0 : -1}
              data-ov-part="tab"
              data-ov-folded={out.has(index) ? '' : undefined}
              data-ov-selected={isSelected ? 'true' : undefined}
              aria-description={tab.note}
              data-ov-tip={tab.note}
              onClick={(event) => {
                const face = event.currentTarget;
                face.focus({ preventScroll: true });
                if (!isSelected) {
                  pending.current = face;
                  onSelect(tab.id);
                } else {
                  activate(face);
                }
              }}
            >
              {tab.mark === undefined ? null : (
                <PluginIcon
                  src={tab.mark.image}
                  fallback={tab.mark.icon}
                  brand={tab.mark.brand}
                  tone={tab.mark.tone}
                  size={16}
                />
              )}
              {tab.icon === undefined ? null : <Icon name={tab.icon} />}
              {tab.label}
              {tab.count === undefined ? null : (
                <>
                  {' '}
                  <Count value={tab.count} />
                </>
              )}
            </button>
          );
        })}
      </div>
      {rest.length === 0 ? null : (
        <button
          {...menuTrigger(menu)}
          type="button"
          tabIndex={0}
          className={`${styles.tab} ${styles.more}`}
          aria-label={`${String(rest.length)} more: ${rest.map((tab) => tab.label).join(', ')}`}
          aria-haspopup="menu"
          data-ov-tabs-more=""
        >
          {`+${String(rest.length)}`}
          <Icon name="chevron-down" size={12} />
        </button>
      )}
    </div>
  );
}

export type TabPanelProps = {
  /** The same `id` the strip has: the panel is `<id>-panel`. */
  readonly id: string;
  /** The id of the selected tab: the panel is labelled by it. */
  readonly selected: string;
  /** No strip is drawn over this panel, as the page has nothing to choose between: it is then no tab's panel. It stays the same element where a strip comes. */
  readonly alone?: boolean | undefined;
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * The one panel a strip switches: a tabpanel named by the selected tab. The caller draws the selected section inside it. The panel is a tab stop of its own, after the strip's one: a panel
 * whose first content is not a control (text, a status line, a skeleton) could not be reached from the keyboard otherwise, and the tabs pattern asks for the stop in that case (WAI-ARIA
 * Authoring Practices, Tabs). A panel that starts with a control has one stop more than it needs, and that is the pattern's own example. Only a part that is all of the panel and scrolls in
 * its place, such as a `DocumentLayout`, takes the stop: the panel's own would scroll nothing.
 */
export function TabPanel({ id, selected, alone, children, ...rest }: TabPanelProps): ReactElement {
  const [takers, setTakers] = useState(0);
  const take = useCallback(() => {
    setTakers((count) => count + 1);
    return () => {
      setTakers((count) => count - 1);
    };
  }, []);
  return (
    <div
      {...dataAttributes(rest)}
      id={panelId(id)}
      className={styles.panel}
      role={alone === true ? undefined : 'tabpanel'}
      aria-labelledby={alone === true ? undefined : tabId(id, selected)}
      // Not a stop, and yet it keeps the focus that it has when the part arrives.
      tabIndex={alone === true ? undefined : takers > 0 ? -1 : 0}
      data-ov-scroll-region=""
      data-ov-part="tab-panel"
    >
      <PanelStop value={take}>{children}</PanelStop>
    </div>
  );
}
