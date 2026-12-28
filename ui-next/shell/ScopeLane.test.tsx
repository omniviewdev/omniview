import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ShellLaneFace, ShellScopePicker } from './registration';
import { ScopeLane } from './ScopeLane';

// The lane's faces: a face the host gave no picker is text, as it always was; one that has a picker is a button with a chevron.

afterEach(cleanup);

const base = {
  title: 'Connections',
  placeholder: 'Search connections',
  empty: 'No connections',
  icon: 'server',
  options: [{ id: 'north', label: 'north', state: { role: 'healthy', word: 'Connected' } }],
} as const;
const picker: ShellScopePicker = {
  ...base,
  current: 'north',
  onChoose: vi.fn(),
};

const plain: ShellLaneFace = { label: 'Scope', icon: 'folder-tree', text: 'Everything' };
const control: ShellLaneFace = { label: 'Connection', icon: 'server', text: 'north', picker };

describe('a face without a picker', () => {
  it('is text read with what it is: no button, no popup, no chevron', () => {
    render(<ScopeLane label="Acme scope" faces={[plain]} />);
    const lane = screen.getByRole('group', { name: 'Acme scope' });

    expect(lane).toHaveTextContent('Scope: Everything');
    expect(within(lane).queryAllByRole('button')).toHaveLength(0);
    const face = lane.querySelector('[data-shell-part="scopeFace"]');
    expect(face?.tagName).toBe('SPAN');
    expect(face).toHaveAttribute('data-ov-tip', 'Everything');
    expect(face?.querySelectorAll('svg')).toHaveLength(1);
    expect(face?.querySelector('[data-ov-glyph="chevron-down"]')).toBeNull();
    expect(face).not.toHaveAttribute('aria-haspopup');
  });

  it('leaves no element or space when the registration withdraws or omits its faces', () => {
    const { container, rerender } = render(<ScopeLane label="Acme scope" faces={[plain]} />);
    expect(screen.getByRole('group', { name: 'Acme scope' })).toBeInTheDocument();

    rerender(<ScopeLane label="Acme scope" faces={[]} />);
    expect(container).toBeEmptyDOMElement();
    rerender(<ScopeLane label="Acme scope" faces={undefined} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe('a face whose choice is not in a good state', () => {
  const lost = (state: ShellScopePicker): ShellLaneFace => ({ ...control, picker: state });
  const option = (role: 'healthy' | 'error', word: string, reason?: string) => ({ id: 'k1', label: 'north', state: { role, word }, reason });

  it('draws the glyph of the state between the value and the chevron, and says its word in the name of the button and its tip, never as drawn text', () => {
    render(<ScopeLane label="Acme scope" faces={[lost({ ...picker, current: 'k1', options: [option('error', 'Not responding', 'The server did not answer. Since 14:32.')] })]} />);
    const button = screen.getByRole('button', { name: 'Connection: north, Not responding' });

    const mark = button.querySelector('[data-shell-part="scopeFaceState"]');
    expect(mark).toHaveAttribute('data-ov-role', 'error');
    expect(mark).toHaveAttribute('data-scope-state', 'Not responding');
    expect(mark).toHaveTextContent(/^$/);
    expect([...button.querySelectorAll('svg')].map((glyph) => [glyph.getAttribute('data-ov-glyph'), glyph.getAttribute('data-ov-size')])).toEqual([['server', '16'], ['status-error', '16'], ['chevron-down', '12']]);
    expect(button).toHaveAttribute('data-ov-tip', 'north: Not responding. The server did not answer. Since 14:32.');
  });

  it('says nothing of a good state, or when no choice is current', () => {
    const { rerender } = render(<ScopeLane label="Acme scope" faces={[lost({ ...picker, current: 'k1', options: [option('healthy', 'Connected')] })]} />);
    expect(screen.getByRole('button', { name: 'Connection: north' }).querySelector('[data-shell-part="scopeFaceState"]')).toBeNull();

    rerender(<ScopeLane label="Acme scope" faces={[lost({ ...picker, current: undefined, options: [option('error', 'Not responding')] })]} />);
    expect(screen.getByRole('button', { name: 'Connection: north' }).querySelector('[data-shell-part="scopeFaceState"]')).toBeNull();
  });
});

describe('a face whose choice is in an informational state', () => {
  it('says nothing: a scope value that is Available or Chosen is not a problem, and the live region stays mounted and empty', () => {
    const info = { ...control, picker: { ...picker, current: 'k1', options: [{ id: 'k1', label: 'north', state: { role: 'info' as const, word: 'Chosen' } }] } };
    render(<ScopeLane label="Acme scope" faces={[info]} />);
    const button = screen.getByRole('button', { name: 'Connection: north' });

    expect(button.querySelector('[data-shell-part="scopeFaceState"]')).toBeNull();
    expect(button.querySelector('[data-shell-part="scopeFaceLive"]')).toBeEmptyDOMElement();
  });

  it('announces a change to a state that is a problem through a polite live region that was mounted before', () => {
    const state = (role: 'healthy' | 'error', word: string) => ({ ...control, picker: { ...picker, current: 'k1', options: [{ id: 'k1', label: 'north', state: { role, word } }] } });
    const { rerender } = render(<ScopeLane label="Acme scope" faces={[state('healthy', 'Connected')]} />);
    const live = document.querySelector('[data-shell-part="scopeFaceLive"]');
    expect(live).toHaveAttribute('aria-live', 'polite');

    rerender(<ScopeLane label="Acme scope" faces={[state('error', 'Not responding')]} />);
    expect(document.querySelector('[data-shell-part="scopeFaceLive"]')).toBe(live);
    expect(live).toHaveTextContent('north: Not responding');
  });
});

describe('a face with a picker', () => {
  it('is one native button that is a Tab stop, named by what it is and its value, with a popup it names and says is closed', () => {
    render(<ScopeLane label="Acme scope" faces={[control]} />);
    const lane = screen.getByRole('group', { name: 'Acme scope' });
    const buttons = within(lane).getAllByRole('button');

    expect(buttons).toHaveLength(1);
    const [button] = buttons;
    expect(button?.tagName).toBe('BUTTON');
    expect(button).toHaveAttribute('type', 'button');
    expect(button).toHaveAccessibleName('Connection: north');
    expect(button).toHaveAttribute('aria-haspopup', 'listbox');
    expect(button).toHaveAttribute('aria-expanded', 'false');
    expect(button).not.toHaveAttribute('aria-controls');
    expect(button?.tabIndex).toBe(0);
    expect(button).toHaveAttribute('data-shell-part', 'scopeFace');
  });

  it('has the full value as its tip, a 16 px glyph and a 12 px chevron after the value', () => {
    render(<ScopeLane label="Acme scope" faces={[control]} />);
    const button = screen.getByRole('button', { name: 'Connection: north' });
    const glyphs = [...button.querySelectorAll('svg')];

    expect(button).toHaveAttribute('data-ov-tip', 'north');
    expect(glyphs.map((glyph) => [glyph.getAttribute('data-ov-glyph'), glyph.getAttribute('data-ov-size')])).toEqual([['server', '16'], ['chevron-down', '12']]);
    expect(button.lastElementChild?.querySelector('svg')).toBe(glyphs[1]);
  });

  it('is a button only where the host gave a picker: a lane of a plain face and a control has one button', () => {
    render(<ScopeLane label="Acme scope" faces={[control, plain]} />);

    expect(screen.getAllByRole('button')).toHaveLength(1);
    expect(screen.getByRole('group', { name: 'Acme scope' })).toHaveTextContent('Scope: Everything');
  });

  it('is text again when the host takes the picker away', () => {
    const { rerender } = render(<ScopeLane label="Acme scope" faces={[control]} />);
    expect(screen.getAllByRole('button')).toHaveLength(1);

    rerender(<ScopeLane label="Acme scope" faces={[{ ...control, picker: undefined }]} />);
    expect(screen.queryAllByRole('button')).toHaveLength(0);
    expect(screen.getByRole('group', { name: 'Acme scope' })).toHaveTextContent('Connection: north');
  });
});

describe('a face with a cue', () => {
  const dimension: ShellLaneFace = { label: 'Zones', icon: 'folder-tree', text: 'All zones', dimension: 'zone', cue: 'Does not filter Items' };

  it('draws the cue as one muted line after the face, and has assistive technology read it after the face', () => {
    render(<ScopeLane label="Acme scope" faces={[{ ...dimension, picker: { ...picker, current: undefined } }]} />);
    const cue = screen.getByText('Does not filter Items');
    const button = screen.getByRole('button', { name: 'Zones: All zones' });

    expect(cue).toHaveAttribute('data-shell-part', 'scopeCue');
    // Where it does not fit whole it is not drawn: the tip of the face says it.
    expect(button).toHaveAttribute('data-ov-tip', 'All zones\nDoes not filter Items');
    expect(button.compareDocumentPosition(cue) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(button).not.toContainElement(cue);
  });

  it('draws the cue after a face that is plain text when it has a dimension and no picker, with no button', () => {
    render(<ScopeLane label="Acme scope" faces={[dimension]} />);
    const lane = screen.getByRole('group', { name: 'Acme scope' });

    expect(within(lane).queryAllByRole('button')).toHaveLength(0);
    expect(lane).toHaveTextContent('Zones: All zones');
    expect(screen.getByText('Does not filter Items')).toBeInTheDocument();
    expect(lane.querySelector('[data-shell-part="scopeFace"]')).toHaveAttribute('data-ov-tip', 'All zones\nDoes not filter Items');
  });

  it('is read with the face when it takes the focus: the button is described by the cue', () => {
    render(<ScopeLane label="Acme scope" faces={[{ ...dimension, picker: { ...picker, current: undefined } }]} />);
    const cue = screen.getByText('Does not filter Items');

    expect(cue.id).not.toBe('');
    expect(screen.getByRole('button', { name: 'Zones: All zones' })).toHaveAccessibleDescription('Does not filter Items');
  });

  it('has no description on a button whose face has no cue', () => {
    render(<ScopeLane label="Acme scope" faces={[control]} />);

    expect(screen.getByRole('button', { name: 'Connection: north' })).not.toHaveAttribute('aria-describedby');
  });

  it('draws the cues after every face, each describing its own', () => {
    const several = { ...picker, current: undefined };
    render(<ScopeLane label="Acme scope" faces={[{ ...dimension, picker: several }, { ...dimension, label: 'Rooms', text: 'All rooms', cue: 'Does not filter Rooms', picker: several }]} />);
    const parts = [...document.querySelectorAll('[data-shell-part="scopeFace"], [data-shell-part="scopeCue"]')].map((part) => part.getAttribute('data-shell-part'));

    expect(parts).toEqual(['scopeFace', 'scopeFace', 'scopeCue', 'scopeCue']);
    expect(screen.getByRole('button', { name: 'Zones: All zones' })).toHaveAccessibleDescription('Does not filter Items');
    expect(screen.getByRole('button', { name: 'Rooms: All rooms' })).toHaveAccessibleDescription('Does not filter Rooms');
  });

  it('draws no cue line for a face without one', () => {
    render(<ScopeLane label="Acme scope" faces={[plain]} />);

    expect(document.querySelector('[data-shell-part="scopeCue"]')).toBeNull();
  });
});

describe('a face whose picker chooses several', () => {
  const faceOf = (chosen: readonly string[]): ShellLaneFace => ({
    label: 'Zones',
    icon: 'folder-tree',
    text: chosen.length === 0 ? 'All zones' : chosen.join(', '),
    dimension: 'zone',
    picker: { ...base, many: { all: 'All zones', chosen, onChange: vi.fn() } },
  });

  it('stays open when the choice changes, and says the new value', async () => {
    const { rerender } = render(<ScopeLane label="Acme scope" faces={[faceOf([])]} />);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Zones: All zones' }));
    expect(document.querySelector('[data-ov-scope-picker="popup"]')).not.toBeNull();

    rerender(<ScopeLane label="Acme scope" faces={[faceOf(['north'])]} />);

    expect(document.querySelector('[data-ov-scope-picker="popup"]')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Zones: north' })).toHaveAttribute('aria-expanded', 'true');
  });
});
