import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
import { createActionRunner, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

// The dialogs' part has not loaded when this file starts: a file of its own, as the module remembers it once it has.
const native = vi.hoisted(() => ({ callHostAction: vi.fn(), startResourceAction: vi.fn() }));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));
const part = vi.hoisted(() => ({ loadDialogPart: vi.fn(), preloadDialogPart: vi.fn() }));
vi.mock('./dialogPart', () => part);

beforeAll(installDialog);
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

const store: ActionStore = {
  current: () => true,
  subscribe: () => () => undefined,
  snapshot: () => 0,
  items: () => [],
  retain: () => () => undefined,
  invalidate: () => undefined,
  reread: () => undefined,
  refreshAfterReset: () => undefined,
  retryFailedDiscovery: () => undefined,
  catalogToken: () => undefined,
  dispose: () => undefined,
  instanceDescriptors: () => [],
  typeCatalog: () => ({ state: 'unread', declared: new Map() }),
  typeLoad: () => undefined,
  registerBuiltinDelete: () => undefined,
  readHost: () => undefined,
  retryHost: () => undefined,
  hostState: () => 'ready',
  hostItems: () => [],
  hostEntry: () => undefined,
  requestAccess: () => () => undefined,
};

const action = (paramsSchema?: ActionItemV1['descriptor']['paramsSchema']): ActionItemV1 => ({
  ref: { action: 'scale', target: { pluginID: 'fixture', route: { connection: '' } } },
  descriptor: {
    id: 'scale',
    label: 'Scale',
    description: '',
    icon: '',
    scope: 'plugin',
    streaming: false,
    effect: 'read',
    paramsSchema,
    outputSchema: { type: 'object' },
  },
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

const form = {
  type: 'object',
  additionalProperties: false,
  properties: { note: { type: 'string' } },
} as const;

it('lets Escape cancel a dialog that has not come yet, so that it does not open later', async () => {
  part.loadDialogPart.mockReturnValue(new Promise(() => undefined));
  const runner = setup();
  await open(runner, action(form));
  expect(runner.getSnapshot()).not.toBeNull();
  await act(async () => {
    fireEvent.keyDown(document.body, { key: 'Escape' });
  });
  expect(runner.getSnapshot()).toBeNull();
});
