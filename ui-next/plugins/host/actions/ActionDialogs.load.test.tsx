import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
import { createActionRunner, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

const native = vi.hoisted(() => ({ callHostAction: vi.fn(), startResourceAction: vi.fn() }));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({ ...await original<Record<string, unknown>>(), ...native }));
const part = vi.hoisted(() => ({ loadDialogPart: vi.fn(), preloadDialogPart: vi.fn() }));
vi.mock('./dialogPart', () => part);

const window_ = vi.hoisted(() => ({ reloadWindow: vi.fn() }));
vi.mock('./reload', () => window_);

beforeAll(installDialog);
beforeAll(async () => {
  await import('./ActionDialog');
});
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

const store: ActionStore = {
  current: () => true, subscribe: () => () => undefined,
  snapshot: () => 0, items: () => [], retain: () => () => undefined,
  invalidate: () => undefined, refreshAfterReset: () => undefined, retryFailedDiscovery: () => undefined,
  catalogToken: () => undefined, dispose: () => undefined,
  instanceDescriptors: () => [], typeCatalog: () => ({ state: 'unread', declared: new Map() }), typeLoad: () => undefined, registerBuiltinDelete: () => undefined, readHost: () => undefined, retryHost: () => undefined, hostState: () => 'ready', hostItems: () => [], hostEntry: () => undefined,
  requestAccess: () => () => undefined,
};

const action = (paramsSchema?: ActionItemV1['descriptor']['paramsSchema']): ActionItemV1 => ({
  ref: { action: 'scale', target: { pluginID: 'fixture', route: { connection: '' } } },
  descriptor: { id: 'scale', label: 'Scale', description: '', icon: '', scope: 'plugin', streaming: false, effect: 'read', paramsSchema, outputSchema: { type: 'object' } },
});

function setup() {
  const runner = createActionRunner(store);
  render(<ActionDialogs runner={runner} />);
  return runner;
}

const open = async (runner: ReturnType<typeof setup>, item: ActionItemV1) => {
  await act(async () => {
    triggerAction(runner, item, { subject: 'api' });
  });
};

const form = { type: 'object', additionalProperties: false, properties: { note: { type: 'string' } } } as const;

it('keeps the text of a result it could not draw as a dialog of its own', async () => {
  part.loadDialogPart.mockRejectedValue(new Error('offline'));
  native.callHostAction.mockResolvedValue({ kind: 'map', value: { phase: { kind: 'string', value: 'Ready' } } });
  const runner = setup();
  await act(async () => runner.runAction(action(), { subject: 'api' }));
  const dialog = await screen.findByRole('dialog', { name: 'Action finished' });
  expect(dialog).toHaveTextContent('Scale api');
  expect(dialog).toHaveTextContent('{"phase":"Ready"}');
  // Closed, so the next dialog asks for the part again.
  fireEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
});

it('says what was not started when its dialog did not load, and loads it again for the next action', async () => {
  part.loadDialogPart.mockRejectedValueOnce(new Error('offline')).mockImplementation(async () => import('./ActionDialog'));
  const runner = setup();
  await open(runner, action(form));
  const failed = await screen.findByRole('dialog', { name: 'Action not started' });
  expect(failed).toHaveTextContent('Scale api was not started.');
  // The native window never fetches a part of its own again: the way out is to load the window anew.
  fireEvent.click(within(failed).getByRole('button', { name: 'Reload window' }));
  expect(window_.reloadWindow).toHaveBeenCalledOnce();
  await act(async () => {
    fireEvent.click(within(failed).getByRole('button', { name: 'Cancel' }));
  });

  await open(runner, action(form));
  expect(await screen.findByRole('dialog', { name: 'Scale api' })).toBeVisible();
  expect(part.loadDialogPart).toHaveBeenCalledTimes(2);
});
