import { Icon, Popover, tip } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import { CAPTURE_GLYPHS, labelOf, stateOf, type WkPerfFace } from './status';
import type { WkPerfStore } from './store';
import { WkPerfPanel } from './WkPerfPanel';

// The window's sign that it is a profiling build and what its recorder is doing (docs/development-wkperf.md), for the status bar's slot of host items. Host only, and only in the profiling build: `wkperfStatusItem` (wkperf.tsx) is
// what puts it in the bar. It says it in glyphs and numbers, and names itself for assistive technology and the tip: no sentence is drawn.

/**
 * The face: the glyph of what is captured (the profiler's while nothing is), a mark when the recorder lost something, the programs attached as a count. Nothing in it moves: a glyph that turned would be drawn again by the
 * compositor for as long as a capture runs, in the window that is being profiled.
 */
function Face({ face }: { readonly face: WkPerfFace }) {
  const captured = [...new Set(face.captures)];
  return (
    <>
      {captured.length === 0 ? <Icon name="activity" /> : captured.map((kind) => <Icon key={kind} name={CAPTURE_GLYPHS[kind]} />)}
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
 * the host measures every second. A host launched with no recorder (the overhead control) has the stopped glyph and no panel; with one, the item opens the detail. The trigger is named "Profiling" and says its state as its
 * description; the tip has both.
 */
export function WkPerfIndicator({ store }: { readonly store: WkPerfStore }) {
  const face = useSyncExternalStore(store.face.subscribe, store.face.getSnapshot);
  const label = labelOf(face);
  if (face.state === 'off') {
    return (
      <span role="img" aria-label={label} tabIndex={0} {...tip(label)} data-wkperf-part="indicator">
        <Icon name="power-off" />
      </span>
    );
  }

  return (
    <Popover label="Profiling" description={stateOf(face)} align="end" width="wide" face={<Face face={face} />} {...tip(label)} data-wkperf-part="indicator">
      <WkPerfPanel store={store} />
    </Popover>
  );
}
