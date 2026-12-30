const script = 'packages/kit/probes/area-probe.mjs';

export const units = [
  {
    id: 'area',
    name: 'Check what a frame, a page, a group and a popup paint over two desktops, a sticky cell against an ordinary one, the edge of a group, and the curves of a tab that joins its page, in Chromium and WebKit',
    script,
    seconds: 20,
  },
  {
    id: 'area-control',
    name: 'Detect a painted sticky cell, a page with the desktop in it, a painted corner, a line under a tab and a covered edge',
    script,
    controls: ['opaque-sticky', 'clear-page', 'painted-corner', 'line-under', 'covered-edge'],
    plants: 'page',
    seconds: 60,
  },
];
