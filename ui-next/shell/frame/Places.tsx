import {
  Count,
  Avatar,
  Icon,
  menuTrigger,
  PluginIcon,
  RovingGroup,
  ScopePicker,
  StatusMark,
  tip,
  useMenu,
  useScopePicker,
  type MenuItem,
  type ScopePickerModel,
} from '@omniviewdev/kit';
import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent } from 'react';
import type { ChromeSeat } from '../chrome/types';
import { platformOf } from '../core/chords';
import { isFramelessWindow } from '../core/native';
import { cutAlike, drawnText, placeEnds } from '../core/title';
import { CutName } from '../CutName';
import { useMaybePalette } from '../palette/context';
import { Search } from '../palette/Search';
import { useMaybeSettings } from '../settings/context';
import { Gear } from '../settings/Gear';
import { WindowControls } from '../WindowControls';
import { bindPlaceDrag } from './placeDrag';
import { fitUnits } from './fit';
import styles from './Places.module.css';
import { worstOf } from './marks';
import type { Place, PlaceMark, PlacesSource, PlaceUnit } from './types';
import { useSlide } from './useSlide';
import { useTextWidth, useWindowControls, useWindowWidth } from './useRoom';
import { focusShownPage, inPage } from '../tabs/pageFocus';

// The metrics of the row, which the stylesheet draws and the fit counts with.
const NARROW = 1100;
const CONTROLS = 84;
/** The buttons of the app's window on Windows, 46 px each (`WindowControls`). */
const CAPTION = 138;
const EDGE = 8;
const TOOLS = 76;
/** What stays free to move the window by. */
const DRAG = 40;
const GAP = 6;
const CHIP = 52;
const TRAY = 32;
const FOLDED = 106;
const MORE = 92;
/** What the second tile of a list over several connections adds to a chip. */
const SECOND = 20;

export function PlaceTile({
  place,
  size = 16,
}: {
  readonly place: Place;
  readonly size?: 16 | 24;
}) {
  if (place.several !== undefined) {
    return (
      <span className={styles.several}>
        {place.several.tiles.map(({ identity, mark }) => (
          <span key={identity.visual} className={styles.one}>
            <Avatar identity={identity} size={size} />
            {size === 16 || mark === undefined ? null : (
              <span className={styles.corner} {...tip(`${identity.name}: ${mark.word}`)}>
                <StatusMark role={mark.role} />
              </span>
            )}
          </span>
        ))}
      </span>
    );
  }

  return place.identity === undefined ? (
    <PluginIcon
      src={place.image}
      brand={place.brand}
      fallback={place.icon ?? 'package'}
      size={size}
    />
  ) : (
    <Avatar identity={place.identity} size={size} />
  );
}

const GLYPHS = { moved: 'replace', unsaved: 'pencil', shell: 'square-terminal' } as const;

function Mark({ mark }: { readonly mark: PlaceMark | undefined }) {
  return (
    <span className={styles.mark} data-place-mark={mark?.kind}>
      {mark === undefined ? null : mark.kind === 'failed' || mark.kind === 'signIn' ? (
        <StatusMark role={mark.kind === 'failed' ? 'error' : 'attention'} />
      ) : (
        <Icon name={GLYPHS[mark.kind]} size={12} />
      )}
    </span>
  );
}

/** What is read of a place: its name, its app where that is another word, and what it says of itself. */
const saidOf = ({ name, full = name, app, word, mark }: Place): readonly string[] => [
  full,
  ...(word === undefined ? [] : [word]),
  ...(name === app ? [] : [app]),
  ...(mark === undefined ? [] : [mark.word]),
];

/** A press of the main button of a mouse acts at once, as on a tab; a touch and the keyboard act on the click. */
function usePress(choose: () => void, chosen: boolean) {
  const pressed = useRef(false);
  const act = () => {
    choose();
    // No page comes that would take the keyboard.
    if (chosen) {
      focusShownPage();
    }
  };
  return {
    onPointerDown: (event: React.PointerEvent) => {
      pressed.current =
        event.button === 0 &&
        event.pointerType !== 'touch' &&
        !(event.ctrlKey && platformOf(navigator) === 'mac');
      if (pressed.current) {
        (event.currentTarget as HTMLElement).focus({ preventScroll: true });
        act();
      }
    },
    // The page that came with the press has the keyboard: what the browser does next would take it back.
    onMouseDown: (event: MouseEvent) => {
      if (pressed.current && inPage(document.activeElement)) {
        event.preventDefault();
      }
    },
    onClick: (event: MouseEvent) => {
      if (!pressed.current || event.detail === 0) {
        act();
      }

      pressed.current = false;
    },
  };
}

function Chip({
  place,
  text,
  cut = false,
  parts,
  slide,
  chosen,
  menu,
  onChoose,
}: {
  readonly place: Place;
  /** The width of its name. */
  readonly text: number;
  /** There is less room than the name needs. */
  readonly cut?: boolean;
  /** Its cut beside one that it would look like (`CutName`). */
  readonly parts?: readonly string[] | undefined;
  /** Its id among what slides in the row (`useSlide`). */
  readonly slide?: string | undefined;
  readonly chosen: boolean;
  readonly menu: string;
  readonly onChoose: (id: string) => void;
}) {
  const press = usePress(() => {
    onChoose(place.id);
  }, chosen);
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.chip}
      aria-current={chosen ? 'true' : undefined}
      aria-label={saidOf(place).join(', ')}
      data-shell-part="place"
      data-place-id={place.identity === undefined ? undefined : place.id}
      data-slide={slide}
      data-shell-focus={chosen ? '' : undefined}
      {...tip(saidOf(place).join('\n'))}
      {...menuTrigger(menu, place.id, 'context')}
      data-ov-menu-label={`Actions for ${place.name}`}
      {...press}
    >
      <PlaceTile place={place} />
      <span className={styles.name} style={{ '--_name': `${String(text)}px` }}>
        {cut ? <CutName text={place.name} parts={parts} /> : place.name}
      </span>
      <Mark mark={place.mark} />
    </button>
  );
}

/** The units as they stood, each place as it is now. */
function stillOf(held: readonly PlaceUnit[], now: readonly PlaceUnit[]): readonly PlaceUnit[] {
  const places = new Map(now.flatMap((unit) => unit.places.map((place) => [place.id, place])));
  return held.map((unit) => ({
    ...unit,
    places: unit.places.map((place) => places.get(place.id) ?? place),
  }));
}

const itemOf = (place: Place, choose: (id: string) => void): MenuItem => ({
  kind: 'action',
  id: place.id,
  label: place.name,
  identity: place.identity,
  icon: place.icon,
  brand: place.brand,
  metadata: saidOf(place).slice(1).join(' · ') || undefined,
  onSelect: () => {
    choose(place.id);
  },
});

/** The way to the places that have no room: a list with a search over their names, folders and apps. */
function More({
  units,
  count,
  lost,
  menu,
  onChoose,
}: {
  readonly units: readonly PlaceUnit[];
  readonly count: number;
  readonly lost: ReturnType<typeof worstOf>;
  readonly menu: string;
  readonly onChoose: (id: string) => void;
}) {
  const picker: ScopePickerModel = {
    title: 'More places',
    placeholder: 'Search places',
    empty: 'No places',
    icon: 'package',
    options: units.flatMap(({ folder, places }) =>
      places.map((place) => ({
        id: place.id,
        label: place.name,
        identity: place.identity,
        detail: [folder?.name, place.name === place.app ? undefined : place.app]
          .filter(Boolean)
          .join(' · '),
        state: place.state ?? {
          role: 'info' as const,
          word: place.identity === undefined ? 'App' : 'Not listed now',
        },
      })),
    ),
    current: undefined,
    onChoose: (id) => {
      control.popupProps?.onClose();
      onChoose(id);
    },
  };
  const control = useScopePicker(picker);
  const { triggerProps, popupProps } = control;
  return (
    <div className={styles.seat}>
      <button
        type="button"
        tabIndex={0}
        className={styles.more}
        data-shell-part="morePlaces"
        aria-label={`${String(count)} more places${lost === undefined ? '' : `, ${lost.name}: ${lost.mark.word}`}`}
        {...triggerProps}
      >
        <Mark mark={lost?.mark} />
        {count} more
        <Icon name="chevron-down" size={12} />
      </button>
      {popupProps === null ? null : <ScopePicker {...popupProps} picker={picker} menu={menu} />}
    </div>
  );
}

export type PlacesProps = {
  readonly places: PlacesSource;
  /** The way to the apps and the pages of the window, until Home lists them. */
  readonly homeMenu: () => readonly MenuItem[];
  /** The items the host adds, before the window's tools. */
  readonly chrome?: ChromeSeat | undefined;
};

/**
 * The upper row of the window: where one can be. Home, the folders with their connections, the ones in no folder and the apps, in the order of Home, then the window's tools. When there is no room folders fold and whole units leave for one menu (`fit.ts`);
 * the place on screen, where it is not to be seen, stands at the end, so that choosing one moves none. What is free of controls moves the window.
 */
export function Places({ places, homeMenu, chrome }: PlacesProps) {
  const { units: now, chosen } = useSyncExternalStore(places.subscribe, places.getSnapshot);
  // While the pointer is over the row what stands there stays: a place that comes or goes does so once the pointer has left.
  const [held, setHeld] = useState<readonly PlaceUnit[]>();
  const units = useMemo(() => (held === undefined ? now : stillOf(held, now)), [held, now]);
  const palette = useMaybePalette();
  const settings = useMaybeSettings();
  const row = useRef<HTMLElement>(null);
  const lane = useRef<HTMLDivElement>(null);
  const width = useWindowWidth();
  const controls = useWindowControls();
  const [frameless] = useState(isFramelessWindow);
  const { probe, own, width: textWidth } = useTextWidth();
  const [hands, setHands] = useState<ReadonlyMap<string, 'folded' | 'unfolded'>>(new Map());
  // What of the pages of the window waits for the person, whose buttons are in Home's menu here.
  const [needed, setNeeded] = useState(0);
  const needs = palette?.windowCommands?.items.find((item) => item.needs !== undefined)?.needs;
  useEffect(() => needs?.(setNeeded), [needs]);

  const narrow = width < NARROW;
  const most = narrow ? 112 : 140;
  // Of the units that are held, so that the cut stays as they do.
  const cuts = useMemo(
    () =>
      cutAlike(
        new Map(units.flatMap((unit) => unit.places.map(({ id, name }) => [name, id]))),
        narrow ? 14 : 18,
        placeEnds,
      ),
    [units, narrow],
  );
  const roomOf = ({ name, several }: Place, room: number) => {
    const text = textWidth(name);
    if (several?.rest !== undefined) {
      return { cut: false, parts: undefined, text };
    }

    const parts = text > room ? cuts.get(name) : undefined;
    return {
      cut: text > room,
      parts,
      // One that is cut to what differs has room for all of that: the layout may cut nothing more of it. The parts are drawn one by one, which takes a little more than the text in one.
      text: parts === undefined ? Math.min(room, text) : textWidth(drawnText(parts)) + 2,
    };
  };
  const fit = fitUnits(
    units.map(({ id, folder, places: held }) => ({
      id,
      open:
        held.reduce(
          (sum, place) =>
            sum + CHIP + (place.several === undefined ? 0 : SECOND) + roomOf(place, most).text,
          0,
        ) + (folder === undefined ? 0 : TRAY + textWidth(folder.name, true) + GAP * held.length),
      ...(folder === undefined ? {} : { shut: FOLDED + textWidth(folder.name, true) }),
      hand: hands.get(id),
      kept: held.some(({ kept }) => kept),
      last: held.some(({ several }) => several !== undefined),
    })),
    {
      width: width - (controls ? CONTROLS : EDGE) - (frameless ? CAPTION : 0) - own - TOOLS - DRAG,
      gap: GAP,
      more: MORE,
      // One that left is drawn in its slot as wide as it is.
      slot: Math.max(
        narrow ? 158 : 192,
        ...units.flatMap((unit) =>
          unit.places
            .filter(({ several }) => several !== undefined)
            .map((place) => CHIP + SECOND + roomOf(place, narrow ? 104 : 138).text),
        ),
      ),
    },
  );
  const { choose } = places;
  // An open menu is of the places that it was opened on.
  const which = JSON.stringify(
    units.map(({ id, places: of }) => [id, of.map((place) => place.id)]),
  );
  const home = usePress(places.home, chosen === undefined);
  const ways = useMenu(homeMenu);
  const shown = units.filter(({ id }) => !fit.gone.has(id));
  const gone = units.filter(({ id }) => fit.gone.has(id));
  const members = useMenu(
    (key) => units.find(({ id }) => id === key)?.places.map((place) => itemOf(place, choose)),
    which,
  );
  const actions = useMenu((key) => (key === undefined ? null : places.itemsOf(key)), which);
  const { folderItems } = places;
  const trayMenu = useMenu((key) => (key === undefined ? null : folderItems?.(key)), which);
  const trayTrigger = (folder: { readonly name: string; readonly id?: string | undefined }) =>
    folderItems === undefined || folder.id === undefined
      ? {}
      : {
          ...menuTrigger(trayMenu, folder.id, 'context'),
          'data-ov-menu-label': `Actions for ${folder.name}`,
        };
  const seen = shown.some(
    ({ id, places: held }) => !fit.folded.has(id) && held.some((place) => place.id === chosen?.id),
  );
  const fold = (unit: PlaceUnit, how: 'folded' | 'unfolded'): void => {
    setHands((now) => new Map(now).set(unit.id, how));
  };

  const chipOf = (place: Place, room = most, slide?: string) => {
    return (
      <Chip
        key={place.id}
        place={place}
        {...roomOf(place, room)}
        slide={slide}
        chosen={place.id === chosen?.id}
        menu={actions}
        onChoose={choose}
      />
    );
  };
  const lost = worstOf(gone.flatMap(({ places: held }) => held));
  const nav = useRef<HTMLElement>(null);
  useSlide(nav, {
    items: '[data-slide]',
    nameOf: (item) => item.dataset.slide,
    arrangement: JSON.stringify([
      shown.map(({ id, places: held }) => [id, fit.folded.has(id), held.map((place) => place.id)]),
      gone.length > 0,
      most,
    ]),
  });
  const { move } = places;
  useEffect(() => {
    const element = nav.current;
    return element === null || move === undefined
      ? undefined
      : bindPlaceDrag(element, (id, to) => {
          // It goes where it was dropped, though the pointer is still over the row.
          setHeld(undefined);
          move(id, to);
        });
  }, [move]);
  const count = gone.reduce((sum, { places: held }) => sum + held.length, 0);
  return (
    <header ref={row} className={styles.row} data-shell-region="topRow" aria-label="Window">
      {controls ? <div className={styles.controls} data-shell-part="safeArea" /> : null}
      <nav
        ref={nav}
        className={styles.places}
        data-shell-part="places"
        data-narrow={narrow ? '' : undefined}
        aria-label="Places"
        onPointerEnter={() => {
          setHeld(now);
        }}
        onPointerLeave={() => {
          setHeld(undefined);
        }}
      >
        <RovingGroup label="Places" gap={6} align="center">
          <div ref={probe} className={styles.home}>
            <button
              type="button"
              tabIndex={0}
              className={styles.chip}
              aria-current={chosen === undefined ? 'true' : undefined}
              data-shell-part="homePlace"
              data-shell-focus={chosen === undefined ? '' : undefined}
              {...menuTrigger(ways, undefined, 'context')}
              {...home}
            >
              <Icon name="house" />
              <span className={styles.word}>Home</span>
            </button>
            <button
              type="button"
              tabIndex={0}
              className={styles.toggle}
              aria-label={
                needed === 0
                  ? 'Apps and pages'
                  : `Apps and pages, ${String(needed)} ${needed === 1 ? 'needs' : 'need'} you`
              }
              {...menuTrigger(ways)}
              {...tip('Apps and pages')}
            >
              <Icon name="chevron-down" size={12} />
              {needed === 0 ? null : <i className={styles.dot} aria-hidden="true" />}
            </button>
          </div>
          {shown.map((unit) => {
            const { id, folder, places: held } = unit;
            if (folder === undefined) {
              return chipOf(held[0], most, id);
            }

            const folded = fit.folded.has(id);
            const worst = folded ? worstOf(held) : undefined;
            const holds = folded && held.some((place) => place.id === chosen?.id);
            return (
              <div
                key={id}
                className={styles.tray}
                role="group"
                aria-label={folder.name}
                data-shell-part="tray"
                data-tray={folder.key}
                data-slide={id}
                data-folded={folded ? '' : undefined}
                data-holds={holds ? '' : undefined}
                data-slide-part="body"
              >
                <span className={styles.ground} data-slide-part="ground" />
                <button
                  type="button"
                  tabIndex={0}
                  className={styles.handle}
                  aria-expanded={!folded}
                  aria-label={folder.name}
                  {...tip(folded ? `Unfold ${folder.name}` : `Fold ${folder.name}`)}
                  {...trayTrigger(folder)}
                  onClick={() => {
                    fold(unit, folded ? 'unfolded' : 'folded');
                  }}
                >
                  <Icon name={folded ? 'chevron-right' : 'chevron-down'} size={12} />
                  {folded ? null : <span className={styles.folder}>{folder.name}</span>}
                </button>
                {folded ? (
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.block}
                    aria-label={`${folder.name}, ${String(held.length)} ${held.length === 1 ? 'place' : 'places'}${worst === undefined ? '' : `, ${worst.name}: ${worst.mark.word}`}`}
                    {...menuTrigger(members, id)}
                    {...tip(
                      `${folder.name}: ${held.map(({ name }) => name).join(', ')}${worst === undefined ? '' : `\n${worst.name}: ${worst.mark.word}`}`,
                    )}
                  >
                    <span className={styles.folder}>{folder.name}</span>
                    <Count value={held.length} />
                    <span className={styles.tiles}>
                      {worst === undefined ? (
                        held.slice(0, 2).map((place) => <PlaceTile key={place.id} place={place} />)
                      ) : (
                        <>
                          <PlaceTile place={worst} />
                          <Mark mark={worst.mark} />
                        </>
                      )}
                    </span>
                  </button>
                ) : (
                  held.map((place) => chipOf(place, most, place.id))
                )}
              </div>
            );
          })}
          {count === 0 ? null : (
            <More units={gone} count={count} lost={lost} menu={actions} onChoose={choose} />
          )}
          {chosen === undefined || seen || units.length === 0
            ? null
            : chipOf(chosen, narrow ? 104 : 138)}
        </RovingGroup>
      </nav>
      <div ref={lane} className={styles.lane} data-shell-part="dragLane" />
      {chrome === undefined ? null : <chrome.Items bar={chrome.bar} yields={lane} region={row} />}
      <div
        className={styles.tools}
        data-shell-part="actions"
        role="group"
        aria-label="Window actions"
      >
        {palette === null ? null : <Search />}
        {settings === null ? null : <Gear />}
      </div>
      {frameless ? <WindowControls /> : null}
    </header>
  );
}
