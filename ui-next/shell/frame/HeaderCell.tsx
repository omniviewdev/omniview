import {
  Avatar,
  Icon,
  ScopePicker,
  StatusMark,
  tip,
  useMenu,
  useScopePicker,
} from '@omniviewdev/kit';
import { useEffect, useRef, useSyncExternalStore, type ReactNode } from 'react';
import { CutName } from '../CutName';
import { restoreFocus } from '../palette/focus';
import type { ShellLaneFace, ShellScopePicker } from '../registration';
import styles from './TabRow.module.css';
import { PlaceTile } from './Places';
import type { PlacesSource } from './types';

function Inside({
  tile,
  name,
  under,
}: {
  readonly tile: ReactNode;
  readonly name: string;
  readonly under?: ReactNode;
}) {
  return (
    <>
      <span className={styles.tile}>{tile}</span>
      <span className={styles.words}>
        <span className={styles.title}>
          <CutName text={name} variant="title" />
        </span>
        {under === undefined ? null : <span className={styles.under}>{under}</span>}
      </span>
    </>
  );
}

/** The cell of a connection: a press opens the list of the connections of its app. */
function Picker({
  picker,
  tile,
  name,
  app,
}: {
  readonly picker: ShellScopePicker;
  readonly tile: ReactNode;
  readonly name: string;
  readonly app: string;
}) {
  const { triggerProps, popupProps, show } = useScopePicker(picker, picker.onOpen);
  const trigger = useRef<HTMLButtonElement>(null);
  const { asked, itemsOf, pending, current, onChoose } = picker;
  const close = popupProps?.onClose;
  // What an item opens gives the focus back to what has it then: not to a field that goes with the list.
  const leaving = (act: () => void) => () => {
    trigger.current?.focus({ preventScroll: true });
    close?.();
    act();
  };
  const menu = useMenu((id) =>
    id === undefined
      ? undefined
      : itemsOf?.(id).map((item) =>
          item.kind === 'action' ? { ...item, onSelect: leaving(item.onSelect) } : item,
        ),
  );
  useEffect(
    () =>
      asked?.(() => {
        if (trigger.current) {
          show(trigger.current);
        }
      }),
    [asked, show],
  );

  const option = picker.options.find(({ id }) => id === picker.current);
  const well = ['healthy', 'info', 'running'].includes(option?.state.role ?? 'healthy');
  const state =
    pending !== undefined
      ? { role: 'progress' as const, word: `Connecting to ${pending.label}` }
      : well
        ? undefined
        : option?.state;
  // The row that the page is in is a choice again while it waits for another: it takes the other back.
  const marked =
    pending === undefined || picker.many !== undefined
      ? picker
      : {
          ...picker,
          current: pending.id,
          onChoose: (id: string) => {
            onChoose?.(id);
            if (id === current) {
              close?.();
            }
          },
        };
  const list =
    marked.actions === undefined
      ? marked
      : {
          ...marked,
          actions: marked.actions.map((action) => ({
            ...action,
            onSelect: leaving(action.onSelect),
          })),
        };
  const reason = pending === undefined && !well && option?.reason ? `. ${option.reason}` : '';
  return (
    <div className={styles.seat}>
      <button
        ref={trigger}
        type="button"
        tabIndex={0}
        className={styles.cell}
        aria-label={`Connection: ${name}${state === undefined ? '' : `, ${state.word}`}`}
        data-shell-part="headerCell"
        data-shell-focus=""
        {...triggerProps}
        {...tip(state === undefined ? `${name}\n${app}` : `${name}\n${state.word}${reason}`)}
      >
        <Inside
          tile={tile}
          name={name}
          under={
            state === undefined ? (
              app
            ) : (
              <>
                <StatusMark role={state.role} />
                <span className={styles.state}>{state.word}</span>
              </>
            )
          }
        />
        {/* Mounted before the state changes, so that a change is announced. */}
        <span className={styles.live} aria-live="polite">
          {state === undefined ? '' : `${name}: ${state.word}`}
        </span>
        <Icon name="chevron-down" size={12} />
      </button>
      {popupProps === null ? null : (
        <ScopePicker
          {...popupProps}
          picker={list}
          menu={itemsOf === undefined ? undefined : menu}
          onFocusLost={(anchor) => {
            restoreFocus({
              element: anchor.isConnected
                ? anchor
                : anchor.ownerDocument.querySelector<HTMLElement>('[data-shell-part="headerCell"]'),
            });
          }}
        />
      )}
    </div>
  );
}

/** What heads the tabs: the place that they are of. */
export function HeaderCell({
  places,
  face,
}: {
  readonly places: PlacesSource;
  /** The connection as the page on screen says it, with the list it is chosen from. Absent: the page is read in none, or has not said it. */
  readonly face: ShellLaneFace | undefined;
}) {
  const { chosen } = useSyncExternalStore(places.subscribe, places.getSnapshot);
  if (face?.picker !== undefined) {
    // A page that waits for a choice stands in the place of its app, and says that nothing is chosen.
    const connection = chosen?.identity === undefined ? undefined : chosen;
    const identity = connection?.identity ?? face.identity;
    return (
      <Picker
        picker={face.picker}
        tile={
          identity === undefined ? (
            <Icon name={face.icon} size={20} />
          ) : (
            <Avatar identity={identity} size={24} />
          )
        }
        name={connection?.name ?? face.text}
        app={chosen?.app ?? ''}
      />
    );
  }

  return (
    <div className={styles.cell} data-shell-part="headerCell" data-still="">
      {chosen === undefined ? (
        <Inside tile={<Icon name="house" size={20} />} name="Home" />
      ) : (
        <Inside
          tile={<PlaceTile place={chosen} size={24} />}
          name={chosen.name}
          under={chosen.name === chosen.app ? undefined : chosen.app}
        />
      )}
    </div>
  );
}
