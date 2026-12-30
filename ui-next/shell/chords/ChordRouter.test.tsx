import { cleanup, fireEvent, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { boot } from '../core/tabs/testing';
import { registerChordRoute } from './router';
import { staticPanel } from '../panel/testing';
import { usePanelChords } from '../panel/usePanelChords';
import { useSettingsWindowChord } from '../settings/useSettingsChords';
import { useTabChords } from '../tabs/useTabChords';

function focusButton(container = document.body) {
  const button = document.createElement('button');
  container.append(button);
  button.focus();
  return button;
}

function tabs(platform = 'MacIntel') {
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
  const fixture = boot({ home: false });
  fixture.openAll(['first', 'second']);
  return fixture;
}

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('window chord routing', () => {
  it('adds one keydown listener per phase for all ten routes together, four at most', () => {
    const added: string[] = [];
    for (const [name, target] of [
      ['window', window],
      ['document', document],
    ] as const) {
      const real = target.addEventListener.bind(target);
      vi.spyOn(target, 'addEventListener').mockImplementation(
        (
          type: string,
          listener: EventListenerOrEventListenerObject,
          options?: boolean | AddEventListenerOptions,
        ) => {
          if (type === 'keydown') {
            added.push(
              `${name}:${options === true || (typeof options === 'object' && options.capture === true) ? 'capture' : 'bubble'}`,
            );
          }

          real(type, listener, options);
        },
      );
    }

    const routes = [
      'terminal-clear',
      'settings',
      'palette',
      'slots',
      'panel',
      'regions',
      'tabs',
      'settings-window',
      'slots-escape',
      'actions',
    ] as const;
    const stops = routes.map((route) => registerChordRoute(window, route, () => undefined));
    expect(added.length).toBeLessThanOrEqual(4);
    expect(new Set(added).size).toBe(added.length);
    for (const stop of stops) {
      stop();
    }
  });

  it('lets the panel own Close Session ahead of Close Tab, even with no session', () => {
    const fixture = tabs();
    const panel = staticPanel();
    renderHook(() => {
      useTabChords(fixture.store, undefined);
      usePanelChords(panel.store);
    });
    const region = document.createElement('section');
    region.setAttribute('data-shell-region', 'panel');
    document.body.append(region);
    const inside = focusButton(region);
    const close = { code: 'KeyW', key: 'w', metaKey: true };
    expect(fireEvent.keyDown(inside, close)).toBe(false);
    expect(fixture.ids()).toHaveLength(2);

    const outside = focusButton();
    outside.addEventListener(
      'keydown',
      (event) => {
        event.preventDefault();
      },
      { once: true },
    );
    fireEvent.keyDown(outside, close);
    expect(fixture.ids()).toHaveLength(2);
    fireEvent.keyDown(outside, close);
    expect(fixture.ids()).toHaveLength(1);
  });

  it('starts a terminal for Command T in the panel, and opens a tab anywhere else, once for a key that is held', () => {
    vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
    const fixture = tabs();
    const panel = staticPanel();
    const terminal = vi.fn();
    const tab = vi.fn();
    renderHook(() => {
      useTabChords(fixture.store, undefined, tab);
      usePanelChords(panel.store, terminal);
    });
    const region = document.createElement('section');
    region.setAttribute('data-shell-region', 'panel');
    document.body.append(region);
    const chord = { code: 'KeyT', key: 't', metaKey: true };
    const inside = focusButton(region);
    expect(fireEvent.keyDown(inside, chord)).toBe(false);
    fireEvent.keyDown(inside, { ...chord, repeat: true });
    expect([terminal.mock.calls.length, tab.mock.calls.length]).toEqual([1, 0]);

    const input = document.createElement('input');
    document.body.append(input);
    input.focus();
    expect(fireEvent.keyDown(input, chord)).toBe(false);
    fireEvent.keyDown(input, { ...chord, repeat: true });
    expect([terminal.mock.calls.length, tab.mock.calls.length]).toEqual([1, 1]);
  });

  it('toggles the sidebar from a page control and from a text input, and not under a dialog', () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const panel = staticPanel();
    renderHook(() => {
      usePanelChords(panel.store);
    });
    const collapsed = (): boolean => panel.store.getSnapshot().sidebar.collapsed;
    const toggle = { code: 'KeyB', key: 'b', metaKey: true };
    expect(fireEvent.keyDown(focusButton(), toggle)).toBe(false);
    expect(collapsed()).toBe(true);

    const input = document.createElement('input');
    document.body.append(input);
    input.focus();
    expect(fireEvent.keyDown(input, toggle)).toBe(false);
    expect(collapsed()).toBe(false);

    const modal = document.createElement('dialog');
    modal.open = true;
    document.body.append(modal);
    expect(fireEvent.keyDown(focusButton(modal), toggle)).toBe(true);
    expect(collapsed()).toBe(false);
  });

  it('leaves the native New Terminal accelerator alone on Windows and Linux', () => {
    const fixture = tabs('Win32');
    vi.stubGlobal('chrome', { webview: { postMessage: vi.fn() } });
    fixture.store.close();
    renderHook(() => {
      useTabChords(fixture.store, undefined);
    });
    const target = focusButton();
    const reopen = { code: 'KeyT', key: 'T', ctrlKey: true, shiftKey: true };
    expect(fireEvent.keyDown(target, reopen)).toBe(true);
    expect(fixture.ids()).toHaveLength(1);
    fireEvent.keyDown(target, { ...reopen, altKey: true });
    expect(fixture.ids()).toHaveLength(2);
  });

  it('gives Settings shortcut capture and nested dialogs the keyboard before window close', () => {
    const close = vi.fn();
    renderHook(() => {
      useSettingsWindowChord(close, true);
    });
    const field = focusButton();
    field.setAttribute('data-shell-chord-capture', '');
    const escape = { code: 'Escape', key: 'Escape' };
    expect(fireEvent.keyDown(field, escape)).toBe(true);
    field.removeAttribute('data-shell-chord-capture');
    fireEvent.keyDown(field, { ...escape, keyCode: 229 });
    const modal = document.createElement('dialog');
    modal.open = true;
    document.body.append(modal);
    expect(fireEvent.keyDown(focusButton(modal), escape)).toBe(true);
    expect(close).not.toHaveBeenCalled();
    modal.remove();
    fireEvent.keyDown(field, escape);
    expect(close).toHaveBeenCalledOnce();
  });
});
