import { tokenVar } from '../theme/tokenVar.ts';

/** The time a layer takes to go, in milliseconds, whichever unit the engine says it in: none where motion is reduced. */
function timeOf(element: Element): number {
  const token = tokenVar('--ov-duration-exit').slice(4, -1);
  const said = getComputedStyle(element).getPropertyValue(token).trim();
  const value = Number.parseFloat(said);
  return Number.isNaN(value) ? 0 : said.endsWith('ms') ? value : value * 1000;
}

const LAYERS: ReadonlySet<string> = new Set(['menu', 'listbox', 'dialog', 'alertdialog']);

/**
 * What floats is gone at once for the page, and its picture fades. Call it where the layer leaves (the cleanup of a layout effect, while the element is still in the document): nothing waits for the fade, and a layer that was only
 * drawn anew, or that goes with a `parent` that stays, leaves no picture. The picture is inert, has no id and no role, and is no dialog, so that nothing takes it for a layer that is open.
 */
export function fadeOut(layer: HTMLElement, parent?: Element | null): void {
  const time = timeOf(layer);
  if (time === 0 || typeof layer.animate !== 'function' || !layer.isConnected) {
    return;
  }

  const doc = layer.ownerDocument;
  const modal = layer instanceof HTMLDialogElement;
  if (modal && getComputedStyle(layer).animationName === 'none') {
    return;
  }

  const scrolled = [...layer.querySelectorAll('*')].map((element) => element.scrollTop);
  const picture = modal ? doc.createElement('div') : (layer.cloneNode(true) as HTMLElement);
  if (modal) {
    // The browser's own backdrop goes with the dialog.
    picture.className = layer.className;
    picture.setAttribute('open', '');
    picture.style.backgroundColor = tokenVar('--ov-scrim');
    picture.append(...[...layer.childNodes].map((node) => node.cloneNode(true)));
  }

  queueMicrotask(() => {
    if (layer.isConnected || parent?.isConnected === true) {
      return;
    }

    const parts = [...picture.querySelectorAll('*')];
    for (const element of [picture, ...parts]) {
      element.removeAttribute('id');
      element.removeAttribute('data-ov-menu-popup');
      if (LAYERS.has(element.getAttribute('role') ?? '')) {
        element.removeAttribute('role');
        element.removeAttribute('aria-modal');
      }
    }

    picture.inert = true;
    picture.setAttribute('aria-hidden', 'true');
    picture.setAttribute('popover', 'manual');
    picture.dataset.ovLeaving = '';
    doc.body.append(picture);
    picture.showPopover();
    parts.forEach((element, at) => {
      if (scrolled[at] !== 0) {
        element.scrollTop = scrolled[at] ?? 0;
      }
    });
    const gone = () => {
      picture.remove();
    };
    picture
      .animate([{ opacity: 1 }, { opacity: 0 }], { duration: time, fill: 'forwards' })
      .finished.then(gone, gone);
  });
}
