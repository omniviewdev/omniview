import { afterEach, describe, expect, it, vi } from 'vitest';
import { whenUsedElsewhere, whenWindowLeft } from './usedElsewhere';

const stops: Array<() => void> = [];
afterEach(() => {
  for (const stop of stops.splice(0)) {
    stop();
  }

  document.body.replaceChildren();
  vi.useRealTimers();
});

describe('what is used beside a surface', () => {
  const made = () => {
    document.body.innerHTML =
      '<div id="own"><button id="in"></button></div><button id="out"></button>';
    const away = vi.fn();
    const own = document.getElementById('own')!;
    stops.push(whenUsedElsewhere(document, (node) => own.contains(node), away));
    return away;
  };

  it('is told as a press goes down, though the page stops it there, and not for a press in the surface', () => {
    const away = made();
    const press = (id: string) =>
      document.getElementById(id)!.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    document.addEventListener(
      'pointerdown',
      (event) => {
        event.stopPropagation();
      },
      { capture: true, once: true },
    );
    press('out');
    expect(away).toHaveBeenCalledOnce();
    press('in');
    expect(away).toHaveBeenCalledOnce();
  });

  it('is told when the focus goes elsewhere, and no more once it is stopped', () => {
    const away = made();
    document.getElementById('in')!.focus();
    expect(away).not.toHaveBeenCalled();
    document.getElementById('out')!.focus();
    expect(away).toHaveBeenCalledOnce();
    stops.splice(0).forEach((stop) => {
      stop();
    });
    document.getElementById('in')!.focus();
    document.getElementById('out')!.focus();
    expect(away).toHaveBeenCalledOnce();
  });
});

describe('a window that loses the focus', () => {
  it('is told a task later, and never after it is stopped', () => {
    vi.useFakeTimers();
    const away = vi.fn();
    const stop = whenWindowLeft(window, away);
    window.dispatchEvent(new Event('blur'));
    expect(away).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(away).toHaveBeenCalledOnce();
    window.dispatchEvent(new Event('blur'));
    stop();
    vi.runAllTimers();
    expect(away).toHaveBeenCalledOnce();
  });
});
