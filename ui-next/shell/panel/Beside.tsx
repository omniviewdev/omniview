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
  },
  [TERMINAL]: {
    show: 'Show its shell',
    beside: 'Show a shell beside',
    none: 'No shell is open',
    ofIt: 'No shell of it is open',
  },
} as const;

/** What a row offers of the other kind. */
export type Beside = {
  readonly kind: Kind;
  /** The two are side by side now. */
  readonly paired: boolean;
  /** The other's session of the same container. */
  readonly same: SessionId | undefined;
  /** The session that comes beside: that of the same container, else the one the other tool shows. */
  readonly any: SessionId | undefined;
};

const NONE: Beside = { kind: LOGS, paired: false, same: undefined, any: undefined };

const sameThing = (a: Session, b: Session): boolean =>
  a.context !== undefined &&
  b.context !== undefined &&
  connectionGroup(a.context) !== undefined &&
  connectionGroup(a.context) === connectionGroup(b.context) &&
  a.scope === b.scope &&
  a.title === b.title;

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
  const same = selectors.sessionIds(state, kind).find((one) => {
    const other = selectors.session(state, one);
    return other !== undefined && sameThing(mine, other);
  });
  return {
    kind,
    paired: state.pair !== null && (selectors.paneLayout(state, kind)?.panes[0].id ?? '') === LOGS,
    same,
    any: same ?? selectors.activeSession(state, kind) ?? undefined,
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

    const { kind, paired, same = '', any = '' } = besideOf(panel, panel.store.getSnapshot(), id);
    return JSON.stringify([kind, paired, same, any]);
  });
  if (said === '') {
    return NONE;
  }

  const [kind, paired, same, any] = JSON.parse(said) as [Kind, boolean, string, string];
  return { kind, paired, same: same || undefined, any: any || undefined };
}

/** Brings session `other` beside `id`, which keeps the keyboard. */
function bring(panel: PanelBindings, other: SessionId): void {
  const { store } = panel;
  const tool = store.selectors.activeTool(store.getSnapshot());
  store.activateSession(other);
  if (tool !== null) {
    store.activateTool(tool);
  }

  store.showBeside(LOGS, TERMINAL);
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
  const { kind, paired, any } = useBeside(id);
  if (panel === null) {
    return undefined;
  }

  return {
    label: paired ? 'Show alone' : WORDS[kind].beside,
    icon: 'columns',
    reason: paired || any !== undefined ? undefined : WORDS[kind].none,
    run: () => {
      if (paired) {
        panel.store.showAlone(other(kind));
        askBodyFocus(panel.store, id);
      } else if (any !== undefined) {
        bring(panel, any);
      }
    },
  };
}

const other = (kind: Kind): ToolId => (kind === LOGS ? TERMINAL : LOGS);

/** The buttons at the end of a row: to the other kind of the same container, and out of the pair. */
export function BesideButtons({ id }: { readonly id: SessionId }) {
  const panel = useOptionalPanel();
  const { kind, paired, same } = useBeside(id);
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
  return !connected || icon === undefined || !isIconName(icon) ? null : (
    <IconButton
      icon={icon}
      label={WORDS[kind].show}
      variant="ghost"
      data-shell-part="besideShow"
      disabledReason={same === undefined ? WORDS[kind].ofIt : undefined}
      {...tip(`${WORDS[kind].show}\n${same === undefined ? WORDS[kind].ofIt : 'With Alt, beside'}`)}
      onClick={(event) => {
        if (same === undefined) {
          return;
        }

        if (event.altKey) {
          bring(panel, same);
        } else {
          store.activateSession(same);
          askBodyFocus(store, same);
        }
      }}
    />
  );
}
