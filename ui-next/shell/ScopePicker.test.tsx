import { MenuHost, Sheet, type ScopePickerMany, type ScopePickerOption } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ShellScopePicker } from './registration';
import { ScopeLane } from './ScopeLane';

// The picker through the header button that opens it. The kit's placement tests cover the geometry; here jsdom only tests how the picker uses its measurements.
// The Popover API test stand-in marks the element it shows.

// jsdom hides a `[popover]` that no rule shows (its Popover API is the setup's stand-in, which marks an element and shows nothing), and a hidden element is inaccessible to the queries: this is the rule that shows it, as the
// notification centre's tests have it.
let shown: HTMLStyleElement | undefined;

beforeEach(() => {
  shown = document.createElement('style');
  shown.textContent = '[popover] { display: block !important; }';
  document.head.append(shown);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  shown?.remove();
});

const OPTIONS: readonly ScopePickerOption[] = [
  { id: 'north', label: 'north', state: { role: 'healthy', word: 'Connected' } },
  { id: 'south', label: 'south', state: { role: 'stopped', word: 'Disconnected' } },
  {
    id: 'east',
    label: 'east',
    state: { role: 'error', word: 'Connection failed' },
    reason: 'certificate has expired',
  },
];

type Single = Extract<ShellScopePicker, { readonly many?: undefined }>;
type Multiple = Extract<ShellScopePicker, { readonly many: ScopePickerMany }>;
const BASE = { icon: 'server', options: OPTIONS } as const;
const make = (over: Partial<Single> = {}): Single => ({
  ...BASE,
  title: 'Connections',
  placeholder: 'Search connections',
  empty: 'No connections',
  current: 'north',
  onChoose: vi.fn(),
  ...over,
});
const makeMany = (over: Partial<Multiple> = {}): Multiple => ({
  ...BASE,
  title: 'Zones',
  placeholder: 'Search zones',
  empty: 'No zones',
  ...over,
  many: over.many ?? { all: 'All zones', chosen: [], onChange: vi.fn() },
});

const laneOf = (picker: ShellScopePicker | undefined, text = 'north') => (
  <ScopeLane label="Acme scope" faces={[{ label: 'Connection', icon: 'server', text, picker }]} />
);

const face = (): HTMLElement => screen.getByRole('button', { name: /^Connection:/ });
const input = (): HTMLElement => screen.getByRole('combobox', { name: 'Connections' });
const popup = (): HTMLElement | null =>
  document.querySelector<HTMLElement>('[data-ov-scope-picker="popup"]');
const options = (): HTMLElement[] => screen.queryAllByRole('option');
const names = (): string[] =>
  options().map((option) => option.getAttribute('aria-label') ?? option.textContent);
const activeText = (): string | null | undefined =>
  document
    .getElementById(input().getAttribute('aria-activedescendant') ?? '')
    ?.querySelector('[data-ov-clip]')?.textContent;
const said = (): string | null => screen.getByRole('status').textContent;

async function open(picker: ShellScopePicker = make()) {
  const user = userEvent.setup();
  const view = render(laneOf(picker));
  await user.click(face());
  return { user, picker, ...view };
}

/** A list of `count` options, `o0` to `o(count - 1)`, the first of them the current one. */
const many = (count: number): ScopePickerOption[] =>
  Array.from({ length: count }, (_, at) => ({
    id: `o${String(at)}`,
    label: `o${String(at)}`,
    state: { role: 'healthy', word: 'Connected' },
  }));

describe('opening', () => {
  it.each([
    ['Enter', '{Enter}'],
    ['Space', ' '],
    ['ArrowDown', '{ArrowDown}'],
  ])(
    'opens on %s from the face, takes the focus into its input, and tells the host once',
    async (_name, keys) => {
      const picker = make({ onOpen: vi.fn() });
      const user = userEvent.setup();
      render(laneOf(picker));
      face().focus();
      expect(popup()).toBeNull();

      await user.keyboard(keys);

      expect(input()).toHaveFocus();
      expect(face()).toHaveAttribute('aria-expanded', 'true');
      expect(face()).toHaveAttribute('aria-controls', popup()?.id);
      expect(picker.onOpen).toHaveBeenCalledTimes(1);
    },
  );

  it('opens on a click, and a second click on the face closes it', async () => {
    const { user, picker } = await open(make({ onOpen: vi.fn() }));

    expect(input()).toHaveFocus();
    expect(picker.onOpen).toHaveBeenCalledTimes(1);
    await user.click(face());
    expect(popup()).toBeNull();
    expect(face()).toHaveAttribute('aria-expanded', 'false');
    expect(face()).not.toHaveAttribute('aria-controls');
  });

  it('is in the top layer, one popover the browser can light-dismiss, and is not there at all while it is closed', async () => {
    const view = render(laneOf(make()));
    expect(popup()).toBeNull();

    await userEvent.setup().click(face());

    expect(popup()).toHaveAttribute('popover', 'auto');
    expect(popup()).toHaveAttribute('data-test-popover-open');
    expect(document.querySelectorAll('[data-ov-scope-picker="popup"]')).toHaveLength(1);
    view.unmount();
  });
});

describe('what it draws', () => {
  it('lists the options by their name and state, the current one selected and marked with a dot, in the order given', async () => {
    await open();

    expect(screen.getByRole('listbox', { name: 'Connections' })).toBeInTheDocument();
    expect(
      options().map((option) => option.textContent?.replace(/^•/, '').replace(/\s+/g, ' ').trim()),
    ).toEqual([
      'north Connected',
      'south Disconnected',
      'east Connection failed certificate has expired',
    ]);
    expect(options().map((option) => option.getAttribute('aria-selected'))).toEqual([
      'true',
      'false',
      'false',
    ]);
    expect(
      options().map((option) => option.querySelector('[aria-hidden="true"]')?.textContent),
    ).toEqual(['•', '', '']);
    expect(screen.getByRole('option', { name: 'north Connected' })).toBe(options()[0]);
  });

  it('names its input by the title, says what it is for, and names the active option, the current one when there is one', async () => {
    await open();

    expect(input()).toHaveAttribute('placeholder', 'Search connections');
    expect(input()).toHaveAttribute('aria-autocomplete', 'list');
    expect(input()).toHaveAttribute('aria-expanded', 'true');
    expect(input()).toHaveAttribute('aria-controls', screen.getByRole('listbox').id);
    expect(input().getAttribute('aria-activedescendant')).toBe(options()[0]?.id);
    expect(activeText()).toBe('north');
    expect(options()[0]).toHaveAttribute('data-active');
    expect(screen.getByText('Connections')).toHaveAttribute('aria-hidden', 'true');
  });

  it('opens on the first option when the current one is not in the list, or is none', async () => {
    await open(make({ current: undefined }));
    expect(activeText()).toBe('north');
    cleanup();

    await open(make({ current: 'gone' }));
    expect(activeText()).toBe('north');
    cleanup();

    await open(make({ current: 'south' }));
    expect(activeText()).toBe('south');
  });

  it('draws a reason as a second line under the name, with its full text as its tip', async () => {
    await open();

    const reason = screen.getByText('certificate has expired');
    expect(options()[2]).toContainElement(reason);
    expect(reason).toHaveAttribute('data-ov-tip', 'certificate has expired');
    expect(options()[0]?.querySelector('[data-ov-scope-picker="reason"]')).toBeNull();
  });

  it("draws the plugin's secondary text as a second line with its full text as its tip, and lets a reason take the line when there is one", async () => {
    const detailed = OPTIONS.map((option) => ({ ...option, detail: `EKS \u00b7 ${option.id}-1` }));
    await open(make({ options: detailed }));

    const north = options()[0];
    const detail = north?.querySelector('[data-ov-scope-picker="detail"]');
    expect(detail).toHaveTextContent('EKS \u00b7 north-1');
    expect(detail).toHaveAttribute('data-ov-tip', 'EKS \u00b7 north-1');
    // `east` failed: its reason is the second line, and its secondary text is not drawn beside it.
    expect(options()[2]?.querySelector('[data-ov-scope-picker="detail"]')).toBeNull();
    expect(options()[2]?.querySelector('[data-ov-scope-picker="reason"]')).toHaveTextContent(
      'certificate has expired',
    );
  });

  it("finds an option by what its secondary text says, and keeps the name's runs for the name", async () => {
    const detailed: ScopePickerOption = {
      id: 'north',
      label: 'north',
      state: { role: 'healthy', word: 'Connected' },
      detail: 'EKS \u00b7 eu-west-1',
    };
    const { user } = await open(make({ options: [detailed, ...OPTIONS.slice(1)] }));

    await user.keyboard('eu-west');

    expect(names()).toEqual(['\u2022north Connected EKS \u00b7 eu-west-1']);
  });

  it('shows what the host says when there is no option, and closes on Enter: nothing is active', async () => {
    const { user, picker } = await open(make({ options: [], current: undefined }));

    expect(screen.getByText('No connections')).toBeInTheDocument();
    expect(options()).toHaveLength(0);
    expect(input()).not.toHaveAttribute('aria-activedescendant');
    expect(said()).toBe('Connections: 0');

    await user.keyboard('{Enter}');
    expect(popup()).toBeNull();
    expect(face()).toHaveFocus();
    expect(picker.onChoose).not.toHaveBeenCalled();
  });

  it('is told how many options there are when it opens', async () => {
    await open();

    expect(said()).toBe('Connections: 3');
    expect(screen.getByRole('status')).toHaveAttribute('aria-live', 'polite');
  });
});

describe('typing', () => {
  it('narrows the list, makes the first match active, and says how many are left', async () => {
    const { user } = await open();

    await user.keyboard('s');
    expect(options().map((option) => option.querySelector('[data-ov-clip]')?.textContent)).toEqual([
      'south',
      'east',
    ]);
    expect(options()).toHaveLength(2);

    await user.keyboard('o');
    expect(options()).toHaveLength(1);
    expect(activeText()).toBe('south');
    expect(said()).toBe('Connections: 1 of 3');
  });

  it('draws the matched run of a name in weight 600', async () => {
    const { user } = await open();
    await user.keyboard('ou');

    const [bold] = screen.getByRole('option').querySelectorAll('b');
    expect(bold?.textContent).toBe('ou');
    expect(screen.getByRole('option').querySelector('[data-ov-clip]')?.textContent).toBe('south');
  });

  it('says No matches for the query when it keeps nothing, and draws no option', async () => {
    const { user } = await open();
    await user.keyboard('zz');

    expect(options()).toHaveLength(0);
    expect(screen.getAllByText('No matches for "zz"')).toHaveLength(2);
    expect(said()).toBe('No matches for "zz"');
    expect(input()).not.toHaveAttribute('aria-activedescendant');
  });

  it('makes the current option the active one again when the field is empty, and says the whole list', async () => {
    const { user } = await open(make({ current: 'south' }));
    await user.keyboard('ea');
    expect(activeText()).toBe('east');

    await user.keyboard('{Backspace}{Backspace}');
    expect(options()).toHaveLength(3);
    expect(activeText()).toBe('south');
    expect(said()).toBe('Connections: 3');
  });

  it('makes the first option the active one when the field is empty again and there is no current one', async () => {
    const { user } = await open(make({ current: undefined }));
    await user.keyboard('ea{Backspace}{Backspace}');

    expect(options()).toHaveLength(3);
    expect(activeText()).toBe('north');
  });
});

describe('the keys', () => {
  it('moves the active option with ArrowDown and ArrowUp, and stops at the ends: it does not wrap', async () => {
    const { user } = await open();

    await user.keyboard('{ArrowDown}');
    expect(activeText()).toBe('south');
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}');
    expect(activeText()).toBe('east');
    await user.keyboard('{ArrowUp}');
    expect(activeText()).toBe('south');
    await user.keyboard('{ArrowUp}{ArrowUp}{ArrowUp}');
    expect(activeText()).toBe('north');
  });

  it('goes to the first and the last option with Home and End while the field is empty', async () => {
    const { user } = await open();

    await user.keyboard('{End}');
    expect(activeText()).toBe('east');
    await user.keyboard('{Home}');
    expect(activeText()).toBe('north');
  });

  it('leaves Home and End to the caret once there is text: the active option stays, and the caret moves', async () => {
    const { user } = await open();
    await user.keyboard('o');
    expect(activeText()).toBe('north');
    await user.keyboard('{ArrowDown}');
    expect(activeText()).toBe('south');

    await user.keyboard('{Home}');
    expect(activeText()).toBe('south');
    expect(input()).toHaveProperty('selectionStart', 0);
    await user.keyboard('{End}');
    expect(activeText()).toBe('south');
    expect(input()).toHaveProperty('selectionStart', 1);
  });

  it('moves by 8 with PageDown and PageUp, and stops at the ends', async () => {
    const { user } = await open(make({ options: many(20), current: 'o0' }));

    await user.keyboard('{PageDown}');
    expect(activeText()).toBe('o8');
    await user.keyboard('{PageDown}');
    expect(activeText()).toBe('o16');
    await user.keyboard('{PageDown}');
    expect(activeText()).toBe('o19');
    await user.keyboard('{PageUp}');
    expect(activeText()).toBe('o11');
    await user.keyboard('{PageUp}{PageUp}');
    expect(activeText()).toBe('o0');
  });

  it('brings the active option into view, when it opens and after a key moves it', async () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    const { user } = await open(make({ options: many(20), current: 'o5' }));

    expect(scroll).toHaveBeenCalled();
    expect(scroll.mock.contexts.at(-1)).toBe(options()[5]);
    expect(scroll).toHaveBeenLastCalledWith({ block: 'nearest' });

    scroll.mockClear();
    await user.keyboard('{ArrowDown}');
    expect(scroll.mock.contexts).toEqual([options()[6]]);
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
  });

  it('lets the pointer make an option active, and does not scroll for it', async () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    const { user } = await open();
    scroll.mockClear();

    await user.hover(options()[2]);
    expect(activeText()).toBe('east');
    expect(scroll).not.toHaveBeenCalled();
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
  });

  it('ignores a key the input method is composing with', async () => {
    const { picker } = await open();

    fireEvent.keyDown(input(), { key: 'ArrowDown', isComposing: true });
    fireEvent.keyDown(input(), { key: 'Enter', isComposing: true });
    expect(activeText()).toBe('north');
    fireEvent.keyDown(input(), { key: 'ArrowDown', ctrlKey: true });
    expect(activeText()).toBe('north');
    expect(picker.onChoose).not.toHaveBeenCalled();
    expect(popup()).not.toBeNull();
  });
});

describe('choosing', () => {
  it('calls the host with the id of another option on Enter, once, and stays open with the focus in the input', async () => {
    const { user, picker } = await open();

    await user.keyboard('{ArrowDown}{Enter}');

    expect(picker.onChoose).toHaveBeenCalledTimes(1);
    expect(picker.onChoose).toHaveBeenCalledWith('south');
    expect(popup()).not.toBeNull();
    expect(input()).toHaveFocus();
  });

  it('only closes on Enter on the current option, and the focus is on the face', async () => {
    const { user, picker } = await open();

    await user.keyboard('{Enter}');

    expect(picker.onChoose).not.toHaveBeenCalled();
    expect(popup()).toBeNull();
    expect(face()).toHaveFocus();
  });

  it('does nothing on Enter on a busy option, and on a press on one', async () => {
    const busy = OPTIONS.map((option) =>
      option.id === 'south'
        ? { ...option, busy: true, state: { role: 'progress' as const, word: 'Connecting…' } }
        : option,
    );
    const { user, picker } = await open(make({ options: busy }));

    await user.keyboard('{ArrowDown}{Enter}');
    await user.click(options()[1]);

    expect(picker.onChoose).not.toHaveBeenCalled();
    expect(popup()).not.toBeNull();
    expect(options()[1]).toHaveAttribute('aria-disabled', 'true');
    expect(options()[1]).toHaveTextContent('south Connecting…');
  });

  it('does what Enter does for an option when it is pressed: the host is told once, or the picker closes for the current one', async () => {
    const { user, picker } = await open();

    await user.click(options()[2]);
    expect(picker.onChoose).toHaveBeenCalledTimes(1);
    expect(picker.onChoose).toHaveBeenCalledWith('east');
    expect(popup()).not.toBeNull();
    expect(input()).toHaveFocus();

    await user.click(options()[0]);
    expect(picker.onChoose).toHaveBeenCalledTimes(1);
    expect(popup()).toBeNull();
    expect(face()).toHaveFocus();
  });

  it('does not take the focus out of the input for a press anywhere in the popup but the input', async () => {
    await open();

    expect(fireEvent.mouseDown(screen.getByRole('listbox'))).toBe(false);
    expect(fireEvent.mouseDown(options()[1])).toBe(false);
    expect(fireEvent.mouseDown(input())).toBe(true);
    expect(input()).toHaveFocus();
  });
});

describe('closing', () => {
  it('closes on Escape and gives the focus back to the face, and nothing outside sees the key', async () => {
    const outside = vi.fn();
    document.addEventListener('keydown', outside);
    const { user } = await open();

    await user.keyboard('{Escape}');

    expect(popup()).toBeNull();
    expect(face()).toHaveFocus();
    expect(
      outside.mock.calls.every(
        (call: unknown[]) =>
          !(call[0] instanceof KeyboardEvent) ||
          call[0].key !== 'Escape' ||
          call[0].defaultPrevented,
      ),
    ).toBe(true);
    document.removeEventListener('keydown', outside);
  });

  it.each([
    ['Tab', {}],
    ['Shift+Tab', { shiftKey: true }],
  ])(
    'closes on %s and leaves the focus on the face, so the browser goes on from there',
    async (_name, init) => {
      const { picker } = await open();

      const taken = fireEvent.keyDown(input(), { key: 'Tab', ...init });

      expect(taken).toBe(true);
      expect(popup()).toBeNull();
      expect(face()).toHaveFocus();
      expect(picker.onChoose).not.toHaveBeenCalled();
    },
  );

  it('goes on to the next stop from the face with Tab, and to the one before it with Shift+Tab', async () => {
    const user = userEvent.setup();
    render(
      <>
        <button type="button">before</button>
        {laneOf(make())}
        <button type="button">after</button>
      </>,
    );
    await user.click(face());
    await user.tab();
    expect(popup()).toBeNull();
    expect(screen.getByRole('button', { name: 'after' })).toHaveFocus();

    await user.click(face());
    await user.tab({ shift: true });
    expect(popup()).toBeNull();
    expect(screen.getByRole('button', { name: 'before' })).toHaveFocus();
  });

  it('closes when the browser light-dismisses it, and the focus goes back to the face when it was lost', async () => {
    await open();
    input().blur();

    fireEvent(
      popup()!,
      Object.assign(new Event('toggle'), { oldState: 'open', newState: 'closed' }),
    );

    expect(popup()).toBeNull();
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });
  });

  it('leaves the focus where it is when the press that dismissed it landed on another control', async () => {
    const user = userEvent.setup();
    render(
      <>
        {laneOf(make())}
        <button type="button">elsewhere</button>
      </>,
    );
    await user.click(face());
    const other = screen.getByRole('button', { name: 'elsewhere' });

    act(() => {
      other.focus();
    });
    await waitFor(() => {
      expect(popup()).toBeNull();
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(other).toHaveFocus();
  });

  it('does not close when the focus goes to the face, or nowhere', async () => {
    await open();

    face().focus();
    expect(popup()).not.toBeNull();
  });

  it('closes when the window changes size', async () => {
    await open();

    fireEvent(window, new Event('resize'));

    expect(popup()).toBeNull();
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });
  });

  it('closes when the scope controls scroll away, not when the options list scrolls', async () => {
    await open();
    fireEvent.scroll(document.querySelector('[data-ov-scope-picker="body"]')!);
    expect(input()).toHaveFocus();
    fireEvent.scroll(face().parentElement!);
    expect(popup()).toBeNull();
    await waitFor(() => expect(face()).toHaveFocus());
  });

  it('closes and returns the focus to the face when the face says another value than the one it opened on', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());
    expect(popup()).not.toBeNull();

    view.rerender(laneOf({ ...picker, current: 'south' }, 'south'));

    expect(popup()).toBeNull();
    expect(face()).toHaveAccessibleName('Connection: south, Disconnected');
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });

    // It does not come back when the value turns back to the one it opened on.
    view.rerender(laneOf(picker));
    expect(popup()).toBeNull();
  });

  it('stays open while the host only changes the options: the current option is what closes it', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());

    view.rerender(laneOf({ ...picker, options: [...OPTIONS].reverse() }));

    expect(popup()).not.toBeNull();
    expect(names().length).toBe(3);
  });

  it('closes when the face loses its picker', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());
    expect(popup()).not.toBeNull();

    view.rerender(laneOf(undefined));

    expect(popup()).toBeNull();
    expect(screen.queryAllByRole('button')).toHaveLength(0);
    expect(screen.queryByRole('combobox')).toBeNull();
  });
});

describe('what the host does after a choice', () => {
  it('says the state and the name of an option that turns busy, once', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());
    expect(said()).toBe('Connections: 3');

    const busy = OPTIONS.map((option) =>
      option.id === 'south'
        ? { ...option, busy: true, state: { role: 'progress' as const, word: 'Connecting…' } }
        : option,
    );
    view.rerender(laneOf({ ...picker, options: busy }));
    expect(said()).toBe('Connecting… south');

    // The host answers again with the same options: nothing changed, so nothing is said.
    const node = screen.getByRole('status').firstChild;
    view.rerender(laneOf({ ...picker, options: busy.map((option) => ({ ...option })) }));
    expect(said()).toBe('Connecting… south');
    expect(screen.getByRole('status').firstChild).toBe(node);
  });

  it('says the name and the reason of an option that gains one, and draws the reason under its name', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());

    const failed = OPTIONS.map((option) =>
      option.id === 'south'
        ? {
            ...option,
            reason: 'connection refused',
            state: { role: 'error' as const, word: 'Connection failed' },
          }
        : option,
    );
    view.rerender(laneOf({ ...picker, options: failed }));

    expect(said()).toBe('south: connection refused');
    expect(screen.getByText('connection refused')).toHaveAttribute(
      'data-ov-tip',
      'connection refused',
    );
    expect(options()[1]).toHaveTextContent('south Connection failed connection refused');
  });

  it('keeps what a query said when the host changes something that is not worth saying', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    const { user } = { user: userEvent.setup() };
    await user.click(face());
    await user.keyboard('so');
    expect(said()).toBe('Connections: 1 of 3');

    view.rerender(
      laneOf({
        ...picker,
        options: OPTIONS.map((option) =>
          option.id === 'south'
            ? { ...option, state: { role: 'healthy' as const, word: 'Connected' } }
            : option,
        ),
      }),
    );

    expect(said()).toBe('Connections: 1 of 3');
    expect(options()[0]).toHaveTextContent('south Connected');
  });

  it('gives the focus to the face when the choice drew the lane again, the button the person was on being gone', async () => {
    // The host answers a choice by moving the page, and the page of the new value draws the lane afresh: the face is a new button.
    function Moved() {
      const [at, setAt] = useState('north');
      return (
        <ScopeLane
          key={at}
          label="Acme scope"
          faces={[
            {
              label: 'Connection',
              icon: 'server',
              text: at,
              picker: make({ current: at, onChoose: setAt }),
            },
          ]}
        />
      );
    }

    render(<Moved />);
    const before = face();
    const { user } = { user: userEvent.setup() };
    await user.click(before);
    await user.keyboard('{ArrowDown}{Enter}');

    await waitFor(() => {
      expect(face()).toHaveAccessibleName('Connection: south, Disconnected');
    });
    expect(before.isConnected).toBe(false);
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });
    expect(popup()).toBeNull();
  });
});

// What the live line says when the options change while the popup is open. The host reads the values of a dimension after the picker opened (`onOpen`), so the line said how many options there were when the popup mounted ("Zones: 0") of a list that
// is drawn a moment later (SC1): how many there are is said again when their number changes. What a choice, a state or a reason said is said once and stays: a count does not take its place.
describe('what it says when the options change while it is open', () => {
  const southwest: ScopePickerOption = {
    id: 'southwest',
    label: 'southwest',
    state: { role: 'healthy', word: 'Connected' },
  };

  /** The picker open with nothing to pick: where a window's first open is until the host has answered. */
  async function openEmpty() {
    const picker = make({ options: [], current: undefined });
    const view = render(laneOf(picker));
    const user = userEvent.setup();
    await user.click(face());
    return { picker, view, user };
  }

  it('says how many options there are when the host gives them after it opened, and again each time their number changes', async () => {
    const { picker, view } = await openEmpty();
    expect(said()).toBe('Connections: 0');

    view.rerender(laneOf({ ...picker, options: OPTIONS }));
    expect(said()).toBe('Connections: 3');

    view.rerender(laneOf({ ...picker, options: OPTIONS.slice(0, 2) }));
    expect(said()).toBe('Connections: 2');
  });

  it('says how many of the new list a query leaves, whether it left none or some', async () => {
    const { picker, view, user } = await openEmpty();
    await user.keyboard('so');
    expect(said()).toBe('No matches for "so"');

    view.rerender(laneOf({ ...picker, options: OPTIONS }));
    expect(said()).toBe('Connections: 1 of 3');

    view.rerender(laneOf({ ...picker, options: [...OPTIONS, southwest] }));
    expect(said()).toBe('Connections: 2 of 4');
  });

  it('says what an option gained, and not the count, when the number of options changes in the same answer', async () => {
    const picker = make();
    const view = render(laneOf(picker));
    await userEvent.setup().click(face());
    expect(said()).toBe('Connections: 3');

    const answer = OPTIONS.filter((option) => option.id !== 'east').map((option) =>
      option.id === 'south'
        ? {
            ...option,
            reason: 'connection refused',
            state: { role: 'error' as const, word: 'Connection failed' },
          }
        : option,
    );
    view.rerender(laneOf({ ...picker, options: answer }));

    expect(said()).toBe('south: connection refused');
  });

  it('says what a choice did, and not the count, when the host answers it with another number of options: a value typed in is an option from then on', async () => {
    function Answering() {
      const [chosen, setChosen] = useState<readonly string[]>([]);
      const typed = chosen
        .filter((id) => !OPTIONS.some((option) => option.id === id))
        .map((id): ScopePickerOption => ({
          id,
          label: id,
          state: { role: 'info', word: 'Chosen' },
        }));
      return laneOf(
        makeMany({
          options: [...OPTIONS, ...typed],
          many: { all: 'All zones', chosen, accept: true, onChange: setChosen },
        }),
        'Zones',
      );
    }

    const user = userEvent.setup();
    render(<Answering />);
    await user.click(face());
    expect(said()).toBe('Zones: 3');

    await user.keyboard('zzz{Enter}');
    expect(screen.getByRole('option', { name: /^zzz/ })).toBeInTheDocument();
    expect(said()).toBe('zzz chosen');

    await user.click(screen.getByRole('option', { name: /^north/ }));
    expect(said()).toBe('north chosen');
  });
});

describe('where it stands', () => {
  it('asks for a place with the rectangle of the face and the size it measured, and draws it there', async () => {
    const rects = new Map<string, DOMRect>();
    const rect = (left: number, top: number, width: number, height: number): DOMRect => ({
      left,
      top,
      width,
      height,
      right: left + width,
      bottom: top + height,
      x: left,
      y: top,
      toJSON: () => ({}),
    });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement,
    ) {
      return (
        rects.get(this.dataset.ovScopePicker ?? this.dataset.shellPart ?? '') ?? rect(0, 0, 0, 0)
      );
    });
    Object.defineProperty(document.documentElement, 'clientWidth', {
      configurable: true,
      value: 1440,
    });
    Object.defineProperty(document.documentElement, 'clientHeight', {
      configurable: true,
      value: 900,
    });
    const user = userEvent.setup();
    render(laneOf(make()));

    // Room under the face: it stands under it, left edges on one line.
    rects.set('scopeFace', rect(100, 56, 150, 28));
    rects.set('popup', rect(0, 0, 320, 200));
    await user.click(face());
    expect(popup()).toHaveAttribute('data-side', 'below');
    expect(popup()?.style.getPropertyValue('--_left')).toBe('100px');
    expect(popup()?.style.getPropertyValue('--_edge')).toBe('88px');
    expect(popup()?.style.getPropertyValue('--_max')).toBe('360px');
    await user.keyboard('{Escape}');

    // None under it: above it, hanging from the face, and kept inside the window on the right.
    rects.set('scopeFace', rect(1400, 800, 150, 28));
    await user.click(face());
    expect(popup()).toHaveAttribute('data-side', 'above');
    expect(popup()?.style.getPropertyValue('--_left')).toBe('1112px');
    expect(popup()?.style.getPropertyValue('--_edge')).toBe('104px');

    Reflect.deleteProperty(document.documentElement, 'clientWidth');
    Reflect.deleteProperty(document.documentElement, 'clientHeight');
    expect(within(popup()!).getAllByRole('option')).toHaveLength(3);
  });
});

// Several choices (SC1): `picker.many` makes the list a multi-select. The host keeps the choice: the picker reports the whole new list and stays open.
describe('several choices', () => {
  const zoneInput = (): HTMLElement => screen.getByRole('combobox', { name: 'Zones' });
  const rows = (): string[] =>
    options().map((option) => option.textContent.replace(/\s+/g, ' ').trim());
  const ticked = (): string[] =>
    options()
      .filter((option) => option.getAttribute('aria-selected') === 'true')
      .map(
        (option) =>
          option.querySelector('[data-ov-clip]')?.textContent ?? option.textContent.trim(),
      );

  /** A host that keeps the choice as the shell's host does: whatever the picker reports becomes `chosen`. */
  function Kept({
    start,
    accept,
    note,
    onChange,
  }: {
    readonly start: readonly string[];
    readonly accept?: boolean;
    readonly note?: string;
    readonly onChange: (ids: readonly string[]) => void;
  }) {
    const [chosen, setChosen] = useState(start);
    const picker = makeMany({
      note,
      many: {
        all: 'All zones',
        chosen,
        accept,
        onChange: (ids) => {
          onChange(ids);
          setChosen(ids);
        },
      },
    });
    return laneOf(picker, 'Zones');
  }

  async function openMany(
    props: { start?: readonly string[]; accept?: boolean; note?: string } = {},
  ) {
    const onChange = vi.fn();
    const user = userEvent.setup();
    const view = render(
      <Kept
        start={props.start ?? []}
        accept={props.accept}
        note={props.note}
        onChange={onChange}
      />,
    );
    await user.click(screen.getByRole('button', { name: /^Connection:/ }));
    return { user, onChange, ...view };
  }

  it('is a multi-select list: the all row first and checked while nothing is chosen, then one option for each value, none checked', async () => {
    await openMany();

    expect(screen.getByRole('listbox', { name: 'Zones' })).toHaveAttribute(
      'aria-multiselectable',
      'true',
    );
    expect(rows()[0]).toBe('All zones');
    expect(options()).toHaveLength(4);
    expect(options().map((option) => option.getAttribute('aria-selected'))).toEqual([
      'true',
      'false',
      'false',
      'false',
    ]);
    expect(options()[0]?.querySelector('[data-ov-glyph="check"]')).not.toBeNull();
    expect(options()[1]?.querySelector('[data-ov-glyph="check"]')).toBeNull();
  });

  it('checks the chosen options with a glyph, and not the all row', async () => {
    await openMany({ start: ['south'] });

    expect(options().map((option) => option.getAttribute('aria-selected'))).toEqual([
      'false',
      'false',
      'true',
      'false',
    ]);
    expect(
      options().map((option) => option.querySelector('[data-ov-glyph="check"]') !== null),
    ).toEqual([false, false, true, false]);
    expect(ticked()).toEqual(['south']);
  });

  it('is a single choice, as it was, when the host gives no `many`', async () => {
    await open();

    expect(screen.getByRole('listbox')).not.toHaveAttribute('aria-multiselectable');
    expect(options()).toHaveLength(3);
    expect(screen.queryByText('All zones')).toBeNull();
  });

  it('adds the id of a clicked option to the whole list and stays open, then takes it away again', async () => {
    const { user, onChange } = await openMany({ start: ['north'] });

    await user.click(screen.getByRole('option', { name: /^south/ }));
    expect(onChange).toHaveBeenLastCalledWith(['north', 'south']);
    expect(popup()).not.toBeNull();
    expect(ticked()).toEqual(['north', 'south']);

    await user.click(screen.getByRole('option', { name: /^north/ }));
    expect(onChange).toHaveBeenLastCalledWith(['south']);
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(popup()).not.toBeNull();
    expect(zoneInput()).toHaveFocus();
  });

  it('reports [] when the last chosen id is taken away: that is every value, never a choice of none', async () => {
    const { user, onChange } = await openMany({ start: ['south'] });

    await user.click(screen.getByRole('option', { name: /^south/ }));

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith([]);
    expect(options()[0]).toHaveAttribute('aria-selected', 'true');
  });

  it('reports [] for the all row, whatever was chosen, and keeps the picker open', async () => {
    const { user, onChange } = await openMany({ start: ['north', 'south'] });

    await user.click(screen.getByRole('option', { name: 'All zones' }));

    expect(onChange).toHaveBeenCalledWith([]);
    expect(popup()).not.toBeNull();
    expect(ticked()).toEqual(['All zones']);
  });

  it('is chosen by the keyboard: ArrowDown to an option, Space or Enter toggles it, Escape closes and gives the focus to the face', async () => {
    const { user, onChange } = await openMany();
    expect(zoneInput()).toHaveAttribute('aria-activedescendant', options()[0]?.id);

    await user.keyboard('{ArrowDown}');
    expect(zoneInput()).toHaveAttribute('aria-activedescendant', options()[1]?.id);
    await user.keyboard(' ');
    expect(onChange).toHaveBeenLastCalledWith(['north']);
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onChange).toHaveBeenLastCalledWith(['north', 'south']);
    await user.keyboard('{Enter}');
    expect(onChange).toHaveBeenLastCalledWith(['north']);
    expect(popup()).not.toBeNull();
    expect(zoneInput()).toHaveFocus();

    await user.keyboard('{ArrowUp}{ArrowUp}{Enter}');
    expect(onChange).toHaveBeenLastCalledWith([]);

    await user.keyboard('{Escape}');
    expect(popup()).toBeNull();
    expect(screen.getByRole('button', { name: /^Connection:/ })).toHaveFocus();
  });

  it('closes on Tab as it does in a single choice', async () => {
    const { onChange } = await openMany();

    fireEvent.keyDown(zoneInput(), { key: 'Tab' });

    expect(popup()).toBeNull();
    expect(onChange).not.toHaveBeenCalled();
  });

  it('types a space into the field once there is a query, and toggles with Enter', async () => {
    const { user, onChange } = await openMany();

    await user.keyboard('nor ');

    expect(zoneInput()).toHaveValue('nor ');
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard('{Enter}');
    expect(onChange).toHaveBeenCalledWith(['north']);
  });

  it('hides the all row while a query is typed, and brings it back when the field is empty', async () => {
    const { user } = await openMany();

    await user.keyboard('so');
    expect(rows()).toEqual(['south Disconnected']);
    expect(zoneInput()).toHaveAttribute('aria-activedescendant', options()[0]?.id);

    await user.clear(zoneInput());
    expect(rows()[0]).toBe('All zones');
    expect(options()).toHaveLength(4);
  });

  it('says what changed: the name chosen, the name removed, and the all row when every value is meant', async () => {
    const { user } = await openMany();

    await user.click(screen.getByRole('option', { name: /^north/ }));
    expect(said()).toBe('north chosen');
    await user.click(screen.getByRole('option', { name: /^south/ }));
    expect(said()).toBe('south chosen');
    await user.click(screen.getByRole('option', { name: /^south/ }));
    expect(said()).toBe('south removed');
    await user.click(screen.getByRole('option', { name: 'All zones' }));
    expect(said()).toBe('All zones');
  });

  it('draws the reason of an option the host made for a chosen id the list does not have, as it does for any option', async () => {
    const lost: ScopePickerOption = {
      id: 'gone',
      label: 'gone',
      state: { role: 'stopped', word: 'Not found' },
      reason: 'no longer exists',
    };
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(
      laneOf(
        makeMany({
          options: [...OPTIONS, lost],
          many: { all: 'All zones', chosen: ['gone'], onChange },
        }),
      ),
    );
    await user.click(face());

    expect(screen.getByRole('option', { name: /^gone/ })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('option', { name: /^gone/ })).toHaveTextContent('no longer exists');
    await user.click(screen.getByRole('option', { name: /^gone/ }));
    expect(onChange).toHaveBeenCalledWith([]);
  });

  it('does not toggle a busy option', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    const busy: ScopePickerOption = { ...OPTIONS[0], busy: true };
    render(laneOf(makeMany({ options: [busy], many: { all: 'All zones', chosen: [], onChange } })));
    await user.click(face());

    await user.click(screen.getByRole('option', { name: /^north/ }));

    expect(onChange).not.toHaveBeenCalled();
  });

  it('cannot remove a disabled explicit choice by pointer or keyboard, but accepts the explicit All row', async () => {
    const onChange = vi.fn();
    const { user } = await open(
      makeMany({
        options: [{ ...OPTIONS[0], disabled: true }],
        many: { all: 'All zones', chosen: ['north'], onChange },
      }),
    );
    const selected = screen.getByRole('option', { name: /^north/ });

    await user.keyboard('{ArrowDown}{Enter}');
    await user.click(selected);

    expect(selected).toHaveAttribute('aria-disabled', 'true');
    expect(selected).toHaveAttribute('aria-selected', 'true');
    expect(onChange).not.toHaveBeenCalled();

    await user.click(screen.getByRole('option', { name: 'All zones' }));
    expect(onChange).toHaveBeenCalledExactlyOnceWith([]);
    expect(popup()).not.toBeNull();
  });

  describe('a value that is typed', () => {
    it("is offered as the last row when the query is no option's name, and chosen with the others kept", async () => {
      const { user, onChange } = await openMany({ start: ['north'], accept: true });

      await user.keyboard('west ');
      expect(rows().at(-1)).toBe('Use "west"');

      await user.click(screen.getByRole('option', { name: 'Use "west"' }));
      expect(onChange).toHaveBeenCalledWith(['north', 'west']);
      expect(popup()).not.toBeNull();
    });

    it('is the only row when nothing matches, and is chosen by Enter', async () => {
      const { user, onChange } = await openMany({ accept: true });

      await user.keyboard('zzz{Enter}');

      expect(onChange).toHaveBeenCalledWith(['zzz']);
      expect(document.querySelector('[data-ov-scope-picker="note"]')).toBeNull();
    });

    it('is not offered when the query is exactly the name of an option, when nothing is typed, or when the host did not ask for it', async () => {
      const { user } = await openMany({ accept: true });
      expect(screen.queryByRole('option', { name: /^Use/ })).toBeNull();
      await user.keyboard('north');
      expect(screen.queryByRole('option', { name: /^Use/ })).toBeNull();
      await user.keyboard('h');
      expect(screen.getByRole('option', { name: 'Use "northh"' })).toBeInTheDocument();
      cleanup();

      const other = await openMany();
      await other.user.keyboard('west');
      expect(screen.queryByRole('option', { name: /^Use/ })).toBeNull();
    });
  });

  it('says its note above the list, and says it once when it opens', async () => {
    await openMany({ note: 'Only some zones loaded.' });

    expect(screen.getByText('Only some zones loaded.')).toHaveAttribute(
      'data-ov-scope-picker',
      'hint',
    );
    expect(said()).toContain('Only some zones loaded.');
  });

  it('draws no note line when the host has none', async () => {
    await open();
    expect(document.querySelector('[data-ov-scope-picker="hint"]')).toBeNull();
  });
});

describe('several choices: what is read, and what keeps it open', () => {
  const manyOf = (over: Partial<Multiple> = {}, accept = false): Multiple =>
    makeMany({ many: { all: 'All zones', chosen: [], accept, onChange: vi.fn() }, ...over });
  const lane = (): HTMLElement => face().parentElement!;

  /** jsdom has no layout: the lane's extent (it can go 100 px less than `scrollWidth`) and the offset it is at are what the test says they are. */
  const extent = (element: HTMLElement, scrollWidth: number, offset: number): void => {
    Object.defineProperty(element, 'scrollWidth', { configurable: true, value: scrollWidth });
    Object.defineProperty(element, 'clientWidth', { configurable: true, value: 100 });
    Object.defineProperty(element, 'scrollLeft', {
      configurable: true,
      writable: true,
      value: offset,
    });
  };

  /** What the list says under the field of what it has no row for, or `null` when it says nothing. */
  const note = (): string | null =>
    document.querySelector('[data-ov-scope-picker="note"]')?.textContent ?? null;

  it('says the row that takes a typed value, never "No matches", when nothing matches and the value is offered', async () => {
    const { user } = await open(manyOf({}, true));

    await user.keyboard('zzz');

    expect(options().map((option) => option.textContent)).toEqual(['Use "zzz"']);
    expect(said()).toBe('Use "zzz"');
  });

  it('says No matches when nothing matches and no value is offered', async () => {
    const { user } = await open(manyOf());

    await user.keyboard('zzz');

    expect(said()).toBe('No matches for "zzz"');
  });

  // The row that takes a typed value is a choice the list offers, so the notice that the list is empty (`No zones`) is no longer true of it, as `No matches` is not said where the value is offered (the test above).
  it('says the row that takes a typed value, and not that the list is empty, when the list has no option and the value is offered', async () => {
    const { user } = await open(manyOf({ options: [] }, true));
    expect(note()).toBe('No zones');

    await user.keyboard('west');

    expect(options().map((option) => option.textContent)).toEqual(['Use "west"']);
    expect(note()).toBeNull();
  });

  it('keeps saying that the list is empty when it has no option and no value is offered', async () => {
    const { user } = await open(manyOf({ options: [] }));

    await user.keyboard('west');

    expect(note()).toBe('No zones');
  });

  it('is described by its note: the field names the line, which a live region filled at mount is not read as', async () => {
    await open(manyOf({ note: 'Only some zones loaded.' }));
    const hint = screen.getByText('Only some zones loaded.');

    expect(hint.id).not.toBe('');
    expect(screen.getByRole('combobox', { name: 'Zones' })).toHaveAttribute(
      'aria-describedby',
      hint.id,
    );
  });

  it('has no description when the host has no note', async () => {
    await open(manyOf());

    expect(screen.getByRole('combobox', { name: 'Zones' })).not.toHaveAttribute('aria-describedby');
  });

  it('stays open when the scope group scrolls only because its content got narrower (the browser clamped its offset)', async () => {
    render(laneOf(manyOf()));
    extent(lane(), 400, 300);
    await userEvent.setup().click(face());

    // A choice made the face's text shorter, so the group's extent shrank and the browser moved its offset back.
    extent(lane(), 250, 150);
    fireEvent.scroll(lane());

    expect(popup()).not.toBeNull();
    expect(screen.getByRole('combobox', { name: 'Zones' })).toHaveFocus();
  });

  // A clamp is the one scroll that keeps the popup open. It must move to where the clamp left the trigger.
  it("stands under the face where the clamp left it: the popup is placed again from the face's rectangle, and only a clamp does that", async () => {
    const rects = new Map<string, DOMRect>();
    const rect = (left: number, top: number, width: number, height: number): DOMRect => ({
      left,
      top,
      width,
      height,
      right: left + width,
      bottom: top + height,
      x: left,
      y: top,
      toJSON: () => ({}),
    });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement,
    ) {
      return (
        rects.get(this.dataset.ovScopePicker ?? this.dataset.shellPart ?? '') ?? rect(0, 0, 0, 0)
      );
    });
    Object.defineProperty(document.documentElement, 'clientWidth', {
      configurable: true,
      value: 1440,
    });
    Object.defineProperty(document.documentElement, 'clientHeight', {
      configurable: true,
      value: 900,
    });
    try {
      rects.set('scopeFace', rect(300, 6, 150, 28));
      rects.set('popup', rect(0, 0, 320, 200));
      render(laneOf(manyOf()));
      extent(lane(), 400, 300);
      await userEvent.setup().click(face());
      expect(popup()?.style.getPropertyValue('--_left')).toBe('300px');
      expect(popup()?.style.getPropertyValue('--_edge')).toBe('38px');

      // The face's text got shorter, the group's extent shrank and the browser moved its offset back: the face is 90 px further left, and 2 px lower.
      rects.set('scopeFace', rect(210, 8, 90, 28));
      extent(lane(), 250, 150);
      fireEvent.scroll(lane());

      expect(popup()).not.toBeNull();
      expect(popup()?.style.getPropertyValue('--_left')).toBe('210px');
      expect(popup()?.style.getPropertyValue('--_edge')).toBe('40px');
      expect(popup()).toHaveAttribute('data-side', 'below');
    } finally {
      Reflect.deleteProperty(document.documentElement, 'clientWidth');
      Reflect.deleteProperty(document.documentElement, 'clientHeight');
    }
  });

  it('closes on a scroll the person made, the extent of the group being the same, after such a clamp too', async () => {
    render(laneOf(manyOf()));
    extent(lane(), 400, 300);
    await userEvent.setup().click(face());
    extent(lane(), 250, 150);
    fireEvent.scroll(lane());
    expect(popup()).not.toBeNull();

    fireEvent.scroll(lane());

    expect(popup()).toBeNull();
  });

  // The group's furthest offset moves when the face's text does, and nothing scrolls to say it: only an offset that the browser had to move (it was past the new end) is a clamp, and every other scroll is the person's.
  it('closes on a scroll the person made after the face grew: the group can go further than it could, and that is no clamp', async () => {
    render(laneOf(manyOf()));
    extent(lane(), 400, 100);
    await userEvent.setup().click(face());

    // A choice made the face's text longer: no scroll, the offset is where it was. Then the person scrolls.
    extent(lane(), 520, 100);
    extent(lane(), 520, 160);
    fireEvent.scroll(lane());

    expect(popup()).toBeNull();
  });

  it('closes on a scroll the person made after the face got shorter and the offset stayed within the new end: nothing was clamped', async () => {
    render(laneOf(manyOf()));
    extent(lane(), 400, 100);
    await userEvent.setup().click(face());

    extent(lane(), 250, 100);
    extent(lane(), 250, 120);
    fireEvent.scroll(lane());

    expect(popup()).toBeNull();
  });
});

describe('the menu of an option', () => {
  const edited = vi.fn();
  const withMenu = make({
    itemsOf: (id) => [
      {
        kind: 'action',
        id: 'edit',
        label: 'Edit…',
        onSelect: () => {
          edited(id);
        },
      },
    ],
  });

  afterEach(() => {
    edited.mockClear();
  });

  it.each(['a right click', 'the Menu key on the active one'])(
    'opens with %s, and closes the picker as it runs',
    async (how) => {
      const user = userEvent.setup();
      render(<MenuHost>{laneOf(withMenu)}</MenuHost>);
      await user.click(face());
      if (how === 'a right click') {
        await user.pointer({ keys: '[MouseRight]', target: screen.getByText('south') });
      } else {
        await user.keyboard('{ArrowDown}');
        fireEvent.keyDown(input(), { key: 'ContextMenu' });
      }

      await user.click(await screen.findByRole('menuitem', { name: 'Edit…' }));
      await waitFor(() => {
        expect(edited).toHaveBeenCalledExactlyOnceWith('south');
      });
      expect(popup()).toBeNull();
    },
  );

  it('gives the focus to the face before what the item opens does, so that a sheet has it to give back', async () => {
    function Opens() {
      const [isOpen, setOpen] = useState(false);
      return (
        <MenuHost>
          {laneOf(
            make({
              itemsOf: () => [
                {
                  kind: 'action',
                  id: 'edit',
                  label: 'Edit…',
                  onSelect: () => {
                    setOpen(true);
                  },
                },
              ],
            }),
          )}
          {isOpen ? (
            <Sheet
              title="Editor"
              onClose={() => {
                setOpen(false);
              }}
            >
              <p>Fields</p>
            </Sheet>
          ) : null}
        </MenuHost>
      );
    }

    HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
      this.open = true;
    };
    const user = userEvent.setup();
    render(<Opens />);
    await user.click(face());
    await user.pointer({ keys: '[MouseRight]', target: screen.getByText('south') });
    await user.click(await screen.findByRole('menuitem', { name: 'Edit…' }));
    await user.click(await screen.findByRole('button', { name: 'Close' }));
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });
  });

  it('gives it to the face before what a line of the list opens does, too', async () => {
    function Opens() {
      const [isOpen, setOpen] = useState(false);
      return (
        <MenuHost>
          {laneOf(
            make({
              actions: [
                {
                  label: 'Edit…',
                  icon: 'pencil',
                  onSelect: () => {
                    setOpen(true);
                  },
                },
              ],
            }),
          )}
          {isOpen ? (
            <Sheet
              title="Editor"
              onClose={() => {
                setOpen(false);
              }}
            >
              <p>Fields</p>
            </Sheet>
          ) : null}
        </MenuHost>
      );
    }

    HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
      this.open = true;
    };
    const user = userEvent.setup();
    render(<Opens />);
    await user.click(face());
    // Said with the keyboard: a pointer on the line would leave the focus on the face by itself.
    await user.keyboard('{End}{Enter}');
    await user.click(await screen.findByRole('button', { name: 'Close' }));
    await waitFor(() => {
      expect(face()).toHaveFocus();
    });
  });
});
