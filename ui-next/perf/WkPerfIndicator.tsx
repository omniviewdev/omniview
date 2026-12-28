import { OFFER_ORDER } from '@omniviewdev/runtime/internal/extensions-v2';
import { useSyncExternalStore } from 'react';
import { useHostBarItem } from '../plugins/host/placements/hostItems';
import type { BarFace } from '../plugins/host/placements/itemResult';
import { CAPTURE_GLYPHS, stateOf, type WkPerfFace } from './status';
import type { WkPerfStore } from './store';
import { WkPerfPanel } from './WkPerfPanel';

// The window's sign that it is a profiling build and what its recorder is doing (docs/development-wkperf.md), as one item of the status bar. Host only, and only in the profiling build: `wkperfBarItem` (wkperf.tsx) is what puts it in the window, and
// the bar draws it as it draws every item. It says it in a glyph and a number, and names itself for assistive technology and the tip: no sentence is drawn.

/**
 * What the bar draws of the recorder: one glyph (the stopped mark when the host launched with no recorder, else the glyph of the first thing captured, else the profiler's), what it lost as the tone, the programs attached as the text and the state as the tip. Nothing in it moves: a
 * glyph that turned would be drawn again by the compositor for as long as a capture runs, in the window that is being profiled.
 */
function barFaceOf(face: WkPerfFace): BarFace<'status-bar'> {
  const [first] = face.captures;
  const shown = {
    // None attached is no text: the bar draws a caption only for words.
    text: face.clients === 0 ? '' : String(face.clients),
    icon:
      face.state === 'off' ? 'power-off' : first === undefined ? 'activity' : CAPTURE_GLYPHS[first],
    tip: stateOf(face),
  } as const;
  return face.health === 'ok' ? shown : { ...shown, tone: face.health };
}

/**
 * The state of the host's profiling, as one item of the bar, last among the others as the host's own indicators have always been, and drawn by the bar like any other: it says nothing of its own and renders nothing. It reads only the face of the store, which
 * changes when the state, the clients, the captures or the recorder's health do, so the bar is told for those and for nothing the host measures every second. A host launched with no recorder (the overhead control) has the stopped mark and no detail; with one, a
 * press opens the detail.
 */
export function WkPerfIndicator({ store }: { readonly store: WkPerfStore }) {
  const face = useSyncExternalStore(store.face.subscribe, store.face.getSnapshot);
  useHostBarItem({
    id: 'host/profiling',
    point: 'status-bar',
    label: 'Profiling',
    order: OFFER_ORDER.max,
    face: barFaceOf(face),
    press:
      face.state === 'off'
        ? undefined
        : { kind: 'popover', content: <WkPerfPanel store={store} />, width: 'wide' },
  });
  return null;
}
