import { TextArea, TextInput } from '@omniviewdev/kit';
import { act, cleanup, render, renderHook, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState, type ReactNode } from 'react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { mount, teardown, type Mounted } from '../palette/testing';
import { fakeHost, fakeWindows, withKeymap } from '../settings/model/testing';
import SettingsWindow from '../settings/window';
// Don't spend the DOM query deadline compiling the lazy keyboard page.
import '../../plugins/host/actions/KeyboardSettings';
import { useTabChords } from '../tabs/useTabChords';
import { customDocument, memoryBindings, memoryHost, useWindowKeymap } from './testing';
import { provideKeymapBindings } from './windowBindings';

// One rule for every surface where a person types: a chord with no modifier that a person gave a global command is a character there. It is typed, no command runs, and nothing keeps it from the
// field, whether the field is on the page, in a dialog, in the open palette or in Settings; and the same chord runs the command with the focus on a part that takes no text. The table is the rule's
// proof: a surface is a row, and a new kind of text entry is one more.

// The Keyboard page of Settings is a lazy slot: its first import transforms a large module graph, which under load outlasts a `findBy` wait. Load it before any test so the wait is only for the page to render.
beforeAll(async () => {
  await import('../../plugins/host/actions/KeyboardSettings');
});

afterEach(() => {
  cleanup();
  provideKeymapBindings(window, undefined);
  document.body.replaceChildren();
  teardown();
});

function Draft({
  children,
}: {
  readonly children: (value: string, set: (value: string) => void) => ReactNode;
}) {
  const [value, set] = useState('');
  return <>{children(value, set)}</>;
}

type Surface = {
  readonly name: string;
  /** Puts the surface on screen with the app's own tab chords listening, and answers the element that has the focus. */
  readonly focus: (m: Mounted) => HTMLElement;
  /** The text the surface shows after `j` is pressed in it, or `undefined` when it has none to read (a terminal and an editor draw their own). */
  readonly text?: (element: HTMLElement) => string;
};

const read = (element: HTMLElement): string => (element as HTMLInputElement).value;

const SURFACES: readonly Surface[] = [
  {
    name: 'an input',
    focus: () => {
      const input = document.body.appendChild(document.createElement('input'));
      input.focus();
      return input;
    },
    text: read,
  },
  {
    name: 'a textarea',
    focus: () => {
      const area = document.body.appendChild(document.createElement('textarea'));
      area.focus();
      return area;
    },
    text: read,
  },
  {
    name: 'a content-editable element',
    focus: () => {
      const div = document.body.appendChild(document.createElement('div'));
      div.setAttribute('contenteditable', 'true');
      div.focus();
      return div;
    },
    text: (element) => element.textContent,
  },
  {
    name: 'a kit text input',
    focus: () => {
      render(
        <Draft>
          {(value, set) => <TextInput label="Name" value={value} onValueChange={set} />}
        </Draft>,
      );
      const input = screen.getByRole('textbox', { name: 'Name' });
      input.focus();
      return input;
    },
    text: read,
  },
  {
    name: 'a kit text area',
    focus: () => {
      render(
        <Draft>
          {(value, set) => <TextArea label="Notes" value={value} onValueChange={set} />}
        </Draft>,
      );
      const area = screen.getByRole('textbox', { name: 'Notes' });
      area.focus();
      return area;
    },
    text: read,
  },
  {
    name: 'a kit text input in a dialog',
    focus: () => {
      render(
        <dialog open>
          <Draft>
            {(value, set) => <TextInput label="Name" value={value} onValueChange={set} />}
          </Draft>
        </dialog>,
      );
      const input = screen.getByRole('textbox', { name: 'Name' });
      input.focus();
      return input;
    },
    text: read,
  },
  {
    name: 'a kit text input in the Settings sheet',
    focus: () => {
      render(
        <dialog open data-settings-part="sheet">
          <Draft>
            {(value, set) => <TextInput label="Name" value={value} onValueChange={set} />}
          </Draft>
        </dialog>,
      );
      const input = screen.getByRole('textbox', { name: 'Name' });
      input.focus();
      return input;
    },
    text: read,
  },
  {
    name: 'a kit text input in a popover',
    focus: () => {
      render(
        <div popover="manual" role="dialog" aria-label="Filter">
          <Draft>
            {(value, set) => <TextInput label="Name" value={value} onValueChange={set} />}
          </Draft>
        </div>,
      );
      const popover = document.querySelector<HTMLElement>('[popover]');
      popover?.showPopover();
      // jsdom keeps a popover out of the layout and takes no focus in it until its own style says it shows.
      popover?.style.setProperty('display', 'block');
      const input = screen.getByLabelText('Name');
      input.focus();
      return input;
    },
    text: read,
  },
  {
    name: 'the input of the open palette',
    focus: (m) => {
      m.opener.focus();
      act(() => {
        m.store.open({});
      });
      const input = screen.getByRole<HTMLInputElement>('combobox', { name: /^Search/ });
      return input;
    },
    text: read,
  },
  {
    name: 'a terminal',
    focus: () => {
      const body = document.body.appendChild(document.createElement('div'));
      body.setAttribute('data-shell-part', 'terminalBody');
      body.tabIndex = 0;
      body.focus();
      return body;
    },
  },
  {
    name: 'a code editor',
    focus: () => {
      const editor = document.body.appendChild(document.createElement('div'));
      editor.setAttribute('data-ov-editor-input', '');
      editor.tabIndex = 0;
      editor.focus();
      return editor;
    },
  },
];

async function ready() {
  const m = mount();
  const { bindings } = await memoryBindings({ platform: 'mac' });
  expect(await bindings.setCommand('host.tab.next', 'J')).toBeUndefined();
  renderHook(() => {
    useWindowKeymap(bindings);
    useTabChords(m.h.store, undefined);
  });
  // What the page sees of a key after the router has had it: the keys that reach it with their default kept are the ones a field takes.
  const seen: boolean[] = [];
  const listen = (event: KeyboardEvent): void => {
    seen.push(event.defaultPrevented);
  };

  window.addEventListener('keydown', listen);

  return {
    m,
    seen,
    stop: () => {
      window.removeEventListener('keydown', listen);
    },
  };
}

describe('a chord with no modifier', () => {
  it.each(SURFACES)('is typed in $name and runs no command', async (surface) => {
    const { m, seen, stop } = await ready();
    const before = m.h.current();
    const element = surface.focus(m);
    await m.user.keyboard('j');
    stop();
    expect(seen).toEqual([false]);
    expect(m.h.current()).toBe(before);
    if (surface.text !== undefined) {
      expect(surface.text(element)).toBe('j');
    }
  });

  // The Settings window is a page of its own, not a sheet over the workspace: its Search field on the Keyboard page is a text entry too, and Close Settings is the command its keymap answers there.
  it('is typed in the Search field of the Settings window, which stays open, and closes it from a button', async () => {
    const { bindings } = await memoryBindings({
      host: memoryHost(
        customDocument({ kind: 'command', command: 'host.settings.close', chord: 'J' }),
      ),
      platform: 'other',
      nativeWindow: true,
    });
    provideKeymapBindings(window, bindings);
    const windows = fakeWindows({
      requestId: 1,
      target: '/settings?category=keymap',
      visible: true,
    });
    render(<SettingsWindow client={withKeymap(fakeHost().client)} windows={windows.client} />);
    const search = await screen.findByRole<HTMLInputElement>('searchbox', {
      name: 'Search shortcuts',
    });
    const user = userEvent.setup();
    await user.click(search);
    await user.keyboard('j');
    expect(search.value).toBe('j');
    expect(windows.calls.hide).toBe(0);
    (await screen.findByRole('treeitem', { name: /^Toggle panel/u })).focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{Escape}');
    expect(windows.calls.hide).toBe(0);
    // A tree takes the letters for its type-ahead: the chord runs from a part that takes no text.
    await user.click(document.body);
    await user.keyboard('j');
    expect(windows.calls.hide).toBe(1);
  });

  it('runs the command with the focus on a part that takes no text', async () => {
    const { m, seen, stop } = await ready();
    const before = m.h.current();
    m.opener.focus();
    await m.user.keyboard('j');
    stop();
    expect(m.h.current()).not.toBe(before);
    expect(seen).toEqual([true]);
  });
});
