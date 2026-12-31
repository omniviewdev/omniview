const script = 'ui-next/shell/probes/frame-probe.mjs';
const rows = 'ui-next/shell/probes/strip-geometry-probe.mjs';
const presses = 'ui-next/shell/probes/double-press-probe.mjs';
const onWindows = 'ui-next/shell/probes/windows-frame-probe.mjs';

export const units = [
  {
    id: 'frame',
    name: 'Probe that the tab on screen is one shape with its page in the new frame, wherever it stands in the strip, in WebKit and Chromium',
    script,
    seconds: 130,
  },
  {
    id: 'frame-controls',
    name: 'Detect a tab with a round foot and one whose curves are cut',
    script,
    controls: ['round-foot', 'cut-foot', 'open-room'],
    env: { ENGINES: 'webkit' },
    plants: 'page',
    seconds: 140,
  },
  {
    id: 'frame-rows',
    name: 'Probe the room, the drag and the motion of the two rows of the window, and what closes the list of the header cell, in WebKit and Chromium',
    script: rows,
    seconds: 200,
  },
  {
    id: 'frame-rows-controls',
    name: 'Detect tabs without room, one that shrinks as it is dragged and one part that moves at a pace of its own',
    script: rows,
    controls: ['no-room', 'copy', 'two-speeds'],
    env: { ENGINES: 'webkit' },
    plants: 'page',
    seconds: 240,
  },
  {
    id: 'double-press',
    name: 'Probe that the second press of a double press never acts on what the first one drew, in WebKit and Chromium',
    script: presses,
    seconds: 40,
  },
  {
    id: 'double-press-controls',
    name: 'Detect a second press that reaches what the first one drew',
    script: presses,
    controls: ['unheard'],
    plants: 'page',
    seconds: 40,
  },
  {
    id: 'frame-windows',
    name: 'Probe that the window without a title bar on Windows is moved by both rows, and closed by its own buttons over a dialog too',
    script: onWindows,
    seconds: 40,
  },
  {
    id: 'frame-windows-controls',
    name: 'Detect a row of tabs that does not move the window',
    script: onWindows,
    controls: ['dead-row'],
    plants: 'page',
    seconds: 40,
  },
];
