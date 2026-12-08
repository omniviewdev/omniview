import { Icon, Popover, tip } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import { labelOf, type WkPerfFace } from './status';
import type { WkPerfStore } from './store';
import { WkPerfPanel } from './WkPerfPanel';

// The window's sign that it is a profiling build and what its recorder is doing (docs/development-wkperf.md), for the status bar's slot of host items. Host only, and only in the profiling build: `wkperfStatusItem` (wkperf.tsx) is
// what puts it in the bar. It says it in glyphs and numbers, and names itself for assistive technology and the tip: no sentence is drawn.

/** The face: the profiler's glyph, or the loader while a capture runs; a mark when the recorder lost something; the programs attached, as a count. */
function Face({ face }: { readonly face: WkPerfFace }) {
  return (
    <>
      <Icon name={face.state === 'capturing' ? 'loader-circle' : 'activity'} />
      {face.health === 'ok' ? null : <Icon name={face.health === 'error' ? 'status-error' : 'status-warning'} size={12} />}
      {face.clients === 0 ? null : (
        <>
          <Icon name="plug" size={12} />
          {face.clients}
        </>
      )}
    </>
  );
}

/**
 * The state of the host's profiling, as one item of the bar. It reads only the face of the store, which changes when the state, the clients, the captures or the recorder's health do, so the bar is drawn for those and for nothing
 * the host measures every second. A host launched with no recorder (the overhead control) has the stopped glyph and no panel; with one, the item opens the detail.
 */
export function WkPerfIndicator({ store }: { readonly store: WkPerfStore }) {
  const face = useSyncExternalStore(store.face.subscribe, store.face.getSnapshot);
  const label = labelOf(face);
  if (face.state === 'off') {
    return (
      <span role="img" aria-label={label} {...tip(label)} data-wkperf-part="indicator">
        <Icon name="circle-minus" />
      </span>
    );
  }

  return (
    <Popover label={label} align="end" width="wide" busy={face.state === 'capturing'} face={<Face face={face} />} {...tip(label)} data-wkperf-part="indicator">
      <WkPerfPanel store={store} />
    </Popover>
  );
}
