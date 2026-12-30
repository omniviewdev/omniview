import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { fadeOut } from './fadeOut';

const pictures = () => [...document.querySelectorAll<HTMLElement>('[data-ov-leaving]')];
let end: () => void;

beforeEach(() => {
  document.documentElement.style.setProperty('--ov-duration-exit', '120ms');
  const animate = () => ({ finished: new Promise<void>((resolve) => (end = resolve)) });
  Object.assign(HTMLElement.prototype, { animate, showPopover: () => undefined });
});

afterEach(() => {
  document.documentElement.removeAttribute('style');
  document.body.replaceChildren();
  Reflect.deleteProperty(HTMLElement.prototype, 'animate');
  Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
});

function menu(): HTMLElement {
  const layer = document.createElement('div');
  layer.id = 'menu';
  layer.setAttribute('role', 'menu');
  layer.setAttribute('data-ov-menu-popup', '');
  layer.innerHTML = '<button id="row">Delete</button>';
  document.body.append(layer);
  return layer;
}

it('leaves a picture that nothing takes for an open menu, until it has faded', async () => {
  const layer = menu();
  fadeOut(layer);
  layer.remove();
  await Promise.resolve();
  const [picture] = pictures();
  expect(picture?.textContent).toBe('Delete');
  expect(picture?.inert).toBe(true);
  expect(document.querySelector('[role="menu"], [data-ov-menu-popup], #menu, #row')).toBeNull();
  end();
  await vi.waitFor(() => {
    expect(pictures()).toHaveLength(0);
  });
});

it('leaves none where motion is reduced, of a layer that stays, or of one that goes beside its menu', async () => {
  const staying = menu();
  fadeOut(staying);
  const flyout = menu();
  fadeOut(flyout, staying);
  flyout.remove();
  await Promise.resolve();
  expect(pictures()).toHaveLength(0);

  document.documentElement.style.setProperty('--ov-duration-exit', '0ms');
  fadeOut(staying);
  staying.remove();
  await Promise.resolve();
  expect(pictures()).toHaveLength(0);
});
