// What the new tree's tests need of the browser that jsdom does not have. The kit's hosts (the one tooltip and the one hover card of the window) are popover elements and throw in an engine without
// the Popover API; the shell mounts the hover card with every panel, so every test that draws a shell with one needs these two methods. A stand-in that only marks the element, never a layout:
// what a popover does in a real engine is the probes' to prove, not jsdom's.
//
// The same for the keyboard: user-event's default map has no function keys, so `{F6}` is typed as a key whose code is "Unknown", which no keyboard sends, and the window's chords are read by the physical key (`shell/core/keymap`). A row for each
// of F1 to F24 makes `{F6}` what a keyboard sends.
import { defaultKeyMap } from '@testing-library/user-event/dist/esm/keyboard/keyMap.js';

for (let n = 1; n <= 24; n += 1) {
  defaultKeyMap.push({ code: `F${String(n)}`, key: `F${String(n)}` });
}

if (typeof HTMLElement.prototype.showPopover !== 'function') {
  HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
    this.setAttribute('data-test-popover-open', '');
  };

  HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
    this.removeAttribute('data-test-popover-open');
  };
}
