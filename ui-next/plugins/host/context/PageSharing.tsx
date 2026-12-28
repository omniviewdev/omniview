import { useCallback, useEffect, useState } from 'react';
import type { NoticesStore } from '../../../shell';
import { hostAgentServer } from '../../../shell/settings/agentServerService';
import { isNotSaved } from '../../../shell/settings/model/failureText';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import type { PageContextSource } from './context';
import { publishPageContext, type PageShared, type PageSharingHost } from './publisher';
import { SharingItem, type SharedStore } from './SharingItem';
import { watchSharingNotice, type SharingServer } from './sharingNotice';

// The window's part of page context for agents: it sends the record of the page on screen, says on the status bar that it does, and in the main window asks a person who has not been asked.

/** The host's services of it, which only a window the host made has. `server` is the agent server's settings: the host's own where none is given, fetched with this code and not with the window's first. */
export type PageSharingClient = {
  readonly host: PageSharingHost;
  readonly server?: SharingServer | undefined;
};

export type PageSharingProps = {
  readonly source: Pick<PageContextSource, 'get' | 'subscribe'>;
  readonly client: PageSharingClient;
  readonly notices: Pick<NoticesStore, 'notify' | 'remove'>;
  readonly openSettings: (target: string) => void;
  /** Whether this window says the notice. Stable for the life of the window. */
  readonly isMain: () => Promise<boolean> | boolean;
};

function createSharedStore(): SharedStore & {
  readonly set: (next: PageShared | undefined) => void;
} {
  let shared: PageShared | undefined;
  const listeners = new Set<() => void>();
  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => shared,
    set: (next) => {
      shared = next;
      for (const listener of listeners) {
        listener();
      }
    },
  };
}

export default function PageSharing({
  source,
  client,
  notices,
  openSettings,
  isMain,
}: PageSharingProps) {
  const [store] = useState(createSharedStore);
  const server: SharingServer = client.server ?? hostAgentServer;
  useEffect(
    () => publishPageContext(source, client.host, { told: store.set }),
    [source, client, store],
  );
  useEffect(() => {
    let stop: (() => void) | undefined;
    let gone = false;
    // A window that cannot say which it is asks nothing: the host shares nothing until the person is asked.
    Promise.resolve(isMain()).then(
      (main) => {
        if (main && !gone) {
          stop = watchSharingNotice(server, notices);
        }
      },
      () => undefined,
    );
    return () => {
      gone = true;
      stop?.();
    };
  }, [server, notices, isMain]);
  const stop = useCallback(async () => {
    try {
      await server.setContextSharing('off');
    } catch (error) {
      if (!isNotSaved(error)) {
        throw error;
      }

      // It is stopped, and the item leaves with its popover: the notice is what stays.
      notices.notify({
        title: 'Sharing is stopped, but not saved',
        detail: 'A restart would undo it.',
        severity: 'warning',
        initiator: 'user',
        key: 'agent-context/unsaved',
      });
    }
  }, [server, notices]);
  const change = useCallback(() => {
    openSettings(AGENT_ACCESS_SETTINGS_TARGET);
  }, [openSettings]);
  return <SharingItem store={store} server={server} stop={stop} change={change} />;
}
