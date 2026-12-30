import { Icon, MiddleEllipsis, Text } from '@omniviewdev/kit';
import { useRef, useSyncExternalStore, type MouseEvent } from 'react';
import { ActivityIndicator, type ActivityBinding } from './ActivityIndicator';
import type { ChromeSeat } from './chrome/types';
import type { Platform } from './core/chords';
import { dispositionOf, type Route } from './core/tabs';
import { placeEnds } from './core/title';
import type { PlacesSource, ShellPlaces } from './frame/types';
import { useStillCuts } from './frame/useStillCuts';
import { Bell } from './notices/Bell';
import { useMaybeNotices } from './notices/context';
import { useMaybePanel } from './panel/context';
import { StatusSeat } from './panel/status';
import { StatusToggle } from './StatusToggle';
import { useTabs } from './tabs/context';
import { useBreadcrumb } from './tabs/hooks';
import styles from './StatusBar.module.css';

/** The most characters of a crumb of which what differs is kept. */
const CRUMB = 20;
const NO_PLACES = { units: [] };
const quiet = () => () => undefined;

/** The words of a crumb. The name of a place that another would look like where it is cut (`parts`) keeps all from where they differ, and its beginning gives way first. */
function CrumbText({
  label,
  parts,
}: {
  readonly label: string;
  readonly parts: readonly string[] | undefined;
}) {
  return parts === undefined ? (
    label
  ) : (
    <MiddleEllipsis tail={Array.from(parts.slice(2).join('')).length}>{label}</MiddleEllipsis>
  );
}

/** A parent provided by the tab's description. Open the route itself, including its parameters, never the displayed label. */
function ParentCrumb({
  label,
  parts,
  route,
  platform,
}: {
  readonly label: string;
  readonly parts: readonly string[] | undefined;
  readonly route: Route;
  readonly platform: Platform;
}) {
  const store = useTabs();
  const open = (event: MouseEvent<HTMLButtonElement>) => {
    if (event.defaultPrevented || event.button !== (event.type === 'auxclick' ? 1 : 0)) {
      return;
    }

    event.preventDefault();
    store.open({ route }, { how: dispositionOf(event, { platform }), source: 'crumb' });
  };

  return (
    <button
      type="button"
      className={styles.crumbLink}
      data-shell-focus=""
      tabIndex={0}
      onClick={open}
      onAuxClick={open}
    >
      <CrumbText label={label} parts={parts} />
    </button>
  );
}

/**
 * The status bar holds the panel toggle, the active tab's path (S61), the items plugins offer and the host adds, background activity and the notification bell. Only parents with a route are controls;
 * label-only ancestors and the current page are text. The tab model owns the path and refreshes it on a tab switch or a new description. `chrome` is the seat of the items: a component the host loaded, once the window had painted and the bar had
 * something to arrange, and drawn between the path and the bell (`chrome/`); the bar knows nothing of what they are. Until then, and for a bar that has nothing, the bar is exactly what it is without it: no element, no width, no gap and no menu.
 */
export function StatusBar({
  platform,
  chrome,
  activity,
  places,
}: {
  readonly platform: Platform;
  readonly chrome?: ChromeSeat | undefined;
  readonly activity?: ActivityBinding | undefined;
  /** The places of the window, whose names the path says too. */
  readonly places?: PlacesSource | undefined;
}) {
  const store = useTabs();
  const crumbs = useBreadcrumb(store)?.crumbs ?? [];
  const { units } = useSyncExternalStore<Pick<ShellPlaces, 'units'>>(
    places?.subscribe ?? quiet,
    places?.getSnapshot ?? (() => NO_PLACES),
  );
  const { cuts, hold, free } = useStillCuts(
    units.flatMap((unit) => unit.places.map(({ name }) => name)),
    CRUMB,
    placeEnds,
  );
  const panel = useMaybePanel();
  const centre = useMaybeNotices()?.centre;
  const footer = useRef<HTMLElement>(null);
  const path = useRef<HTMLElement>(null);
  return (
    <footer
      ref={footer}
      className={styles.statusBar}
      data-shell-region="statusBar"
      aria-label="Status bar"
    >
      {panel === null ? null : (
        <div className={styles.panelSide} data-shell-part="panelSide">
          <StatusToggle platform={platform} />
          <StatusSeat />
        </div>
      )}
      <nav
        ref={path}
        className={styles.path}
        aria-label="Current resource"
        onPointerEnter={hold}
        onPointerLeave={free}
      >
        <ol className={styles.crumbs}>
          {crumbs.map((crumb, index) => {
            const isLast = index === crumbs.length - 1;
            return (
              <li
                key={`${String(index)}:${crumb.label}`}
                className={styles.crumb}
                aria-current={isLast ? 'page' : undefined}
              >
                {!isLast && crumb.route !== undefined ? (
                  <ParentCrumb
                    label={crumb.label}
                    parts={cuts.get(crumb.label)}
                    route={crumb.route}
                    platform={platform}
                  />
                ) : (
                  <span className={styles.text}>
                    <Text variant="caption" tone={isLast ? 'default' : 'muted'}>
                      <CrumbText label={crumb.label} parts={cuts.get(crumb.label)} />
                    </Text>
                  </span>
                )}
                {isLast ? null : <Icon name="chevron-right" size={12} />}
              </li>
            );
          })}
        </ol>
      </nav>
      {chrome === undefined ? null : (
        <chrome.Items bar={chrome.bar} yields={path} region={footer} />
      )}
      <ActivityIndicator binding={activity} />
      {centre === undefined ? null : <Bell centre={centre} />}
    </footer>
  );
}
