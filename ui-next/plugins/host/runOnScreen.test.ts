import { describe, expect, it } from 'vitest';
import type { ActivityRecordLike } from '../../shell/panel/activity';
import type { Operation } from '../../shell/panel/operations/types';
import { task } from '../../shell/panel/operations/testing';
import type { ActionDialog } from './actions/run';
import { runOnScreen, type OnScreen } from './runOnScreen';

const address = (id: string) => ({ provider: 'p', authority: 'core', type: 'service', id, scope: [{ dimension: 'zone', value: 'a' }] });
const row = { id: 'first', attempt: { id: 'run', number: 2 }, subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', address: address('web') } } as unknown as Operation;
const NOTHING: OnScreen = { route: () => undefined, resourceRoute: () => undefined, dialog: () => null, records: () => [] };

describe('a run is on screen', () => {
  it('on the page of its object, whatever order the page has its parameters in', () => {
    const page = (params: Readonly<Record<string, string>>) => ({ plugin: 'alpha', contribution: 'service', params });
    const on = (id: string) => runOnScreen({ ...NOTHING, route: () => page({ connection: 'c-1', name: id, zone: 'a' }), resourceRoute: ({ reference }) => page({ zone: 'a', name: reference.address.id, connection: 'c-1' }) }, row);
    expect(on('web')).toBe(true);
    expect(on('db')).toBe(false);
  });

  it('in the dialog of its own failure, and of no other', () => {
    const record = { ...task('run'), source: { pluginID: 'alpha', connectionID: 'c-1', resource: { route: { connection: 'c-1' }, reference: { address: address('web') } } }, action: { id: 'restart' } } as unknown as ActivityRecordLike;
    const dialog = (action: string, id: string, kind: 'failure' | 'result' = 'failure', connection = 'c-1') => ({
      kind, about: { items: [{ ref: { action, target: { pluginID: 'alpha', route: { connection }, reference: { address: address(id) } } } }] },
    }) as unknown as ActionDialog;
    const on = (shown: ActionDialog) => runOnScreen({ ...NOTHING, dialog: () => shown, records: () => [record] }, row);
    expect(on(dialog('restart', 'web'))).toBe(true);
    expect([dialog('scale', 'web'), dialog('restart', 'db'), dialog('restart', 'web', 'result'), dialog('restart', 'web', 'failure', 'c-2')].map(on)).toEqual([false, false, false, false]);
  });
});
