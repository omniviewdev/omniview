import { act, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { layerOf, mount, teardown, toastsOf } from './testing';

// Toasts are 40 px high here, one above the other from the bottom: jsdom has no layout of its own.
function lay(): void {
  document.elementsFromPoint = () => [];
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: HTMLElement,
  ) {
    const all = toastsOf().sort(
      (a, b) =>
        Number(a.closest<HTMLElement>('[data-late]') !== null ? 0 : 1) -
        Number(b.closest<HTMLElement>('[data-late]') !== null ? 0 : 1),
    );
    return new DOMRect(0, 600 - (all.length - all.indexOf(this)) * 48, 400, 40);
  });
}

afterEach(() => {
  teardown();
  Reflect.deleteProperty(document, 'elementsFromPoint');
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const press = (name: string) => {
  const button = screen.getByRole('button', { name });
  fireEvent.pointerDown(button);
  fireEvent.click(button, { detail: 1 });
};

const titles = () =>
  toastsOf().map((toast) => toast.querySelector('[data-notices-part="title"]')?.textContent);

describe('a press in the stack', () => {
  it('does nothing on a toast that has just come where another stood, and counts once it stands still', async () => {
    vi.useFakeTimers({ toFake: ['performance'] });
    lay();
    const m = mount();
    const tell = async (title: string) => {
      act(() => {
        m.f.store.notify({ title });
      });
      await m.flush();
    };

    await tell('One');
    vi.advanceTimersByTime(1000);
    await tell('Two');
    press('Dismiss: Two');
    press('Dismiss: One');
    await m.flush();
    expect(titles()).toEqual(['One', 'Two']);
    vi.advanceTimersByTime(1000);
    press('Dismiss: Two');
    await m.flush();
    expect(titles()).toEqual(['One']);
  });

  it('counts at once by the keys', async () => {
    lay();
    const m = mount();
    act(() => {
      m.f.store.notify({ title: 'One' });
    });
    await m.flush();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss: One' }), { detail: 0 });
    await m.flush();
    expect(titles()).toEqual([]);
  });

  it('puts what comes above what stands while the pointer is there', async () => {
    const m = mount();
    act(() => {
      m.f.store.notify({ title: 'One' });
    });
    await m.flush();
    const layer = layerOf();
    const matches = layer.matches.bind(layer);
    vi.spyOn(layer, 'matches').mockImplementation(
      (selector) => selector === ':hover' || matches(selector),
    );
    act(() => {
      m.f.store.notify({ title: 'Two' });
    });
    await m.flush();
    const [one, two] = toastsOf();
    expect([one.closest('[data-late]') !== null, two.closest('[data-late]') !== null]).toEqual([
      false,
      true,
    ]);
    fireEvent.pointerOut(one, { relatedTarget: document.body });
    expect(document.querySelector('[data-late]')).toBeNull();
  });
});
