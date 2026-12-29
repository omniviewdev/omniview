import { Button, IconButton, tip } from '@omniviewdev/kit';
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useChordRoute } from '../../../shell/chords/router';
import type { ExtensionAuthority } from './extensionAuthority';
import { badgeWidth, placeBadges, type Box } from './slotBadges';
import { labelsOf, type SlotFacts, type SlotLabel } from './slotLabels';
import { useMarkers } from './slotMarkers';
import type { SlotSwitch } from '../../../shell/slotSwitch';
import styles from './SlotOverlay.module.css';

// The slot overlay (EX5b): a layer over the live window that numbers every place where a plugin may extend it, and a legend that says what each number is. Each place is outlined, with one small numbered badge at the corner of its outline that never covers more than itself, stays inside
// the window and inside its own pane and overlaps no other; the legend says, by number, `<owner>/<point>`, what kind of place it is and who fills it or that nobody does. Hovering or focusing a row of the legend lights its outline and hovering a badge lights its row. The legend is a small
// pill at first (`Extension slots · 5`), opens into a list that scrolls, can be moved to another corner, and is hidden (collapsed) apart from turning the overlay off. It is a fixed layer that holds nothing in the page's flow, so turning it on moves nothing; it is mounted only while the
// overlay is on, and a window with it off does nothing for it but hold one subscription of a component that draws nothing.

type Dock = 'bottom-start' | 'bottom-end' | 'top-end' | 'top-start';
const DOCKS: readonly Dock[] = ['bottom-start', 'bottom-end', 'top-end', 'top-start'];
/** What the legend takes of the window, for the badges to keep out of: the same numbers as its CSS. The open list is at most this share of the window's height. */
const MARGIN = 12;
const STATUS_BAR = 32;
const TAB_STRIP = 48;
const PILL = { width: 232, height: 32 };
const PANEL = { width: 380, share: 0.45 };

function legendBox(dock: Dock, open: boolean): Box {
  const width = open ? Math.min(PANEL.width, globalThis.innerWidth - 2 * MARGIN) : PILL.width;
  const height = open ? Math.round(globalThis.innerHeight * PANEL.share) : PILL.height;
  return {
    x: dock.endsWith('start') ? MARGIN : globalThis.innerWidth - MARGIN - width,
    y: dock.startsWith('bottom')
      ? globalThis.innerHeight - STATUS_BAR - MARGIN - height
      : TAB_STRIP + MARGIN,
    width,
    height,
  };
}

/** What the authority says now: the live slots by point and the catalogue, built when asked for. */
const readFacts = (authority: ExtensionAuthority): Pick<SlotFacts, 'live' | 'catalogue'> => ({
  live: new Map(authority.slots().map((slot) => [slot.point, slot])),
  catalogue: authority.catalogue(),
});

/**
 * The facts, read when the layer is mounted and again each time the authority tells those who watch the live slots. Every change of the sources, of the switches and of a page's placement does (the authority's refresh ends in it), and nothing else changes what the legend says, so
 * this is the one subscription the overlay holds, and only while it is on. The tests pin what it says after each of those changes.
 */
function useFacts(
  authority: ExtensionAuthority,
  { name, connection }: Pick<SlotFacts, 'name' | 'connection'>,
): SlotFacts {
  const [told, setTold] = useState(() => readFacts(authority));
  useEffect(() => {
    const refresh = (): void => {
      setTold(readFacts(authority));
    };

    refresh();
    return authority.subscribeSlots(refresh);
  }, [authority]);
  return { ...told, name, connection };
}

/** Escape turns the overlay off from anywhere in the window, unless something that is open took the key first (a menu, a dialog, a field). */
function useEscape(slots: SlotSwitch): void {
  useChordRoute('slots-escape', (event, { keymap }) => {
    if (keymap.route('slots-escape', event) === undefined) {
      return;
    }

    event.preventDefault();
    slots.set(false);
  });
}

/**
 * Where the person was before the overlay: it is a layer over their work, and leaving it must not drop the focus on the document. The last element focused outside the layer (and outside a dialog, such as the palette that turned it on) is remembered while it is on, and has the focus
 * back when the layer goes and the focus went with it (the legend that held it is gone). A focus that is somewhere else is left there.
 */
function useFocusReturn(): void {
  useEffect(() => {
    const outside = (target: EventTarget | null): target is HTMLElement =>
      target instanceof HTMLElement &&
      target.closest('[data-extension-overlay], [role="dialog"]') === null;
    let last = outside(document.activeElement) ? document.activeElement : undefined;
    const remember = (event: FocusEvent): void => {
      if (outside(event.target)) {
        last = event.target;
      }
    };

    document.addEventListener('focusin', remember);
    return () => {
      document.removeEventListener('focusin', remember);
      if (document.activeElement === document.body && last?.isConnected === true) {
        last.focus({ preventScroll: true });
      }
    };
  }, []);
}

type Row = { readonly n: number; readonly labels: readonly SlotLabel[] };

type LegendProps = {
  readonly rows: readonly Row[];
  /** The places a live page placed that are not on screen now: listed, with no number. */
  readonly extra: readonly SlotLabel[];
  readonly active: number | undefined;
  readonly onActive: (n: number | undefined) => void;
  readonly dock: Dock;
  readonly onDock: (dock: Dock) => void;
  readonly open: boolean;
  readonly onOpen: (open: boolean) => void;
  readonly slots: SlotSwitch;
};

function LegendRow({
  n,
  labels,
  active,
  onActive,
}: {
  readonly n: number | undefined;
  readonly labels: readonly SlotLabel[];
  readonly active: boolean;
  readonly onActive: (n: number | undefined) => void;
}) {
  const light = (on: boolean) => () => {
    if (n !== undefined) {
      onActive(on ? n : undefined);
    }
  };

  return (
    <li>
      <button
        type="button"
        tabIndex={0}
        className={styles.row}
        data-ext-row={n}
        data-ext-active={active ? '' : undefined}
        onClick={light(true)}
        onFocus={light(true)}
        onBlur={light(false)}
        onPointerEnter={light(true)}
        onPointerLeave={light(false)}
      >
        <span className={styles.number}>{n ?? '–'}</span>
        <span className={styles.what}>
          {labels.map((label) => (
            <span key={label.point} className={styles.slot} data-ext-state={label.state}>
              <span className={styles.point}>{label.point}</span>
              <span className={styles.kind}>{label.what}</span>
              <span className={styles.fill}>{label.fill}</span>
            </span>
          ))}
        </span>
      </button>
    </li>
  );
}

function Legend({ rows, extra, active, onActive, dock, onDock, open, onOpen, slots }: LegendProps) {
  const scroller = useRef<HTMLDivElement>(null);
  const section = useRef<HTMLElement>(null);
  const pressed = useRef(false);
  const total = rows.length + extra.length;
  const name = `Extension slots · ${String(total)}`;
  useEffect(() => {
    if (open && active !== undefined) {
      scroller.current
        ?.querySelector(`[data-ext-row="${String(active)}"]`)
        ?.scrollIntoView({ block: 'nearest' });
    }
  }, [open, active]);
  // The control that was pressed is gone once the list opens or collapses: the focus goes to the one that took its place and is not left on the document.
  useEffect(() => {
    if (pressed.current) {
      pressed.current = false;
      section.current
        ?.querySelector<HTMLElement>(open ? '[data-ext-part="hide"]' : '[data-ext-part="expand"]')
        ?.focus();
    }
  }, [open]);
  const show = (next: boolean): void => {
    pressed.current = true;
    onOpen(next);
  };

  const turnOff = (): void => {
    slots.set(false);
  };

  return (
    <section
      ref={section}
      className={styles.legend}
      aria-label="Extension slots"
      data-ext-part="legend"
      data-ext-dock={dock}
    >
      {open ? (
        <div className={styles.panel} data-ov-area="floating">
          <div className={styles.head}>
            <h2 className={styles.title}>{name}</h2>
            <Button
              variant="ghost"
              size="compact"
              data-ext-part="move"
              onClick={() => {
                onDock(DOCKS[(DOCKS.indexOf(dock) + 1) % DOCKS.length] ?? dock);
              }}
            >
              Move
            </Button>
            <Button
              variant="ghost"
              size="compact"
              data-ext-part="hide"
              onClick={() => {
                show(false);
              }}
            >
              Hide
            </Button>
            <Button
              variant="ghost"
              size="compact"
              icon="eye-off"
              data-ext-part="off"
              onClick={turnOff}
            >
              Turn off
            </Button>
          </div>
          <div
            className={styles.scroll}
            ref={scroller}
            role="region"
            data-ov-scroll-region=""
            aria-label="Places plugins may extend"
            tabIndex={0}
          >
            {total === 0 ? (
              <p className={styles.note}>No page on this window has a place plugins may extend.</p>
            ) : (
              <ol className={styles.list}>
                {rows.map((row) => (
                  <LegendRow
                    key={row.n}
                    n={row.n}
                    labels={row.labels}
                    active={active === row.n}
                    onActive={onActive}
                  />
                ))}
                {extra.map((label) => (
                  <LegendRow
                    key={label.point}
                    n={undefined}
                    labels={[label]}
                    active={false}
                    onActive={onActive}
                  />
                ))}
              </ol>
            )}
          </div>
        </div>
      ) : (
        <div className={styles.pill}>
          <Button
            variant="secondary"
            size="compact"
            data-ext-part="expand"
            onClick={() => {
              show(true);
            }}
          >
            {name}
          </Button>
          <IconButton
            icon="close"
            size="row"
            variant="ghost"
            label="Turn off extension slots"
            data-ext-part="off"
            onClick={turnOff}
          />
        </div>
      )}
    </section>
  );
}

function Layer({
  slots,
  authority,
  name,
  connection,
}: { readonly slots: SlotSwitch; readonly authority: ExtensionAuthority } & Pick<
  SlotFacts,
  'name' | 'connection'
>) {
  const facts = useFacts(authority, { name, connection });
  const markers = useMarkers();
  const [open, setOpen] = useState(false);
  const [dock, setDock] = useState<Dock>('bottom-start');
  const [active, setActive] = useState<number | undefined>(undefined);
  useEscape(slots);
  useFocusReturn();

  const rows = markers.map((marker, i) => ({
    n: i + 1,
    marker,
    labels: marker.points.flatMap((token) => labelsOf(token, facts)),
  }));
  const listed = new Set(rows.flatMap((row) => row.labels.map((label) => label.point)));
  const extra = [...facts.live.keys()]
    .toSorted()
    .filter((point) => !listed.has(point))
    .flatMap((point) => labelsOf(point, facts));
  const width = badgeWidth(rows.length);
  const spots = placeBadges(markers, [legendBox(dock, open)], width);

  return (
    <div className={styles.layer} data-extension-overlay="">
      {rows.map(({ n, marker, labels }) => (
        <div
          key={n}
          className={styles.box}
          aria-hidden="true"
          data-ext-box=""
          data-ext-n={n}
          data-ext-points={marker.points.join(' ')}
          data-ext-filled={labels.some((label) => label.state === 'filled') ? '' : undefined}
          data-ext-active={active === n ? '' : undefined}
          style={{
            '--_x': `${String(marker.home.x)}px`,
            '--_y': `${String(marker.home.y)}px`,
            '--_w': `${String(marker.home.width)}px`,
            '--_h': `${String(marker.home.height)}px`,
          }}
        />
      ))}
      {rows.map(({ n, labels }, i) => {
        const spot = spots[i];
        return spot === undefined ? null : (
          <span
            key={n}
            className={styles.badge}
            aria-hidden="true"
            data-ext-badge={n}
            data-ext-active={active === n ? '' : undefined}
            style={{
              '--_x': `${String(spot.x)}px`,
              '--_y': `${String(spot.y)}px`,
              '--_w': `${String(width)}px`,
            }}
            {...tip(
              labels.map((label) => `${label.point} · ${label.what} · ${label.fill}`).join('\n'),
            )}
            onPointerEnter={() => {
              setActive(n);
            }}
            onPointerLeave={() => {
              setActive(undefined);
            }}
          >
            {n}
          </span>
        );
      })}
      <Legend
        rows={rows}
        extra={extra}
        active={active}
        onActive={setActive}
        dock={dock}
        onDock={setDock}
        open={open}
        onOpen={setOpen}
        slots={slots}
      />
    </div>
  );
}

/** The overlay, mounted while the switch is on and nothing otherwise. A window with no extension authority has no places to show. `name` and `connection` say how a plugin and a connection are called, as the rest of the window says them. */
export function SlotOverlay({
  slots,
  authority,
  name,
  connection,
}: { readonly slots: SlotSwitch; readonly authority: ExtensionAuthority | null } & Pick<
  SlotFacts,
  'name' | 'connection'
>) {
  const on = useSyncExternalStore(slots.subscribe, slots.getSnapshot);
  return on && authority !== null ? (
    <Layer slots={slots} authority={authority} name={name} connection={connection} />
  ) : null;
}
