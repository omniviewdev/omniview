// A monochrome picture of the window's visual store, drawn by the kit (a tile, a graph node), in WebKit and Chromium: the picture is asked for once, and every tile drawn after the store has it paints it at once. The server
// answers the first request and holds every later one, so a part that asks for it in another mode than the CSS mask does (WebKit then drops the mask's copy) is blank and fails. It builds its own fixture. The approval window, at its native width, leaves the long name of a connection to be read beside its tile.

export const units = [
  {
    id: 'mask-picture',
    name: 'Probe that a monochrome picture is never blank again',
    script: 'ui-next/shell/probes/mask-picture-probe.mjs',
    seconds: 15,
  },
];
