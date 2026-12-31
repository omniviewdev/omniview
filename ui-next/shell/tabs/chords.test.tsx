import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { customDocument, memoryBindings, memoryHost } from '../chords/testing';
import { installKeymap } from '../chords/bindings';
import { areaWorld, boot, cloudPage, stackPage, type Harness } from '../core/tabs/testing';
import { askBodyFocus, pendingBodyFocus } from '../panel/bodyFocus';
import { staticPanel } from '../panel/testing';
import { Shell } from '../Shell';

// `useTabChords` through the shell, with real key events on the document (the rules themselves are core/chords.test.ts). The model is the real one: five invented pages.

const PAGES = ['one', 'two', 'three', 'four', 'five'] as const;

function mount(platform: string | undefined = undefined, pages: readonly string[] = PAGES) {
  if (platform !== undefined) {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
  }

  const h = boot({ home: false });
  const ids = h.openAll(pages);
  h.store.goto(1);
  const view = render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={() => <input aria-label="A field" />}
      empty={null}
    />,
  );
  return { h, ids, view };
}

const press = (init: KeyboardEventInit, target: Element | Document = document) =>
  fireEvent.keyDown(target, init);
/** An input in a page: the pages that are hidden hold one each, so the first is the one on screen. */
const field = (): HTMLElement => screen.getAllByLabelText('A field')[0];
const titles = (h: Harness) => h.titles();

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

describe('on a Mac', () => {
  it('closes the tab on screen with Command W, and the tab to its right takes its place', () => {
    const { h, ids } = mount('MacIntel');

    expect(press({ code: 'KeyW', metaKey: true })).toBe(false);
    expect(titles(h)).toEqual(['Two', 'Three', 'Four', 'Five']);
    expect(h.active()).toBe(ids[1]);
  });

  it('jumps to the Nth tab with Command 1 to 8, and to the last with Command 9', () => {
    const { h, ids } = mount('MacIntel');

    press({ code: 'Digit3', metaKey: true });
    expect(h.active()).toBe(ids[2]);
    press({ code: 'Digit9', metaKey: true });
    expect(h.active()).toBe(ids[4]);
    press({ code: 'Digit1', metaKey: true });
    expect(h.active()).toBe(ids[0]);
  });

  it('leaves Control W and Control 3 to the page', () => {
    const { h, ids } = mount('MacIntel');

    expect(press({ code: 'KeyW', ctrlKey: true })).toBe(true);
    expect(press({ code: 'Digit3', ctrlKey: true })).toBe(true);
    expect(h.ids()).toHaveLength(5);
    expect(h.active()).toBe(ids[0]);
  });
});

describe('elsewhere', () => {
  it('uses Control, the same way', () => {
    const { h, ids } = mount();

    press({ code: 'Digit2', ctrlKey: true });
    expect(h.active()).toBe(ids[1]);
    press({ code: 'Digit9', ctrlKey: true });
    expect(h.active()).toBe(ids[4]);
    press({ code: 'KeyW', ctrlKey: true });
    expect(titles(h)).toEqual(['One', 'Two', 'Three', 'Four']);
  });

  it('leaves Command W alone', () => {
    const { h } = mount();

    expect(press({ code: 'KeyW', metaKey: true })).toBe(true);
    expect(h.ids()).toHaveLength(5);
  });
});

describe('the web alternate (Control and Option)', () => {
  it('does the same on any platform, where a browser keeps Command or Control W for itself', () => {
    for (const platform of ['MacIntel', 'Win32']) {
      const { h, ids } = mount(platform);

      press({ code: 'Digit4', ctrlKey: true, altKey: true });
      expect(h.active()).toBe(ids[3]);
      press({ code: 'KeyW', ctrlKey: true, altKey: true });
      expect(h.ids()).toHaveLength(4);
      cleanup();
      vi.restoreAllMocks();
    }
  });
});

describe('reopen, next and previous', () => {
  it('reopens the tab closed last, at its old place, with Command Shift T on a Mac', () => {
    const { h, ids } = mount('MacIntel');
    h.store.close(ids[3]);

    expect(press({ code: 'KeyT', metaKey: true, shiftKey: true })).toBe(false);
    expect(titles(h)).toEqual(['One', 'Two', 'Three', 'Four', 'Five']);
  });

  it('shows the next and the previous tab, wrapping', () => {
    const { h, ids } = mount('MacIntel');

    press({ code: 'Tab', ctrlKey: true });
    expect(h.active()).toBe(ids[1]);
    press({ code: 'Tab', ctrlKey: true, shiftKey: true });
    expect(h.active()).toBe(ids[0]);
    press({ code: 'Tab', ctrlKey: true, shiftKey: true });
    expect(h.active()).toBe(ids[4]);
    press({ code: 'Tab', ctrlKey: true });
    expect(h.active()).toBe(ids[0]);
  });

  it('leaves each to the field that took it', () => {
    const { h, ids } = mount('MacIntel');
    h.store.close(ids[3]);
    const stop = (event: Event) => {
      event.preventDefault();
    };

    field().addEventListener('keydown', stop);
    for (const init of [
      { code: 'KeyT', metaKey: true, shiftKey: true },
      { code: 'Tab', ctrlKey: true },
      { code: 'ArrowRight', ctrlKey: true, altKey: true },
    ]) {
      field().dispatchEvent(
        new KeyboardEvent('keydown', { ...init, bubbles: true, cancelable: true }),
      );
    }

    expect(h.ids()).toHaveLength(4);
    expect(h.active()).toBe(ids[0]);
  });
});

describe('what is not a chord', () => {
  it('is a key with Shift, one that is composing, one something else already took, and another key', () => {
    const { h, ids } = mount('MacIntel');

    expect(press({ code: 'KeyW', metaKey: true, shiftKey: true })).toBe(true);
    expect(press({ code: 'KeyW', metaKey: true, isComposing: true })).toBe(true);
    expect(press({ code: 'KeyQ', metaKey: true })).toBe(true);
    expect(press({ code: 'Digit0', metaKey: true })).toBe(true);
    const taken = new KeyboardEvent('keydown', {
      code: 'KeyW',
      metaKey: true,
      bubbles: true,
      cancelable: true,
    });
    const stop = (event: Event) => {
      event.preventDefault();
    };

    field().addEventListener('keydown', stop);
    field().dispatchEvent(taken);

    expect(h.ids()).toHaveLength(5);
    expect(h.active()).toBe(ids[0]);
  });

  it('is matched by the physical key: a layout that types another letter for W is still W', () => {
    const { h } = mount('MacIntel');

    press({ code: 'KeyW', key: 'z', metaKey: true });
    expect(h.ids()).toHaveLength(4);
  });

  it('is heard from inside a page too, since it is bound to the document', () => {
    const { h } = mount('MacIntel');

    press({ code: 'KeyW', metaKey: true }, field());
    expect(h.ids()).toHaveLength(4);
  });

  it('closes nothing, and throws nothing, with no tab on screen', () => {
    const { h, ids } = mount('MacIntel', ['solo']);
    h.world.setHome(false);

    press({ code: 'KeyW', metaKey: true });
    expect(h.ids()).toEqual([]);
    expect(ids).toHaveLength(1);
    expect(() => press({ code: 'KeyW', metaKey: true })).not.toThrow();
    expect(() => press({ code: 'Digit9', metaKey: true })).not.toThrow();
  });
});

describe('the binding', () => {
  it('is released when the shell unmounts', () => {
    const { h, view } = mount('MacIntel');
    view.unmount();

    expect(press({ code: 'KeyW', metaKey: true })).toBe(true);
    expect(h.ids()).toHaveLength(5);
  });
});

describe('with no tab on screen', () => {
  it.each([
    ['MacIntel', { code: 'KeyW', metaKey: true }],
    ['MacIntel', { code: 'KeyW', ctrlKey: true, altKey: true }],
    ['Win32', { code: 'KeyW', ctrlKey: true }],
    ['Linux x86_64', { code: 'KeyW', ctrlKey: true, altKey: true }],
  ])(
    'does nothing with the close chord on %s, and keeps it from the browser',
    (platform, chord) => {
      const { h } = mount(platform, ['solo']);
      press(chord);
      expect(h.ids()).toEqual([]);
      const before = h.state();
      expect(press(chord)).toBe(false);
      expect(h.state()).toBe(before);
    },
  );

  it('closes nothing of another connection, however often the chord comes', () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const h = boot({ home: false, world: areaWorld() });
    const us = h.open(stackPage('services', { connection: 'us' }));
    h.open(stackPage('services', { connection: 'eu' }));
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => null}
        empty={<p>No pages open</p>}
      />,
    );
    for (let n = 0; n < 4; n += 1) {
      press({ code: 'KeyW', metaKey: true });
    }

    expect(h.ids()).toEqual([us]);
    expect(h.active()).toBeNull();
    expect(screen.getByText('No pages open')).toBeVisible();
  });
});

it('closes one tab for a key that is held', () => {
  const { h } = mount('MacIntel');
  press({ code: 'KeyW', metaKey: true });
  for (let n = 0; n < 5; n += 1) {
    expect(press({ code: 'KeyW', metaKey: true, repeat: true })).toBe(false);
  }

  expect(h.ids()).toHaveLength(4);
});

// G3: a page that arrives by itself leaves a shell its keyboard, and a person who changes the tab takes the keyboard with them: what they type next is for the page they went to, never for the shell of the tab they left.
describe('the keyboard, when it is in a shell of the bottom panel', () => {
  function inShell() {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const h = boot({ home: false });
    const ids = h.openAll(['one', 'two', 'three']);
    h.store.goto(1);
    const panel = staticPanel({
      tools: [{ id: 'terminal', label: 'Terminal', icon: 'terminal' }],
      sessions: [{ tool: 'terminal', title: 'zsh', state: 'running' }],
      open: true,
      renderBody: () => <textarea aria-label="Shell" />,
    });
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        panel={panel}
        renderPage={({ id }) => <input data-page-entry="" aria-label={`Page of ${id}`} />}
        empty={null}
      />,
    );
    const shell = screen.getByLabelText('Shell');
    shell.focus();
    return { h, ids, panel, shell };
  }

  it.each([
    ['a jump', { code: 'Digit2', metaKey: true }, 1],
    ['the last tab', { code: 'Digit9', metaKey: true }, 2],
    ['the next tab', { code: 'Tab', ctrlKey: true }, 1],
    ['the previous tab', { code: 'Tab', ctrlKey: true, shiftKey: true }, 2],
  ])('goes to the page with %s', async (_what, chord, to) => {
    const { h, ids, shell } = inShell();
    press(chord, shell);
    expect(h.active()).toBe(ids[to]);
    await waitFor(() => {
      expect(screen.getByLabelText(`Page of ${ids[to]}`)).toHaveFocus();
    });
  });

  it('goes to the page of a tab that is reopened', async () => {
    const { h, ids, shell } = inShell();
    act(() => {
      h.store.close(ids[2]);
    });
    press({ code: 'KeyT', metaKey: true, shiftKey: true }, shell);
    await waitFor(() => {
      expect(screen.getByLabelText(`Page of ${ids[2]}`)).toHaveFocus();
    });
  });

  it('goes to the page of the tab that is asked for when it is the one on screen: the person said where they want to type', async () => {
    const { ids, shell } = inShell();
    press({ code: 'Digit1', metaKey: true }, shell);
    await waitFor(() => {
      expect(screen.getByLabelText(`Page of ${ids[0]}`)).toHaveFocus();
    });
  });

  it('is not taken back by a shell that was still loading when the person left it', async () => {
    const { ids, panel, shell } = inShell();
    const [session] = panel.store.getSnapshot().order;
    shell.remove();
    act(() => {
      askBodyFocus(panel.store, session);
    });
    expect(pendingBodyFocus(panel.store)).toBe(true);
    press({ code: 'Digit2', metaKey: true });
    await waitFor(() => {
      expect(screen.getByLabelText(`Page of ${ids[1]}`)).toHaveFocus();
    });
    expect(pendingBodyFocus(panel.store)).toBe(false);
  });

  it('stays in the shell when a tab is shown by anything but the person, and for a chord that names no tab', async () => {
    const { h, ids, shell } = inShell();
    act(() => {
      h.store.activate(ids[1]);
    });
    expect(shell).toHaveFocus();
    press({ code: 'Digit8', metaKey: true }, shell);
    await act(async () => Promise.resolve());
    expect(h.active()).toBe(ids[1]);
    expect(shell).toHaveFocus();
  });
});

describe('Back and Forward', () => {
  const walked = (platform: string) => {
    const world = mount(platform);
    act(() => {
      world.h.store.navigate(world.ids[0], cloudPage('six'));
    });
    return { ...world, at: () => world.h.state().tabs[world.ids[0]]?.history.index };
  };

  // What a Mac's web view says of Command with these keys: `code` is the place of the key, `key` what is drawn on it.
  it.each([
    ['US', 'BracketLeft', '[', 'BracketRight', ']'],
    ['Dvorak', 'Minus', '[', 'Equal', ']'],
  ])('are the keys that [ and ] are drawn on: %s', (_layout, left, back, right, forward) => {
    const { at } = walked('MacIntel');

    expect(press({ code: left, key: back, metaKey: true })).toBe(false);
    expect(at()).toBe(0);
    expect(press({ code: right, key: forward, metaKey: true })).toBe(false);
    expect(at()).toBe(1);
  });

  it.each([
    ['German', 'ü', '+'],
    ['French', '^', '$'],
    ['Swiss', 'ü', '¨'],
    ['Swedish', 'å', '¨'],
    ['a dead key', 'Dead', 'Dead'],
    ['Dvorak', '/', '='],
  ])(
    'leave what else stands on those keys alone, Zoom In first of all: %s',
    (_layout, left, right) => {
      const { h, ids, at } = walked('MacIntel');

      expect(press({ code: 'BracketLeft', key: left, metaKey: true })).toBe(true);
      expect(at()).toBe(1);
      act(() => {
        h.store.back(ids[0]);
      });
      expect(press({ code: 'BracketRight', key: right, metaKey: true })).toBe(true);
      expect(at()).toBe(0);
    },
  );

  it('are not Command and an arrow, which move the caret: a press that a field lost would leave the page', () => {
    const { at } = walked('MacIntel');

    expect(press({ code: 'ArrowLeft', key: 'ArrowLeft', metaKey: true })).toBe(true);
    expect(at()).toBe(1);
  });

  it('go one page for a key that is held', () => {
    const { h, ids, at } = walked('MacIntel');
    act(() => {
      h.store.navigate(ids[0], cloudPage('seven'));
    });
    press({ code: 'BracketLeft', key: '[', metaKey: true });
    expect(press({ code: 'BracketLeft', key: '[', metaKey: true, repeat: true })).toBe(false);

    expect(at()).toBe(1);
  });

  it('are Command [ and Command ] on a Mac, and nothing with nowhere to go', () => {
    const { at } = walked('MacIntel');

    expect(press({ code: 'BracketLeft', key: '[', metaKey: true })).toBe(false);
    expect(at()).toBe(0);
    press({ code: 'BracketLeft', key: '[', metaKey: true });
    expect(at()).toBe(0);
    press({ code: 'BracketRight', key: ']', metaKey: true });
    expect(at()).toBe(1);
  });

  it.each(['monaco-editor', 'xterm'])(
    'leave the keys to an editor and a terminal that has the focus (%s)',
    (name) => {
      const { at } = walked('MacIntel');
      const widget = document.createElement('div');
      widget.className = name;
      document.body.append(widget);

      expect(press({ code: 'BracketLeft', key: '[', metaKey: true }, widget)).toBe(true);
      expect(at()).toBe(1);
      widget.remove();
    },
  );

  it('are no keys elsewhere: Control [ is Escape in a terminal', () => {
    const { at } = walked('Win32');

    press({ code: 'BracketLeft', key: '[', ctrlKey: true });
    expect(at()).toBe(1);
  });

  // A list opens with the cursor in its search field.
  const BACK = { code: 'BracketLeft', key: '[', metaKey: true };
  /** The field of the page on screen, once it is there: a page on its way in or out is inert, and holds one too. */
  const shownField = async () =>
    waitFor(() => {
      const shown = screen
        .getAllByLabelText('A field')
        .find((one) => one.closest('[inert], [style*="none"]') === null);
      if (shown === undefined) {
        throw new Error('no page is shown');
      }

      return shown;
    });
  const inside = (html: string): Element => {
    const box = document.createElement('div');
    box.innerHTML = html;
    document.body.append(box);
    return box.querySelector('[data-here]')!;
  };

  it.each([
    '<input data-here>',
    '<input data-here type="search">',
    '<input data-here role="combobox" aria-expanded="false">',
    '<input data-here type="checkbox">',
    // The find field of a terminal, as that of a log: the terminal's own input is a text area.
    '<div data-shell-part="terminalBody"><div data-shell-part="terminalFind"><input data-here></div></div>',
  ])('go from a field of one line: %s', (html) => {
    const { at } = walked('MacIntel');
    const input = inside(html);

    expect(press(BACK, input)).toBe(false);
    expect(at()).toBe(0);
    expect(press({ code: 'BracketRight', key: ']', metaKey: true }, input)).toBe(false);
    expect(at()).toBe(1);
  });

  it.each([
    '<textarea data-here></textarea>',
    '<div contenteditable="true" data-here></div>',
    '<div class="monaco-editor"><input data-here></div>',
    '<div class="xterm"><textarea data-here></textarea></div>',
    '<div data-shell-part="terminalBody"><div class="xterm"><textarea data-here></textarea></div></div>',
    '<div data-shell-part="terminalBody" data-here></div>',
    '<div popover="manual"><input data-here></div>',
  ])('stay with what has a use for them, or is open above the page: %s', (html) => {
    const { at } = walked('MacIntel');

    expect(press(BACK, inside(html))).toBe(true);
    expect(at()).toBe(1);
  });

  it('leave the cursor in the field with nowhere to go', async () => {
    const { h, ids } = walked('MacIntel');
    act(() => {
      h.store.back(ids[0]);
    });
    const input = await shownField();
    input.focus();
    press(BACK, input);
    await act(async () => Promise.resolve());

    expect(input).toHaveFocus();
  });

  it('leave a tab with an unsaved edit where it is, as the arrow does: the page before it opens beside it', async () => {
    const { h, ids, at } = walked('MacIntel');
    act(() => {
      h.store.setUnsaved(ids[0], true);
    });
    press(BACK, await shownField());

    expect(at()).toBe(1);
    expect(h.active()).not.toBe(ids[0]);
  });

  describe("the person's own key for Back, in a field of one line", () => {
    let release: (() => void) | undefined;
    const own = async (platform: 'mac' | 'other', chord: string) => {
      const world = walked(platform === 'mac' ? 'MacIntel' : 'Win32');
      const host = memoryHost();
      host.write(() => customDocument({ kind: 'command', command: 'host.tab.back', chord }));
      const { bindings } = await memoryBindings({ host, platform });
      release = installKeymap(window, bindings);
      return world;
    };

    afterEach(() => {
      release?.();
    });

    it.each([
      ['mac', 'Mod+Shift+Y', { code: 'KeyY', key: 'y', metaKey: true, shiftKey: true }],
      ['other', 'Mod+[', { code: 'BracketLeft', key: '[', ctrlKey: true }],
      ['other', 'Mod+Alt+B', { code: 'KeyB', key: 'b', ctrlKey: true, altKey: true }],
    ] as const)('goes where it types nothing: %s, %s', async (platform, chord, init) => {
      const { at } = await own(platform, chord);

      expect(press(init, await shownField())).toBe(false);
      expect(at()).toBe(0);
    });

    it.each([
      ['mac', 'Mod+ArrowLeft', { code: 'ArrowLeft', key: 'ArrowLeft', metaKey: true }],
      ['mac', 'Control+D', { code: 'KeyD', key: 'd', ctrlKey: true }],
      ['mac', 'Alt+B', { code: 'KeyB', key: '∫', altKey: true }],
      ['other', 'Mod+Backspace', { code: 'Backspace', key: 'Backspace', ctrlKey: true }],
      ['other', 'Mod+Home', { code: 'Home', key: 'Home', ctrlKey: true }],
      ['other', 'J', { code: 'KeyJ', key: 'j' }],
    ] as const)(
      "stays the field's where it types, moves or deletes: %s, %s",
      async (platform, chord, init) => {
        const { at } = await own(platform, chord);

        expect(press(init, await shownField())).toBe(true);
        expect(at()).toBe(1);
        expect(press(init)).toBe(false);
        expect(at()).toBe(0);
      },
    );
  });
});
