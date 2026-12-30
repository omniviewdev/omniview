import { IconButton, isIconName, tip } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { PanelState, Session, SessionId, ToolId } from '../core/panel';
import { connectionGroup } from '../core/tabs/context';
import { askBodyFocus } from './bodyFocus';
import { useOptionalPanel } from './context';
import type { PanelBindings } from './host';

// A log and a shell of one container: from the row of either the other is one press away, and with Alt it comes beside. The log stands first, whichever asks.

const LOGS = 'logs';
const TERMINAL = 'terminal';
type Kind = typeof LOGS | typeof TERMINAL;

const WORDS = {
  [LOGS]: {
    show: 'Show its log',
    beside: 'Show a log beside',
    none: 'No log is open',
    ofIt: 'No log of it is open',
    several: 'Several logs of it are open',
  },
  [TERMINAL]: {
    show: 'Show its shell',
    beside: 'Show a shell beside',
    none: 'No shell is open',
    ofIt: 'No shell of it is open',
    several: 'Several shells of it are open',
  },
} as const;

/** Why a renamed log leads to no shell. */
const RENAMED = 'It was renamed, so its container is not known';

/** Why nothing comes beside while a terminal shows panes of its own. */
const SPLIT = 'The terminal is split';

/** What a row offers of the other kind. */
export type Beside = {
  readonly kind: Kind;
  /** The two are side by side now. */
  readonly paired: boolean;
  /** The other's session of the same container. */
  readonly same: SessionId | undefined;
  /** Why there is no one session that is it, in words; empty where there is. */
  readonly why: string;
  /** The session that comes beside: that of the same container, else the one the other tool shows. */
  readonly any: SessionId | undefined;
  /** One of the two shows panes of its own, which have the room. */
  readonly split: boolean;
};

const NONE: Beside = {
  kind: LOGS,
  paired: false,
  same: undefined,
  why: '',
  any: undefined,
  split: false,
};

/**
 * What a session is of, in parts: `orders-api/app` is one container of `orders-api`, and `orders-api` all of it. The name a person gave says nothing of it; a shell has what it was opened on beside its name (its context), and a
 * log has not, so of a renamed log it is not known.
 */
function partsOf(session: Session): readonly string[] | undefined {
  if (session.titlePinned !== true) {
    return session.title.split('/');
  }

  return session.tool === TERMINAL ? session.context?.resource?.name.split('/') : undefined;
}

const startsWith = (long: readonly string[], short: readonly string[]): boolean =>
  short.every((part, index) => part === long[index]);

/** The sessions of the other kind that are of the same thing as `mine`: the same resource at the same address, and of it the same container; where there is none of that, one of them all. */
function ofSame(
  mine: Session,
  parts: readonly string[],
  others: readonly Session[],
): readonly Session[] {
  const address = mine.subject?.visual;
  const near = others.flatMap((one) => {
    const theirs = partsOf(one);
    return address !== undefined &&
      one.subject?.visual === address &&
      connectionGroup(one.context ?? {}) === connectionGroup(mine.context ?? {}) &&
      theirs !== undefined
      ? [{ one, theirs }]
      : [];
  });
  const exact = near.filter(({ theirs }) => theirs.join('/') === parts.join('/'));
  return (
    exact.length > 0
      ? exact
      : near.filter(({ theirs }) => startsWith(theirs, parts) || startsWith(parts, theirs))
  ).map(({ one }) => one);
}

function besideOf(
  { store: { selectors } }: PanelBindings,
  state: PanelState,
  id: SessionId,
): Beside {
  const mine = selectors.session(state, id);
  if (mine === undefined || (mine.tool !== LOGS && mine.tool !== TERMINAL)) {
    return NONE;
  }

  const kind = mine.tool === LOGS ? TERMINAL : LOGS;
  const parts = partsOf(mine);
  const found =
    parts === undefined
      ? []
      : ofSame(
          mine,
          parts,
          selectors.sessionIds(state, kind).flatMap((one) => selectors.session(state, one) ?? []),
        );
  const same = found.length === 1 ? found[0].id : undefined;
  return {
    kind,
    paired: state.pair !== null && (selectors.paneLayout(state, kind)?.panes[0].id ?? '') === LOGS,
    same,
    why:
      parts === undefined
        ? RENAMED
        : found.length > 1
          ? WORDS[kind].several
          : found.length === 0
            ? WORDS[kind].ofIt
            : '',
    any: same ?? selectors.activeSession(state, kind) ?? undefined,
    split: Object.hasOwn(state.panes, LOGS) || Object.hasOwn(state.panes, TERMINAL),
  };
}

const subscribeNone = () => () => undefined;

/** What the row of session `id` offers of the other kind; drawn again only when that changes. */
export function useBeside(id: SessionId): Beside {
  const panel = useOptionalPanel();
  const said = useSyncExternalStore(panel?.store.subscribe ?? subscribeNone, () => {
    if (panel === null) {
      return '';
    }

    const {
      kind,
      paired,
      same = '',
      why,
      any = '',
      split,
    } = besideOf(panel, panel.store.getSnapshot(), id);
    return JSON.stringify([kind, paired, same, why, any, split]);
  });
  if (said === '') {
    return NONE;
  }

  const [kind, paired, same, why, any, split] = JSON.parse(said) as [
    Kind,
    boolean,
    string,
    string,
    string,
    boolean,
  ];
  return { kind, paired, same: same || undefined, why, any: any || undefined, split };
}

/** Brings session `other` beside `id`, which keeps the keyboard. */
function bring(panel: PanelBindings, other: SessionId, id: SessionId): void {
  const { store } = panel;
  const tool = store.selectors.activeTool(store.getSnapshot());
  store.activateSession(other);
  if (tool !== null) {
    store.activateTool(tool);
  }

  store.showBeside(LOGS, TERMINAL);
  askBodyFocus(store, id);
}

/** The entry of the row's More actions: the other kind beside this one, or this one alone again. */
export function useBesideEntry(
  id: SessionId,
):
  | {
      readonly label: string;
      readonly icon: 'columns';
      readonly reason: string | undefined;
      readonly run: () => void;
    }
  | undefined {
  const panel = useOptionalPanel();
  const { kind, paired, any, split } = useBeside(id);
  if (panel === null) {
    return undefined;
  }

  return {
    label: paired ? 'Show alone' : WORDS[kind].beside,
    icon: 'columns',
    reason: paired ? undefined : any === undefined ? WORDS[kind].none : split ? SPLIT : undefined,
    run: () => {
      if (paired) {
        panel.store.showAlone(other(kind));
        askBodyFocus(panel.store, id);
      } else if (any !== undefined) {
        bring(panel, any, id);
      }
    },
  };
}

const other = (kind: Kind): ToolId => (kind === LOGS ? TERMINAL : LOGS);

/** The buttons at the end of a row: to the other kind of the same container, and out of the pair. */
export function BesideButtons({
  id,
  spare = false,
}: {
  readonly id: SessionId;
  /** The row has no room for the way to the other: More actions has it. The way out of the pair stays. */
  readonly spare?: boolean | undefined;
}) {
  const panel = useOptionalPanel();
  const { kind, paired, same, why, split } = useBeside(id);
  if (panel === null) {
    return null;
  }

  const { store } = panel;
  const icon = store.getSnapshot().tools[kind]?.icon;
  if (paired) {
    return kind === LOGS ? (
      <IconButton
        icon="close"
        label="Close this pane"
        variant="ghost"
        data-shell-part="besideClose"
        {...tip('Close this pane\nThe shell goes on')}
        onClick={() => {
          store.showAlone(LOGS);
          const log = store.selectors.activeSession(store.getSnapshot(), LOGS);
          if (log !== null) {
            askBodyFocus(store, log);
          }
        }}
      />
    ) : null;
  }

  // It is there for every session of a connection, so that a row keeps its places when another session is on screen.
  const connected = store.getSnapshot().sessions[id]?.context?.connection !== undefined;
  return spare || !connected || icon === undefined || !isIconName(icon) ? null : (
    <IconButton
      icon={icon}
      label={WORDS[kind].show}
      variant="ghost"
      data-shell-part="besideShow"
      disabledReason={same === undefined ? why : undefined}
      {...tip(
        `${WORDS[kind].show}\n${same === undefined ? why : split ? SPLIT : 'With Alt, beside'}`,
      )}
      onClick={(event) => {
        if (same === undefined) {
          return;
        }

        if (event.altKey && split) {
          return;
        }

        if (event.altKey) {
          bring(panel, same, id);
        } else {
          store.activateSession(same);
          askBodyFocus(store, same);
        }
      }}
    />
  );
}
