import { act, cleanup, fireEvent, render, screen as page } from '@testing-library/react';
import { BodyFrame } from '../../testing';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, HOST } from '../../../core/panel';
import type { TerminalTarget } from '../feed';
import { createScreenReaderChoice } from '../screenReader';
import { fakeEngineLoader, fakeTerminalFeed, type FakeEngine } from '../testing';
import { TerminalBody } from '../TerminalBody';
import { createTerminalSessions, type TerminalSessions } from '../TerminalSessions';
import { TERMINAL_TOOL } from '../tool';
import { ACCESSIBLE_VIEW_LABEL } from './words';

// The accessible scrollback view in the body of a terminal session (#698 item 18): the real body, registry and screen over a fake emulator (what the real emulator holds is `scrollbackText.test.ts`'s, and what a real
// browser does with the view is the probe's). What is checked is the joining: the chord and the command open a read only text view of the buffer with the cursor at its end, Escape gives the keyboard back to the emulator,
// the text is taken again at each opening, and the opening is one read of the buffer whatever its size.

type Rig = {
  readonly engine: FakeEngine;
  readonly sessions: TerminalSessions;
  readonly id: string;
};

let counter = 0;

async function mount(): Promise<Rig> {
  counter = 0;
  const store = createPanelStore({ now: () => 1_000, newId: () => `s${String(++counter)}` });
  store.registerTool(TERMINAL_TOOL);
  const sessions = createTerminalSessions(store, { newId: () => `term-${String(++counter)}` });
  sessions.attach();
  const feed = fakeTerminalFeed({ state: 'running' });
  const loader = fakeEngineLoader();
  const target: TerminalTarget = { plugin: HOST, id: 'local', title: 'Terminal', open: () => feed };
  const id = sessions.open(target, { focus: false })?.id ?? '';
  const session = store.getSnapshot().sessions[id];
  if (session === undefined) {
    throw new Error('the session was not opened');
  }

  render(
    <TerminalBody
      sessions={sessions}
      session={session}
      visible
      load={loader.load}
      screenReader={createScreenReaderChoice()}
    />,
    { wrapper: BodyFrame },
  );
  await flush();
  const engine = loader.engines[0];
  if (engine === undefined) {
    throw new Error('the emulator was not made');
  }

  return { engine, sessions, id };
}

beforeEach(() => {
  vi.useFakeTimers({
    toFake: ['requestAnimationFrame', 'cancelAnimationFrame', 'setTimeout', 'clearTimeout'],
  });
  document.documentElement.removeAttribute('data-ov-theme');
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const flush = async () => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
};

const view = (): HTMLTextAreaElement | null =>
  page.queryByRole<HTMLTextAreaElement>('textbox', { name: ACCESSIBLE_VIEW_LABEL });

const ALT_F2 = { key: 'F2', code: 'F2', altKey: true } as const;

function press(engine: FakeEngine, init: Parameters<FakeEngine['key']>[0]) {
  let answer: ReturnType<FakeEngine['key']> | undefined;
  act(() => {
    answer = engine.key(init);
  });
  if (answer === undefined) {
    throw new Error('the key was not answered');
  }

  return answer;
}

/** What the program printed: the emulator holds it and the view can read it. */
function print(engine: FakeEngine, text: string) {
  act(() => {
    engine.write(text);
  });
}

describe('the accessible scrollback view', () => {
  it('holds the buffer as plain text, a line to a row of the buffer, with the blank end of each line and the blank rows below cut, and the cursor at its end', async () => {
    const { engine } = await mount();
    print(engine, 'first   \r\n\r\nsecond  \r\n\r\n\r\n');
    expect(view()).toBeNull();
    press(engine, ALT_F2);
    await flush();
    const text = view();
    expect(text).toBeInTheDocument();
    expect(text?.value).toBe('first\n\nsecond');
    expect(text?.selectionStart).toBe('first\n\nsecond'.length);
    expect(text?.selectionEnd).toBe('first\n\nsecond'.length);
  });

  it('is read only: the field refuses text, and says so to a screen reader', async () => {
    const { engine } = await mount();
    print(engine, 'output\r\n');
    press(engine, ALT_F2);
    await flush();
    const text = view();
    expect(text).toHaveProperty('readOnly', true);
    // A read only field takes no input event: the browser never makes one, and a script that does leaves the text as it was.
    fireEvent.keyDown(text as HTMLElement, { key: 'x', code: 'KeyX' });
    expect(text?.value).toBe('output');
    expect(text).toHaveAccessibleDescription(/read only/i);
  });

  it('gives the keyboard to the view when it opens, and Escape closes it and gives the keyboard back to the emulator without letting the window see the key', async () => {
    const { engine } = await mount();
    print(engine, 'output\r\n');
    press(engine, ALT_F2);
    await flush();
    expect(document.activeElement).toBe(view());
    const seen = vi.fn();
    window.addEventListener('keydown', seen);
    const focuses = engine.focuses();
    fireEvent.keyDown(view() as HTMLElement, { key: 'Escape', code: 'Escape' });
    await flush();
    window.removeEventListener('keydown', seen);
    expect(view()).toBeNull();
    expect(engine.focuses()).toBe(focuses + 1);
    expect(seen).not.toHaveBeenCalled();
  });

  it("opens by the chord, and the chord is the emulator's own key: stopped, never sent to the shell, and F2 without Alt is the shell's", async () => {
    const { engine } = await mount();
    const plain = press(engine, { key: 'F2', code: 'F2' });
    expect(plain).toEqual({ handled: true, defaultPrevented: false });
    expect(view()).toBeNull();
    const chord = press(engine, ALT_F2);
    expect(chord).toEqual({ handled: false, defaultPrevented: true });
    await flush();
    expect(view()).toBeInTheDocument();
  });

  it("opens by the command: the registry's request is taken once, by the body that shows the session", async () => {
    const { engine, sessions, id } = await mount();
    print(engine, 'from the palette\r\n');
    expect(sessions.requestReading(id)).toBe(true);
    await flush();
    expect(view()?.value).toBe('from the palette');
    expect(document.activeElement).toBe(view());
    expect(sessions.pendingReading(id)).toBe(false);
    expect(sessions.requestReading('nobody')).toBe(false);
  });

  it('takes the buffer again at each opening: what was printed while it was closed is in it, and what is printed while it is open is not', async () => {
    const { engine } = await mount();
    print(engine, 'before\r\n');
    press(engine, ALT_F2);
    await flush();
    print(engine, 'while open\r\n');
    expect(view()?.value).toBe('before');
    fireEvent.keyDown(view() as HTMLElement, { key: 'Escape', code: 'Escape' });
    await flush();
    press(engine, ALT_F2);
    await flush();
    expect(view()?.value).toBe('before\nwhile open');
  });

  it('is one read of the buffer and one element whatever the buffer holds: 5,000 lines of scrollback open as one text, and a closed view reads nothing', async () => {
    const { engine } = await mount();
    const lines = vi.spyOn(engine, 'lines');
    print(engine, Array.from({ length: 5_000 }, (_, at) => `line ${String(at + 1)}\r\n`).join(''));
    expect(lines).not.toHaveBeenCalled();
    press(engine, ALT_F2);
    await flush();
    const text = view();
    expect(lines).toHaveBeenCalledTimes(1);
    expect(text?.value.split('\n')).toHaveLength(5_000);
    expect(text?.value.endsWith('line 5000')).toBe(true);
    const reader = text?.closest('[data-shell-part="terminalReader"]');
    expect(reader?.querySelectorAll('*').length).toBeLessThanOrEqual(3);
  });
});
