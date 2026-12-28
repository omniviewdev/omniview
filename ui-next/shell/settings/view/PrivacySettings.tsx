import {
  Button,
  ErrorBody,
  Line,
  LoadingBody,
  Markdown,
  Notice,
  Sheet,
  Stack,
} from '@omniviewdev/kit';
import { useContext, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import type { FormStore } from '../../core/fields';
import { PrivacyActionsContext } from './privacyActions';
import { SentSheet } from './SentLedger';
import { LevelReaderContext, type EffectiveLevel, type LevelReader } from './telemetryLevel';

// The Privacy & diagnostics page (plan 01 §2.3): what Omniview shares, as one choice, a note when the machine policy or the environment decides the level in
// effect, the buttons of the plan that the host can answer today (what is collected, open the diagnostics folder), and the advanced fields for a self-hosted
// endpoint folded away under it. The plan's other two buttons, what was sent and delete shared data, come with the sent ledger and the gateway's delete
// endpoint they call.

/** The setting the page leads with. */
export const LEVEL_FIELD = 'telemetry.level';

export const POLICY_LOCK = 'Set by your organization.';

/** What the host's level is called on the page: the label of its option, as the setting declares it. */
function levelLabel(form: FormStore, level: string): string {
  const option = form.field(LEVEL_FIELD)?.options?.find((candidate) => candidate.value === level);
  return typeof option?.label === 'string' && option.label !== '' ? option.label : level;
}

/** The note over the choice, when something other than the person's choice decides the level in effect; nothing when the choice is the level. */
function levelNote(
  state: EffectiveLevel | undefined,
  form: FormStore,
): { readonly title: string; readonly text: string } | undefined {
  if (state === undefined || state.source === 'settings') {
    return undefined;
  }

  const label = levelLabel(form, state.level);
  if (state.source === 'remote') {
    return {
      title: 'Paused by Omniview',
      text: `Omniview limits what it shares to ${label} for now.`,
    };
  }

  if (state.source === 'env') {
    return {
      title: 'Set for this session',
      text: `An environment variable sets what Omniview shares to ${label} until Omniview restarts.`,
    };
  }

  return state.locked
    ? {
        title: POLICY_LOCK,
        text: `Your organization's policy sets what Omniview shares to ${label}.`,
      }
    : {
        title: 'Limited by your organization',
        text: `Your organization's policy allows no more than ${label}, so Omniview shares that for now.`,
      };
}

type LevelStore = {
  state: EffectiveLevel | undefined;
  readonly listeners: Set<() => void>;
  stop: (() => void) | undefined;
  /** Counts the lifetimes of the subscription: a read belongs to the one it began in, and is dropped when the last listener left or another began since. */ lifetime: number;
};

const stores = new WeakMap<LevelReader, LevelStore>();

/** One subscription to the host per reader, shared by every part of the page that shows the level (the note over the rows, the lock on the level row). */
function storeOf(reader: LevelReader): LevelStore {
  let store = stores.get(reader);
  if (store === undefined) {
    store = { state: undefined, listeners: new Set(), stop: undefined, lifetime: 0 };
    stores.set(reader, store);
  }

  return store;
}

function follow(reader: LevelReader, store: LevelStore, listener: () => void): () => void {
  store.listeners.add(listener);
  if (store.listeners.size === 1) {
    store.lifetime += 1;
    const mine = store.lifetime;
    let heard = false;
    const tell = (next: EffectiveLevel | undefined) => {
      store.state = next;
      for (const one of store.listeners) {
        one();
      }
    };

    store.stop = reader.subscribe((next) => {
      heard = true;
      tell(next);
    });
    void reader.read().then((first) => {
      // An event that came while the first read was on its way is newer than the read.
      if (store.lifetime === mine && !heard && first !== undefined) {
        tell(first);
      }
    });
  }

  return () => {
    store.listeners.delete(listener);
    if (store.listeners.size === 0) {
      store.lifetime += 1;
      store.stop?.();
      store.stop = undefined;
      store.state = undefined;
    }
  };
}

/** Reads the level in effect, and follows it. */
function useEffectiveLevel(): EffectiveLevel | undefined {
  const reader = useContext(LevelReaderContext);
  const store = storeOf(reader);
  return useSyncExternalStore(
    (listener) => follow(reader, store, listener),
    () => store.state,
  );
}

/** The catalogue, read when the sheet opens: what Omniview may record and what each level uploads, as the host's binary carries it. */
export function CatalogSheet({ onClose }: { readonly onClose: () => void }) {
  const actions = useContext(PrivacyActionsContext);
  // Each read is an attempt; an answer that belongs to an earlier attempt, or comes after the sheet closed, is dropped.
  const [attempt, setAttempt] = useState(0);
  const [answer, setAnswer] = useState<{
    readonly attempt: number;
    readonly text: string | undefined;
  }>();
  useEffect(() => {
    let live = true;
    actions.catalog().then(
      (text) => {
        if (live) {
          setAnswer({ attempt, text });
        }
      },
      () => {
        if (live) {
          setAnswer({ attempt, text: undefined });
        }
      },
    );
    return () => {
      live = false;
    };
  }, [actions, attempt]);

  const current = answer?.attempt === attempt ? answer : undefined;
  return (
    <Sheet
      title="What’s collected"
      meta="Everything Omniview may record, and what each level shares."
      size="wide"
      icon="file-text"
      onClose={onClose}
      data-settings-part="catalog"
    >
      {current === undefined ? (
        <LoadingBody label="the telemetry catalogue" columns={1} />
      ) : current.text === undefined ? (
        <ErrorBody
          title="Couldn’t load the telemetry catalogue"
          onRetry={() => {
            setAttempt((count) => count + 1);
          }}
        />
      ) : (
        <Markdown source={current.text} label="Telemetry catalogue" />
      )}
    </Sheet>
  );
}

const FOLDER_FAILED = 'Couldn’t open the diagnostics folder.';
const OPENING = 'Wait for the diagnostics folder to open.';

/** The buttons of the page: what is collected, what has been sent, and the diagnostics folder in the file manager. */
function PrivacyButtons() {
  const actions = useContext(PrivacyActionsContext);
  const [catalog, setCatalog] = useState(false);
  const [ledger, setLedger] = useState(false);
  const [opening, setOpening] = useState(false);
  const [failed, setFailed] = useState(false);
  const active = useRef(false);

  const openFolder = () => {
    if (active.current) {
      return;
    }

    active.current = true;
    setOpening(true);
    setFailed(false);
    void actions
      .openDiagnosticsFolder()
      .catch(() => {
        setFailed(true);
      })
      .finally(() => {
        active.current = false;
        setOpening(false);
      });
  };

  return (
    <Stack gap={8} data-settings-part="privacy-actions">
      <Line gap={8}>
        <Button
          onClick={() => {
            setCatalog(true);
          }}
        >
          What’s collected
        </Button>
        <Button
          onClick={() => {
            setLedger(true);
          }}
        >
          What’s been sent
        </Button>
        <Button busy={opening} disabledReason={opening ? OPENING : undefined} onClick={openFolder}>
          Open diagnostics folder
        </Button>
      </Line>
      {failed ? (
        <Notice tone="error" live="alert">
          {FOLDER_FAILED}
        </Notice>
      ) : null}
      {ledger ? (
        <SentSheet
          onClose={() => {
            setLedger(false);
          }}
        />
      ) : null}
      {catalog ? (
        <CatalogSheet
          onClose={() => {
            setCatalog(false);
          }}
        />
      ) : null}
    </Stack>
  );
}

/** The level row is locked while the machine's policy sets it. */
export function usePrivacyRules(): { readonly disabledReason: string | undefined } {
  const state = useEffectiveLevel();
  return { disabledReason: state?.locked === true ? POLICY_LOCK : undefined };
}

/** What stands above the privacy rows: the policy file warning, the note on the level in effect, and the buttons. The rows and their groups are the generic ones. */
export function PrivacySummary({ form }: { readonly form: FormStore }) {
  const state = useEffectiveLevel();
  const note = levelNote(state, form);
  return (
    <Stack gap={12}>
      {state?.policyWarning === undefined ? null : (
        <Notice
          tone="warning"
          title="Your organization's policy file is not used"
          data-settings-part="policy-warning"
        >
          {state.policyWarning}
        </Notice>
      )}
      {note === undefined ? null : (
        <Notice tone="info" title={note.title} data-settings-part="level-note">
          {note.text}
        </Notice>
      )}
      <PrivacyButtons />
    </Stack>
  );
}
