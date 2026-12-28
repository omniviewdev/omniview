import { Events } from '@wailsio/runtime';
import {
  Types,
  Unwatch,
  Watch,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/derived/resourcevisuals';
import { onEventsReconnect } from '../eventsReconnect';
import type { VisualKey } from './keys';
import { VisualStore } from './store';
import type { VisualReader } from './types';

/** The event the host tells this window's visual changes on (emitted to the calling window only). */
const TOPIC = 'resource-visuals';

/** The window's one store of resolved visuals. */
export const visualStore = new VisualStore({
  types: async () => Types(),
  watch: async (keys: readonly VisualKey[]) => Watch([...keys]),
  unwatch: async (keys: readonly VisualKey[]) => Unwatch([...keys]),
  listen: (receive) =>
    Events.On(TOPIC, (event) => {
      receive(event.data);
    }),
  onReconnect: onEventsReconnect,
});

/** The same store, read-only: what the host gives the kit's `VisualSourceProvider`, so every `ResourceGlyph` of the window reads it. */
export const visualSource: VisualReader = visualStore;
