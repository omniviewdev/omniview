// The person's choice of how live metrics are (`general.live_metrics`), as the window applies it: everything it draws reads under the choice, and the header of a page that reads live values offers it.
import { PageLiveProvider, type PageLiveChoice } from '@omniviewdev/kit';
import { LiveSignalsScope, type LiveCadence } from '@omniviewdev/runtime';
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from 'react';
import { createHostValue } from '../settings/hostValue';
import { HOST_SCOPE, type HostCategory, type SettingsClient } from '../settings/model/types';

const OPTIONS: PageLiveChoice['options'] = [
  { id: 'normal', label: 'Normal', face: 'Live' },
  { id: 'slower', label: 'Slower', face: 'Slower' },
  { id: 'off', label: 'Off', face: 'Off' },
];

function cadenceOf(category: HostCategory | undefined): LiveCadence {
  const held = category?.settings.live_metrics?.value;
  return held === 'slower' || held === 'off' ? held : 'normal';
}

export type LiveSetting = {
  readonly get: () => LiveCadence;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows the host until the answered function is called. */
  readonly start: () => () => void;
  /** Takes the person's choice at once and commits it; a commit the host refuses gives the choice back. */
  readonly set: (cadence: LiveCadence) => void;
};

export function createLiveSetting(load: () => Promise<SettingsClient> = async () => import('../settings/runtime').then(({ runtimeClient }) => runtimeClient())): LiveSetting {
  let cadence: LiveCadence = 'normal';
  const listeners = new Set<() => void>();
  const say = (next: LiveCadence): void => {
    if (next !== cadence) {
      cadence = next;
      for (const listener of listeners) {
        listener();
      }
    }
  };

  const followed = createHostValue({
    category: 'general',
    client: load,
    read: (category) => {
      // Before the host has answered there is no category, and what holds stays.
      if (category !== undefined) {
        say(cadenceOf(category));
      }

      return cadence;
    },
  });
  return {
    get: () => cadence,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    start: followed.start,
    set: (next) => {
      const before = cadence;
      say(next);
      void load()
        .then(async (settings) => settings.commit(HOST_SCOPE, { 'general.live_metrics': next }))
        .catch((error: unknown) => {
          say(before);
          console.warn('[settings] the live metrics choice could not be saved', error);
        });
    },
  };
}

const windowSetting = createLiveSetting();

/** The whole window reads under the choice: a view outside a page as well. */
export function WindowLiveMetrics({ setting = windowSetting, children }: { readonly setting?: LiveSetting; readonly children?: ReactNode }) {
  useEffect(() => setting.start(), [setting]);
  const cadence = useSyncExternalStore(setting.subscribe, setting.get);
  return <LiveSignalsScope cadence={cadence}>{children}</LiveSignalsScope>;
}

/** One tab's page: its header offers the choice while the page reads live values. */
export function PageLiveMetrics({ setting = windowSetting, children }: { readonly setting?: LiveSetting; readonly children?: ReactNode }) {
  const cadence = useSyncExternalStore(setting.subscribe, setting.get);
  const [readers, setReaders] = useState(0);
  const onReading = useCallback(() => {
    setReaders((count) => count + 1);
    return () => {
      setReaders((count) => count - 1);
    };
  }, []);
  const reads = readers > 0;
  const [asked, setAsked] = useState(0);
  const choice = useMemo((): PageLiveChoice | undefined => (reads ? { label: 'Live metrics', value: cadence, options: OPTIONS, onChange: (id) => {
    setting.set(id as LiveCadence);
  }, onRefresh: () => {
    setAsked((count) => count + 1);
  } } : undefined), [reads, cadence, setting]);
  return (
    <LiveSignalsScope cadence={cadence} asked={asked} onReading={onReading}>
      <PageLiveProvider choice={choice}>{children}</PageLiveProvider>
    </LiveSignalsScope>
  );
}
