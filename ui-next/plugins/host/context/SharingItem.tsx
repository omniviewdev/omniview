import { Button, Notice, Stack, Text, timeText } from '@omniviewdev/kit';
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { PageContextV1 } from '../../../shell/core/context';
import { useHostBarItem, type HostBarSpec } from '../../../shell/chrome/hostItems';
import type { PageShared } from './publisher';
import type { SharingServer } from './sharingNotice';

// The status item of what is shared with agents, there only while something is: what this window sent, one press to stop, and the way to the setting. It says what was sent, not what an agent may see.

export type SharedStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => PageShared | undefined;
};

type Actions = {
  /** Turns sharing off; the item leaves when the host says it is. */
  readonly stop: () => Promise<void>;
  /** Shows the setting. */
  readonly change: () => void;
};

/** The names of what the record is about, as a person reads them: a label, or the id of what has none. */
function namesOf(record: PageContextV1): readonly string[] {
  const subjects = [
    record.subject,
    record.focus,
    record.panel?.subject,
    ...(record.selection?.subjects ?? []),
  ];
  return [
    ...new Set(
      subjects.flatMap((subject) => {
        if (subject === undefined) {
          return [];
        }

        const name =
          subject.label ?? (subject.kind === 'resource' ? subject.reference.address.id : undefined);
        return name === undefined ? [] : [name];
      }),
    ),
  ];
}

function Sent({ sent }: { readonly sent: NonNullable<PageShared['sent']> }) {
  // The record is this window's own text, as it was sent.
  const record = useMemo(() => JSON.parse(sent.record) as PageContextV1, [sent.record]);
  return (
    <Stack gap={4}>
      <Text
        as="p"
        variant="caption"
        tone="muted"
      >{`Last given to Omniview at ${timeText(new Date(sent.at).getTime(), 'clock')}`}</Text>
      <Text as="p" data-ov-selectable>
        {record.page.title}
      </Text>
      {namesOf(record).map((name) => (
        <Text as="p" key={name} variant="caption" data-ov-selectable>
          {name}
        </Text>
      ))}
      {record.selection === undefined ? null : (
        <Text
          as="p"
          variant="caption"
          tone="muted"
        >{`${String(record.selection.count)} selected`}</Text>
      )}
    </Stack>
  );
}

export function SharingPanel({
  shared,
  listening = true,
  stop,
  change,
}: Actions & { readonly shared: PageShared; readonly listening?: boolean }) {
  const [stopping, setStopping] = useState(false);
  const [failed, setFailed] = useState(false);
  const press = async (): Promise<void> => {
    setStopping(true);
    setFailed(false);
    try {
      await stop();
    } catch {
      setFailed(true);
    } finally {
      setStopping(false);
    }
  };

  return (
    <Stack gap={8}>
      <Text as="p">
        {shared.sharing === 'selection'
          ? 'Agents can be told the page you have open and what you have selected on it.'
          : 'Agents can be told the page you have open.'}
      </Text>
      {listening ? null : (
        <Notice tone="warning">
          The agent server is not listening, so nothing can be read now.
        </Notice>
      )}
      {shared.sent === undefined ? (
        <Text as="p" variant="caption" tone="muted">
          This window has sent nothing yet.
        </Text>
      ) : (
        <Sent sent={shared.sent} />
      )}
      {shared.sent === undefined ? null : (
        <Text as="p" variant="caption" tone="muted">
          Among other details, this is what this window sent, not what an agent may see.
        </Text>
      )}
      <Text as="p" variant="caption" tone="muted">
        Stopping does not take back what an agent has already read.
      </Text>
      {failed ? (
        <Notice tone="error" live="alert">
          Couldn’t stop sharing.
        </Notice>
      ) : null}
      <Button
        size="row"
        disabledReason={stopping ? 'Stopping.' : undefined}
        onClick={() => {
          void press();
        }}
      >
        Stop sharing
      </Button>
      <Button size="row" onClick={change}>
        Change
      </Button>
    </Stack>
  );
}

type Server = Pick<SharingServer, 'read' | 'onChanged'>;

/** Whether the agent server listens: true until the host has said otherwise. */
function useListening(server: Server): boolean {
  const [listening, setListening] = useState(true);
  useEffect(() => {
    let reads = 0;
    const look = (): void => {
      const read = ++reads;
      server.read().then(
        ({ running }) => {
          // Only the latest read speaks.
          if (read === reads) {
            setListening(running);
          }
        },
        () => undefined,
      );
    };

    const stop = server.onChanged(look);
    look();
    return () => {
      reads += 1;
      stop();
    };
  }, [server]);
  return listening;
}

function Popover({
  store,
  server,
  ...actions
}: Actions & { readonly store: SharedStore; readonly server: Server }) {
  const shared = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const listening = useListening(server);
  return shared === undefined ? null : (
    <SharingPanel shared={shared} listening={listening} {...actions} />
  );
}

const ITEM = 'host/agent-context';

/** The item is about to leave: where the focus is in it, it goes to the next control of the status bar, or the one before, and not to the page's body. The bar does so only for a neighbour in the item's own group. */
function passFocus(): void {
  const slot = document.activeElement?.closest(`[data-bar-item="${ITEM}"]`);
  if (slot === null || slot === undefined) {
    return;
  }

  const controls = [
    ...(slot
      .closest('[data-shell-region]')
      ?.querySelectorAll<HTMLElement>('button, [data-roving-item]') ?? []),
  ];
  const at = controls.findIndex((control) => slot.contains(control));
  const beside = [...controls.slice(at), ...controls.slice(0, at).reverse()].find(
    (control) => !slot.contains(control),
  );
  beside?.focus({ preventScroll: true });
}

/** The item itself. `server`, `stop` and `change` are stable for the life of the window. */
export function SharingItem({
  store,
  server,
  stop,
  change,
}: Actions & { readonly store: SharedStore; readonly server: Server }) {
  const sharing = useSyncExternalStore(store.subscribe, store.getSnapshot)?.sharing;
  // The store's word comes before anything is drawn anew, so the item and what has the focus in it are still there.
  useEffect(
    () =>
      store.subscribe(() => {
        if (store.getSnapshot() === undefined) {
          passFocus();
        }
      }),
    [store],
  );
  const content = useMemo(
    () => <Popover store={store} server={server} stop={stop} change={change} />,
    [store, server, stop, change],
  );
  const spec = useMemo(
    (): HostBarSpec | undefined =>
      sharing === undefined
        ? undefined
        : {
            id: ITEM,
            point: 'status-bar',
            // The name says the level in the words the item shows, for a screen reader and for voice control.
            label:
              sharing === 'selection'
                ? 'Sharing selection with agents'
                : 'Sharing page with agents',
            face: {
              icon: 'eye',
              text: sharing === 'selection' ? 'Sharing selection' : 'Sharing page',
              tip: 'Shared with agents',
            },
            press: { kind: 'popover', content },
          },
    [sharing, content],
  );
  useHostBarItem(spec);
  return null;
}
