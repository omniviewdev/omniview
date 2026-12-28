// The parts of the toast layer by the selector that finds each in the design mock and in the shell, and how a part's box is read. The notification centre's mock measurement reads with `readParts`.

/** The parts of the surface. `mock` is relative to the whole document; the mock draws its toasts as `.notify[data-surface="toast"]` in `.notify-host` in `#feedback`. */
export const PARTS = [
  { name: 'layer', mock: '#feedback', shell: '[data-notices-part="layer"]' },
  { name: 'host', mock: '.notify-host', shell: '[data-notices-part="host"]' },
  {
    name: 'toast',
    all: true,
    mock: '.notify-host > .notify[data-surface="toast"]',
    shell: '[data-notices-part="toast"]',
  },
  {
    name: 'glyph',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__glyph',
    shell: '[data-notices-part="toast"] [data-notices-part="glyph"]',
  },
  {
    name: 'glyphSvg',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__glyph svg',
    shell: '[data-notices-part="glyph"] svg',
  },
  {
    name: 'main',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__main',
    shell: '[data-notices-part="main"]',
  },
  {
    name: 'title',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__title',
    shell: '[data-notices-part="title"]',
  },
  {
    name: 'message',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__message:not(.notify__reason)',
    shell: '[data-notices-part="message"]',
  },
  {
    name: 'actions',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__actions',
    shell: '[data-notices-part="actions"]',
  },
  {
    name: 'action',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__actions button',
    shell: '[data-notices-part="actions"] button',
  },
  {
    name: 'actionSvg',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__actions button svg',
    shell: '[data-notices-part="actions"] button svg',
  },
  {
    name: 'dismiss',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__dismiss',
    shell: '[data-notices-part="dismiss"]',
  },
  {
    name: 'dismissSvg',
    all: true,
    mock: '.notify[data-surface="toast"] .notify__dismiss svg',
    shell: '[data-notices-part="dismiss"] svg',
  },
];

/**
 * The paint of the parts, exactly: which computed properties are read of which part (the first element, or the `index`-th of an `all` part). `action` 0 is the primary button of the failure scene;
 * `glyph` and `glyphSvg` 0 to 2 are the colours of the severity glyphs (the svg carries the severity colour) (the summary's, then the two newest toasts' of the cap scene). A colour is read as the engine computes it (`rgb(...)`).
 */

/** Reads every part of `parts` from the page on one `side` ('mock' or 'shell'): `{ [name]: [[x, y, w, h], ...] }` in viewport px, to 0.01, `[]` for a part that is not there. */
export function readParts(page, parts, side) {
  return page.evaluate(
    ([specs, which]) => {
      const r2 = (v) => Math.round(v * 100) / 100;
      const rect = (el) => {
        const b = el.getBoundingClientRect();
        return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
      };
      const out = {};
      for (const spec of specs) {
        const selector = which === 'mock' ? spec.mock : spec.shell;
        out[spec.name] = spec.all
          ? [...document.querySelectorAll(selector)].map(rect)
          : [document.querySelector(selector)].filter(Boolean).map(rect);
      }
      return out;
    },
    [parts, side],
  );
}
