import { useCallback, useEffect, useState } from 'react';
import type { NoticesStore } from '../../../shell';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import type { PageContextSource } from '../context';
import { publishPageContext, type PageShared, type PageSharingHost } from './publisher';
import { SharingItem, type SharedStore } from './SharingItem';
import { watchSharingNotice, type SharingServer } from './sharingNotice';

// The window's part of page context for agents: it sends the record of the page on screen, says on the status bar that it does, and in the main window asks a person who has not been asked.

/** The host's two services of it, which only a window the host made has. */
export type PageSharingClient = { readonly host: PageSharingHost; readonly server: SharingServer };

export type PageSharingProps = {
  readonly source: Pick<PageContextSource, 'get' | 'subscribe'>;
  readonly client: PageSharingClient;
  readonly notices: Pick<NoticesStore, 'notify'>;
  readonly openSettings: (target: string) => void;
  /** Whether this window says the notice. Stable for the life of the window. */
  readonly isMain: () => Promise<boolean> | boolean;
};

function createSharedStore(): SharedStore & { readonly set: (next: PageShared | undefined) => void } {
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

export default function PageSharing({ source, client, notices, openSettings, isMain }: PageSharingProps) {
  const [store] = useState(createSharedStore);
  useEffect(() => publishPageContext(source, client.host, { told: store.set }), [source, client, store]);
  useEffect(() => {
    let stop: (() => void) | undefined;
    let gone = false;
    // A window that cannot say which it is asks nothing: the host shares nothing until the person is asked.
    Promise.resolve(isMain()).then(
      (main) => {
        if (main && !gone) {
          stop = watchSharingNotice(client.server, notices);
        }
      },
      () => undefined,
    );
    return () => {
      gone = true;
      stop?.();
    };
  }, [client, notices, isMain]);
  const stop = useCallback(async () => client.server.setContextSharing('off'), [client]);
  const change = useCallback(() => {
    openSettings(AGENT_ACCESS_SETTINGS_TARGET);
  }, [openSettings]);
  return <SharingItem store={store} stop={stop} change={change} />;
}
