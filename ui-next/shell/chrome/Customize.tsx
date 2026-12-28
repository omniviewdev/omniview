import { ChooserPanel } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { ChromeBar } from './types';

/**
 * The list of Customize layout: the kit's chooser panel over the bar's items, each with a switch and a handle. It reads the bar's arrangement as the host keeps it (the offers there are now, the ones the person hid included, and the host's own items) and
 * says the whole next layout back, once for each change; while the choices cannot be kept it lists the items and changes nothing, and says why. It is drawn only while it is open, so a closed list costs the bar nothing.
 */
export function Customize({ bar }: { readonly bar: ChromeBar }) {
  const { subscribe, getSnapshot, write } = bar.arrangement;
  const choices = useSyncExternalStore(subscribe, getSnapshot);
  return (
    <ChooserPanel
      label="Customize layout"
      columns={choices.items}
      layout={choices.layout}
      onLayoutChange={write}
      disabledReason={choices.unwritable}
      noun="items"
    />
  );
}
