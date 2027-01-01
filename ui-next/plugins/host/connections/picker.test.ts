import { afterEach, describe, expect, it, vi } from 'vitest';
import { disconnectLabel, pickerOf, type PickerInput } from './picker';
import type { HostConnection } from '../../../shell/connections/types';

// The picker of the connection face (HM1): the plugin's own connections, by name, with the state each is in, and the one the face says marked as current.

const connection = (
  plugin: string,
  key: string,
  name: string,
  state: HostConnection['state'] = 'connected',
  reason?: string,
  detail?: string,
): HostConnection => ({ plugin, key, name, state, reason, detail });

const input = (over: Partial<PickerInput> = {}): PickerInput => ({
  plugin: 'acme',
  connections: [
    connection('acme', 'k1', 'north'),
    connection('acme', 'k2', 'south', 'unauthorized', 'The connection needs you to sign in.'),
    connection('other', 'k3', 'elsewhere'),
  ],
  named: undefined,
  text: undefined,
  icon: 'server',
  onOpen: () => undefined,
  onChoose: () => undefined,
  ...over,
});

afterEach(() => {
  vi.useRealTimers();
});

describe('the picker of the connection face', () => {
  it("lists the connections of the plugin on screen by name, with their states, and none of another plugin's", () => {
    const picker = pickerOf(input());

    expect(
      picker?.options.map((option) => [
        option.id,
        option.label,
        option.state.word,
        option.reason,
        option.busy,
      ]),
    ).toEqual([
      ['k1', 'north', 'Connected', undefined, false],
      ['k2', 'south', 'Needs sign-in', 'The connection needs you to sign in.', false],
    ]);
    expect(picker?.options.map((option) => option.state.role)).toEqual(['healthy', 'attention']);
  });

  it('says since when a connection the host lost has been so, once: in the sentence of a silent server, else before the line the host gave', () => {
    // The year is said once it is another one.
    vi.useFakeTimers({ toFake: ['Date'], now: Date.UTC(2026, 11, 20) });
    const silent: HostConnection = {
      ...connection(
        'acme',
        'k2',
        'south',
        'unreachable',
        'south does not answer since Dec 7, 2:32 PM.',
      ),
      since: Date.UTC(2026, 11, 7, 14, 32),
    };
    expect(pickerOf(input({ connections: [silent] }))?.options[0]?.reason).toBe(
      'south does not answer since Dec 7, 2:32 PM.',
    );

    const lost: HostConnection = {
      ...connection('acme', 'k1', 'north', 'unauthorized', 'The connection needs you to sign in.'),
      since: Date.UTC(2026, 11, 7, 14, 32),
    };
    const [option] = pickerOf(input({ connections: [lost] }))?.options ?? [];

    expect(option.state.word).toBe('Needs sign-in');
    // The clock of every "since" is one form: hours of 24, and the date when the day is another.
    expect(option.reason).toMatch(
      /^Since Dec 7, \d+:32 [AP]M \u00b7 The connection needs you to sign in\.$/,
    );
  });

  it("says the plugin's secondary text of a connection, and none for a connection the plugin gave none", () => {
    const picker = pickerOf(
      input({
        connections: [
          connection('acme', 'k1', 'north', 'connected', undefined, 'EKS \u00b7 us-east-1'),
          connection('acme', 'k2', 'south'),
        ],
      }),
    );

    expect(picker?.options.map((option) => [option.label, option.detail])).toEqual([
      ['north', 'EKS \u00b7 us-east-1'],
      ['south', undefined],
    ]);
  });

  it('says a connection that is being started as busy, in the word of that state', () => {
    const picker = pickerOf(
      input({ connections: [connection('acme', 'k1', 'north', 'connecting')] }),
    );

    expect(picker?.options[0]).toMatchObject({
      busy: true,
      state: { role: 'progress', word: 'Connecting…' },
    });
  });

  it('is none when the plugin has no connection the window knows: the face stays text', () => {
    expect(pickerOf(input({ plugin: 'nobody' }))).toBeUndefined();
  });

  it('marks the connection the route names as the current one', () => {
    expect(pickerOf(input({ named: 'k2' }))?.current).toBe('k2');
  });

  it("marks the one connection the face's text names when the route names none, and none when two share the name or the route's key is unknown", () => {
    expect(pickerOf(input({ text: 'north' }))?.current).toBe('k1');
    expect(pickerOf(input({ text: 'nobody' }))?.current).toBeUndefined();
    expect(pickerOf(input({ named: 'gone' }))?.current).toBeUndefined();
    const twins = [connection('acme', 'k1', 'prod'), connection('acme', 'k2', 'prod')];
    expect(pickerOf(input({ connections: twins, text: 'prod' }))?.current).toBeUndefined();
  });

  it("prefers the route's key to the face's text", () => {
    expect(pickerOf(input({ named: 'k2', text: 'north' }))?.current).toBe('k2');
  });

  it('offers the sign-in of the connection the face says where its login was refused, and not while something is done to it', () => {
    const onSignIn = vi.fn();
    const acts = (over: Parameters<typeof input>[0]) => pickerOf(input(over))?.actions ?? [];
    const [action, ...others] = acts({ named: 'k2', onSignIn });
    expect(action?.label).toBe('Sign in to south');
    expect(others).toEqual([]);
    action?.onSelect();
    expect(onSignIn).toHaveBeenCalledExactlyOnceWith('k2');
    expect(acts({ named: 'k1', onSignIn })).toEqual([]);
    expect(
      acts({
        named: 'k2',
        onSignIn,
        connections: [{ ...connection('acme', 'k2', 'south', 'unauthorized'), busy: 'checking' }],
      }),
    ).toEqual([]);
    // One whose login is not done has both ways, and a start under way can be left.
    const waits = acts({
      named: 'k1',
      onSignIn,
      onDisconnect: () => undefined,
      connections: [{ ...connection('acme', 'k1', 'north'), loggingIn: true }],
    });
    expect(waits.map(({ label }) => label)).toEqual(['Start over', 'Disconnect north']);
    waits[0]?.onSelect();
    expect(onSignIn).toHaveBeenLastCalledWith('k1');
    const onCancel = vi.fn();
    const leaves = acts({
      named: 'k1',
      onSignIn,
      onCancel,
      onDisconnect: () => undefined,
      connections: [{ ...connection('acme', 'k1', 'north', 'connecting'), busy: 'connecting' }],
    });
    expect(leaves.map(({ label }) => label)).toEqual(['Cancel']);
    leaves[0]?.onSelect();
    expect(onCancel).toHaveBeenCalledExactlyOnceWith('k1');
  });

  it('hands what was chosen and the opening to the window by key', () => {
    const onChoose = vi.fn();
    const onOpen = vi.fn();
    const picker = pickerOf(input({ onChoose, onOpen }));

    picker?.onOpen?.();
    picker?.onChoose('k2');

    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onChoose).toHaveBeenCalledWith('k2');
  });
});

describe('the command that disconnects', () => {
  it('is called with the name of the connection, a long one cut in the middle', () => {
    expect(disconnectLabel('north')).toBe('Disconnect north');
    const long = disconnectLabel(
      'arn:aws:eks:eu-central-1:123456789012:cluster/payments-production',
    );
    expect(long).toMatch(/^Disconnect arn:aws:eks:.{1,10}\u2026.*-production$/);
    expect(long.length).toBeLessThan(48);
  });

  it('says to what the page is changing while that connection starts, by its label, and no longer', () => {
    const connections = [
      connection('acme', 'k1', 'north', 'connected'),
      connection('acme', 'k2', 'south', 'connecting'),
    ];
    expect(pickerOf(input({ connections, named: 'k1', pending: 'k2' }))).toMatchObject({
      current: 'k1',
      pending: { id: 'k2', label: 'south' },
    });
    expect(pickerOf(input({ connections, named: 'k1' }))?.pending).toBeUndefined();
    expect(
      pickerOf(
        input({
          connections: [connections[0], connection('acme', 'k2', 'south', 'connected')],
          named: 'k1',
          pending: 'k2',
        }),
      )?.pending,
    ).toBeUndefined();
  });

  it('offers both editors of the chosen connection, the identity first', () => {
    const onEdit = vi.fn();
    const run = vi.fn();
    const picker = pickerOf(input({ named: 'k2', onEdit, edit: { label: 'Edit details…', run } }));

    expect(picker?.actions?.map(({ label }) => label).slice(0, 2)).toEqual([
      'Edit identity…',
      'Edit details…',
    ]);
    picker?.actions?.[0]?.onSelect();
    expect(onEdit).toHaveBeenCalledWith('k2');
  });

  it('edits the card of the connection that the face says, in the words of who keeps it', () => {
    const onEdit = vi.fn();
    const picker = pickerOf(input({ named: 'k2', edit: { label: 'Edit details…', run: onEdit } }));
    picker?.actions?.find(({ label }) => label === 'Edit details…')?.onSelect();
    expect(onEdit).toHaveBeenCalledWith('k2');
    expect(
      pickerOf(input({ named: 'gone', edit: { label: 'Edit details…', run: onEdit } }))?.actions,
    ).toBeUndefined();
  });
});
