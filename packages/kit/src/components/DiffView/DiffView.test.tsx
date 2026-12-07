import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { instantFromDate } from '../TimeAxis/instant';
import { DiffView, type DiffViewProps } from './DiffView';
import * as examples from './DiffView.examples';
import { diffRecords } from './diffRecords';
import type { DiffEnd, DiffGroup, DiffRecord, DiffRow } from './types';

const at = (iso: string) => instantFromDate(new Date(iso));
const A: DiffEnd = { label: 'Version A', at: at('2026-12-04T14:19:41Z'), state: 'present' };
const B: DiffEnd = { label: 'Version B', at: at('2026-12-07T08:50:20Z'), state: 'present' };

const DETAILS = diffRecords({ Status: 'Running', Restarts: 1, Address: '10.0.3.51', Image: 'app:1' }, { Status: 'Running', Restarts: 2, Address: '10.0.3.51', Image: 'app:1' });
const LABELS = diffRecords({ tier: 'backend', app: 'checkout' }, { debug: 'on', app: 'checkout' }, { code: true });
const GROUPS: DiffGroup[] = [
  { id: 'details', title: 'Recorded details', ...DETAILS },
  { id: 'labels', title: 'Labels', ...LABELS },
];

type ReadyProps = Extract<DiffViewProps, { state: 'ready' }>;
const ready = (props: Partial<ReadyProps> = {}): ReactElement => (
  <DiffView
    state="ready"
    aria-label="Compare versions of checkout-api"
    timeZone="UTC"
    before={props.before ?? A}
    after={props.after ?? B}
    groups={props.groups ?? GROUPS}
    arrangement={props.arrangement}
    showUnchanged={props.showUnchanged}
    onShowUnchangedChange={props.onShowUnchangedChange}
    onShowOmitted={props.onShowOmitted}
  />
);

/** The group of a row, by the sentence that names it. */
const row = (name: string) => screen.getByRole('group', { name });

describe('DiffView ready', () => {
  it('names the two versions in a header, with their times in the zone it is given', () => {
    render(ready());
    const ends = screen.getByRole('group', { name: 'Versions compared' });
    expect(ends.textContent).toContain('Version A');
    expect(ends.textContent).toContain('Dec 4, 14:19:41');
    expect(ends.textContent).toContain('Version B');
    expect(ends.textContent).toContain('Dec 7, 08:50:20');
    expect(screen.getByRole('group', { name: 'Compare versions of checkout-api' })).toBeDefined();
  });

  it('writes each row as one sentence, and reads the word and never the sign', () => {
    const { container } = render(ready());
    expect(row('Changed: Restarts, from 1 to 2.').textContent).toContain('Changed');
    expect(row('Added: debug, on.')).toBeDefined();
    expect(row('Removed: tier, was backend.')).toBeDefined();
    expect([...container.querySelectorAll('[data-ov-part="row"] > [aria-hidden="true"]')].map((sign) => sign.textContent)).toEqual(['\u2260', '+', '\u2212']);
  });

  it('puts the counts in the heading of each group, added first, and collapses a group from its heading', async () => {
    const user = userEvent.setup();
    render(ready());
    expect(screen.getByRole('button', { name: /Recorded details/ }).textContent).toContain('1 changed');
    const labels = screen.getByRole('button', { name: /Labels/ });
    expect(labels.textContent).toContain('1 added \u00b7 1 removed');
    await user.click(labels);
    expect(screen.queryByRole('group', { name: 'Added: debug, on.' })).toBeNull();
    await user.click(labels);
    expect(screen.getByRole('group', { name: 'Added: debug, on.' })).toBeDefined();
  });

  it('counts what did not change, with names, and lists it with its values when asked', async () => {
    const user = userEvent.setup();
    const { container } = render(ready());
    expect(container.querySelector('[data-ov-part="unchanged"]')?.textContent).toBe('3 unchanged: Status, Address, Image');
    await user.click(screen.getByRole('checkbox', { name: 'Show unchanged' }));
    expect(row('Unchanged: Status, Running')).toBeDefined();
    expect(row('Unchanged: Image, app:1')).toBeDefined();
    await user.click(screen.getByRole('checkbox', { name: 'Show unchanged' }));
    expect(screen.queryByRole('group', { name: 'Unchanged: Status, Running' })).toBeNull();
  });

  it('leaves the choice to a caller that keeps it', async () => {
    const user = userEvent.setup();
    const onShowUnchangedChange = vi.fn();
    render(ready({ showUnchanged: false, onShowUnchangedChange }));
    await user.click(screen.getByRole('checkbox', { name: 'Show unchanged' }));
    expect(onShowUnchangedChange).toHaveBeenCalledWith(true);
    expect(screen.queryByRole('group', { name: 'Unchanged: Status, Running' })).toBeNull();
  });

  it('says there are no differences only when both versions were read in full and neither end is a time that was not observed', () => {
    const same: DiffGroup[] = [{ id: 'details', title: 'Recorded details', ...diffRecords({ a: 1 }, { a: 1 }) }];
    const { rerender } = render(ready({ groups: same }));
    expect(screen.getByRole('status').textContent).toContain('No differences between these versions');
    rerender(ready({ groups: same, after: { ...B, state: 'not-observed' } }));
    expect(screen.queryByText('No differences between these versions')).toBeNull();
    expect(screen.getByRole('status').textContent).toContain('No differences were recorded.');
    expect(screen.getByRole('status').textContent).toContain('unknown, not absent');
    expect(screen.getByRole('group', { name: 'Versions compared' }).textContent).toContain('Not observed');
  });

  it('writes a version that does not exist as removed, and does not repeat a word the label already has', () => {
    render(ready({ after: { label: 'Removed', at: B.at, state: 'removed' } }));
    const ends = screen.getByRole('group', { name: 'Versions compared' });
    expect(ends.textContent?.match(/Removed/g)).toHaveLength(1);
  });

  it('draws a time that is not known as a dash and never invents one', () => {
    render(ready({ before: { label: 'Version A', state: 'not-observed' } }));
    const ends = screen.getByRole('group', { name: 'Versions compared' });
    expect(within(ends).getByLabelText('No time')).toBeDefined();
  });

  it('carries a note on a row, in the sentence and on screen, with the span and without a time', () => {
    const note = 'Changed while the app was not observing (Dec 6, 22:40 to Dec 7, 08:50). When is unknown.';
    const rows: DiffRow[] = DETAILS.rows.map((each) => ({ ...each, note }));
    render(ready({ groups: [{ id: 'details', title: 'Recorded details', ...DETAILS, rows }] }));
    expect(row(`Changed: Restarts, from 1 to 2. ${note}`).textContent).toContain('When is unknown.');
  });

  it('says that a value is not recorded and why, and never draws it as an empty or an equal one', () => {
    const rows: DiffRow[] = [
      { id: 'node', key: 'Node', status: 'changed', before: { kind: 'value', value: 'ip-10-0-3-17' }, after: { kind: 'unknown', reason: 'Not recorded for this kind' } },
      { id: 'secret', key: 'Value', status: 'changed', before: { kind: 'unknown', reason: 'Recorded by name only' }, after: { kind: 'unknown', reason: 'Recorded by name only' } },
    ];
    const { container } = render(ready({ groups: [{ id: 'details', title: 'Recorded details', rows, unchanged: { count: 0 } }] }));
    expect(row('Changed: Node, from ip-10-0-3-17 to Not recorded for this kind.')).toBeDefined();
    expect(container.querySelectorAll('[data-ov-part="unknown"]')).toHaveLength(3);
    expect(container.querySelectorAll('[data-ov-part="value"]')).toHaveLength(1);
  });

  it('offers the rows a group left out, and says how many there are, or says it left them out when nothing can be asked', async () => {
    const user = userEvent.setup();
    const onShowOmitted = vi.fn();
    const many = diffRecords({}, Object.fromEntries(Array.from({ length: 52 }, (_, index) => [`k${String(index)}`, index])), { limit: 2 });
    const groups: DiffGroup[] = [{ id: 'labels', title: 'Labels', ...many }];
    const { rerender } = render(ready({ groups, onShowOmitted }));
    expect(screen.getByRole('button', { name: /Labels/ }).textContent).toContain('52 added');
    await user.click(screen.getByRole('button', { name: 'Show all 52 changed labels' }));
    expect(onShowOmitted).toHaveBeenCalledWith('labels');
    rerender(ready({ groups }));
    expect(screen.queryByRole('button', { name: /Show all/ })).toBeNull();
    expect(document.querySelector('[data-ov-part="omitted"]')?.textContent).toBe('50 more changed not shown');
  });
});

describe('DiffView values', () => {
  const before: DiffRecord = {
    text: 'a',
    count: 1,
    flag: false,
    list: [1, 2],
    object: { a: 1 },
    containers: [
      { name: 'app', image: 'x:1', ports: [80] },
      { name: 'side', image: 'y:1' },
    ],
    env: { MODE: 'live', REGION: 'north-1' },
    args: ['--serve', '--verbose'],
  };
  const after: DiffRecord = {
    text: 'b',
    count: '1',
    flag: true,
    list: [1, 3],
    object: { a: 2 },
    containers: [
      { name: 'app', image: 'x:2', ports: [80, 443] },
      { name: 'side', image: 'y:1' },
    ],
    env: { MODE: 'canary', REGION: 'north-1', TRACE: 'on' },
    args: ['--serve', '--quiet'],
  };
  const groups: DiffGroup[] = [{ id: 'spec', title: 'Spec', ...diffRecords(before, after) }];

  it('writes a string as it is, and a number, a boolean, a list and an object as the values they are', () => {
    render(ready({ groups: [{ id: 'spec', title: 'Spec', ...diffRecords({ text: 'a', flag: false, list: ['x'] }, { text: 'b', flag: true, list: 'y' }) }] }));
    expect(row('Changed: text, from a to b.')).toBeDefined();
    expect(row('Changed: flag, from false to true.')).toBeDefined();
    expect(row('Changed: list, from ["x"] to y.')).toBeDefined();
  });

  it('writes text that could be taken for another kind of value in quotes, so that 1 and "1" never look alike', () => {
    const { container } = render(ready({ groups }));
    expect(row('Changed: count, from 1 to "1".')).toBeDefined();
    const sides = [...container.querySelectorAll('[data-ov-part="row"]')].find((each) => each.getAttribute('aria-label')?.startsWith('Changed: count'));
    expect([...(sides?.querySelectorAll('[data-ov-part="value"]') ?? [])].map((value) => value.textContent)).toEqual(['Before: 1', 'After: "1"']);
  });

  it('draws an object that changed as rows inside the row, key by key, and a list item by item', () => {
    render(ready({ groups }));
    const env = row('Changed: env. 1 changed, 1 added.');
    expect(within(env).getByRole('group', { name: 'Changed: MODE, from live to canary.' })).toBeDefined();
    expect(within(env).getByRole('group', { name: 'Added: TRACE, on.' })).toBeDefined();
    const args = row('Changed: args. 1 added, 1 removed.');
    expect(within(args).getByRole('group', { name: 'Removed: Item 2, was --verbose.' })).toBeDefined();
    expect(within(args).getByRole('group', { name: 'Added: Item 2, --quiet.' })).toBeDefined();
    const containers = row('Changed: containers. 1 changed.');
    const item = within(containers).getByRole('group', { name: 'Changed: Item 1. 2 changed.' });
    expect(within(item).getByRole('group', { name: 'Changed: image, from x:1 to x:2.' })).toBeDefined();
    expect(within(item).getByRole('group', { name: 'Changed: ports. 1 added.' })).toBeDefined();
  });

  it('writes a value past its limit cut, and says how many characters it left out', () => {
    const long = 'x'.repeat(700);
    const { container } = render(ready({ groups: [{ id: 'spec', title: 'Spec', ...diffRecords({ big: 'a' }, { big: long }) }] }));
    const value = container.querySelectorAll('[data-ov-part="value"]')[1];
    expect(value?.textContent).toContain('x'.repeat(600));
    expect(value?.textContent).toContain('\u2026 100 more characters');
    expect(value?.textContent).not.toContain('x'.repeat(601));
  });

  it('draws an empty string as the dash that is named Empty, so that it is not read as nothing', () => {
    render(ready({ groups: [{ id: 'spec', title: 'Spec', ...diffRecords({ note: 'a' }, { note: '' }) }] }));
    expect(screen.getByLabelText('Empty text')).toBeDefined();
    expect(row('Changed: note, from a to empty.')).toBeDefined();
  });
});

describe('DiffView states', () => {
  it('keeps the two ends and a busy status while it reads', () => {
    render(<DiffView state="loading" timeZone="UTC" before={A} after={B} />);
    expect(screen.getByRole('status', { name: 'Loading comparison' }).getAttribute('aria-busy')).toBe('true');
    expect(screen.getByRole('group', { name: 'Versions compared' }).textContent).toContain('Dec 4, 14:19:41');
  });

  it('fails as a whole, with an alert that says nothing is shown and a way to try again', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    render(<DiffView state="failed" message="Version B could not be read." onRetry={onRetry} />);
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('These versions couldn\u2019t be compared.');
    expect(alert.textContent).toContain('Version B could not be read. Nothing is shown, because half a comparison would mislead.');
    expect(screen.queryByRole('group', { name: 'Versions compared' })).toBeNull();
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe('DiffView zone', () => {
  it('writes the times of the two ends in UTC when the zone is utc, and in the zone local means otherwise', () => {
    const { rerender } = render(<DiffView state="loading" zone="utc" timeZone="America/Chicago" before={A} after={B} />);
    expect(screen.getByRole('group', { name: 'Versions compared' }).textContent).toContain('Dec 4, 14:19:41');
    rerender(<DiffView state="loading" timeZone="America/Chicago" before={A} after={B} />);
    expect(screen.getByRole('group', { name: 'Versions compared' }).textContent).toContain('Dec 4, 08:19:41');
  });

  it('says the year of the earlier end when it is not the year of the later one', () => {
    const old: DiffEnd = { label: 'Version A', at: at('2025-12-31T23:00:00Z'), state: 'present' };
    render(<DiffView state="loading" zone="utc" before={old} after={B} />);
    const ends = screen.getByRole('group', { name: 'Versions compared' });
    expect(ends.textContent).toContain('Dec 31, 2025, 23:00:00');
    expect(ends.textContent).toContain('Dec 7, 08:50:20');
  });
});

describe('DiffView copy', () => {
  it('copies the group under the focus, one line for each row with its sign and its word, and the whole comparison from anywhere else', () => {
    const { container } = render(ready());
    const setData = vi.fn();
    fireEvent.copy(screen.getByRole('button', { name: /Labels/ }), { clipboardData: { setData } });
    expect(setData).toHaveBeenLastCalledWith('text/plain', ['Labels (1 added \u00b7 1 removed)', '+ Added: debug: on', '\u2212 Removed: tier: backend', '1 unchanged: app'].join('\n'));
    fireEvent.copy(container.firstElementChild!, { clipboardData: { setData } });
    const whole = String(setData.mock.lastCall?.[1]);
    expect(whole).toContain('Recorded details (1 changed)\n\u2260 Changed: Restarts: 1 \u2192 2');
    expect(whole).toContain('Labels (1 added \u00b7 1 removed)');
  });
});

describe('DiffView as a part', () => {
  it('has closed props', () => {
    // Types only: these are never rendered.
    // @ts-expect-error className is not a prop of a kit part
    const withClass: DiffViewProps = { state: 'loading', before: A, after: B, className: 'x' };
    // @ts-expect-error a failed comparison has a retry
    const noRetry: DiffViewProps = { state: 'failed', message: 'x' };
    // @ts-expect-error a changed row has both sides or the rows of what differs inside it
    const half: DiffRow = { id: 'a', key: 'a', status: 'changed', before: { kind: 'value', value: 1 } };
    expect([withClass, noRetry, half]).toHaveLength(3);
  });

  it('renders every example, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => `${name}: ${violation.id}`)).toEqual([]);
      unmount();
    }
  });
});
