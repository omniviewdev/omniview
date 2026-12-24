import { Button, Notice, Stack, Text } from '@omniviewdev/kit';
import { useMemo, useState, useSyncExternalStore } from 'react';
import type { PageContextV1 } from '../../../shell/core/context';
import { useHostBarItem, type HostBarSpec } from '../placements/hostItems';
import type { PageShared } from './publisher';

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
  const subjects = [record.subject, record.focus, record.panel?.subject, ...(record.selection?.subjects ?? [])];
  return [...new Set(subjects.flatMap((subject) => {
    if (subject === undefined) {
      return [];
    }

    const name = subject.label ?? (subject.kind === 'resource' ? subject.reference.address.id : undefined);
    return name === undefined ? [] : [name];
  }))];
}

function Sent({ sent }: { readonly sent: NonNullable<PageShared['sent']> }) {
  // The record is this window's own text, as it was sent.
  const record = useMemo(() => JSON.parse(sent.record) as PageContextV1, [sent.record]);
  return (
    <Stack gap={4}>
      <Text as="p" variant="caption" tone="muted">{`Last sent at ${new Date(sent.at).toLocaleTimeString()}`}</Text>
      <Text as="p" data-ov-selectable>{record.page.title}</Text>
      {namesOf(record).map((name) => <Text as="p" key={name} variant="caption" data-ov-selectable>{name}</Text>)}
      {record.selection === undefined ? null : <Text as="p" variant="caption" tone="muted">{`${String(record.selection.count)} selected`}</Text>}
    </Stack>
  );
}

export function SharingPanel({ shared, stop, change }: Actions & { readonly shared: PageShared }) {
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
      <Text as="p">{shared.sharing === 'selection' ? 'Agents can be told the page you have open and what you have selected on it.' : 'Agents can be told the page you have open.'}</Text>
      {shared.sent === undefined ? <Text as="p" variant="caption" tone="muted">This window has sent nothing yet.</Text> : <Sent sent={shared.sent} />}
      <Text as="p" variant="caption" tone="muted">This is what this window sent, not what an agent may see.</Text>
      {failed ? <Notice tone="error" live="alert">Couldn’t stop sharing.</Notice> : null}
      <Button size="row" disabledReason={stopping ? 'Stopping.' : undefined} onClick={() => {
        void press();
      }}>Stop sharing</Button>
      <Button size="row" onClick={change}>Change</Button>
    </Stack>
  );
}

function Popover({ store, ...actions }: Actions & { readonly store: SharedStore }) {
  const shared = useSyncExternalStore(store.subscribe, store.getSnapshot);
  return shared === undefined ? null : <SharingPanel shared={shared} {...actions} />;
}

/** The item itself. `stop` and `change` are stable for the life of the window. */
export function SharingItem({ store, stop, change }: Actions & { readonly store: SharedStore }) {
  const sharing = useSyncExternalStore(store.subscribe, store.getSnapshot)?.sharing;
  const content = useMemo(() => <Popover store={store} stop={stop} change={change} />, [store, stop, change]);
  const spec = useMemo((): HostBarSpec | undefined => (sharing === undefined ? undefined : {
    id: 'host/agent-context',
    point: 'status-bar',
    label: 'Shared with agents',
    face: { icon: 'eye', text: sharing === 'selection' ? 'Sharing selection' : 'Sharing page', tip: 'Shared with agents' },
    press: { kind: 'popover', content },
  }), [sharing, content]);
  useHostBarItem(spec);
  return null;
}
