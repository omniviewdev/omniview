import { describe, expect, it } from 'vitest';
import type { ActivityRecordLike } from '../../../shell/panel/activity';
import type { Operation } from '../../../shell/panel/operations/types';
import { task } from '../../../shell/panel/operations/testing';
import type { ActionDialog } from '../actions/run';
import { runOnScreen, type OnScreen } from './runOnScreen';

const address = (id: string) => ({
  provider: 'p',
  authority: 'core',
  type: 'service',
  id,
  scope: [{ dimension: 'zone', value: 'a' }],
});
const row = {
  id: 'first',
  attempt: { id: 'run', number: 2 },
  subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', address: address('web') },
} as unknown as Operation;
const NOTHING: OnScreen = { dialog: () => null, records: () => [] };

describe('a run is on screen', () => {
  it('in the dialog of its own failure, and in the form that it sent back, and in no other', () => {
    const record = {
      ...task('run'),
      source: {
        pluginID: 'alpha',
        connectionID: 'c-1',
        resource: { route: { connection: 'c-1' }, reference: { address: address('web') } },
      },
      action: { id: 'restart' },
    } as unknown as ActivityRecordLike;
    const dialog = (
      action: string,
      id: string,
      kind: 'failure' | 'result' = 'failure',
      connection = 'c-1',
    ) =>
      ({
        kind,
        about: {
          items: [
            {
              ref: {
                action,
                target: {
                  pluginID: 'alpha',
                  route: { connection },
                  reference: { address: address(id) },
                },
              },
            },
          ],
        },
      }) as unknown as ActionDialog;
    const on = (shown: ActionDialog) =>
      runOnScreen({ ...NOTHING, dialog: () => shown, records: () => [record] }, row);
    const form = (refused: unknown) =>
      ({ ...dialog('restart', 'web'), kind: 'parameters', refused }) as unknown as ActionDialog;
    expect([dialog('restart', 'web'), form({ draft: {}, fields: {} })].map(on)).toEqual([
      true,
      true,
    ]);
    expect(on(form(undefined))).toBe(false);
    // A form says the refusal of what it sent, from when the run's record holds it; one that only waits says nothing yet.
    const sent = (more: Record<string, unknown>) =>
      ({ ...dialog('restart', 'web'), kind: 'parameters', ...more }) as unknown as ActionDialog;
    expect([sent({ failure: 'Refused.' }), sent({ sending: true })].map(on)).toEqual([true, false]);
    expect(
      runOnScreen(
        { dialog: () => sent({ sending: true }), records: () => [{ ...record, refused: true }] },
        row,
      ),
    ).toBe(true);
    expect(
      [
        dialog('scale', 'web'),
        dialog('restart', 'db'),
        dialog('restart', 'web', 'result'),
        dialog('restart', 'web', 'failure', 'c-2'),
      ].map(on),
    ).toEqual([false, false, false, false]);
  });
});
