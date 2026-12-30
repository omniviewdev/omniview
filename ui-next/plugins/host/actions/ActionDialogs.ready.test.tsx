import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, expect, it } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import './ActionDialog';
import { ActionDialogs } from './ActionDialogs';
import { loadDialogPart } from './dialogPart';
import { createActionRunner, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

beforeAll(installDialog);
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

const form = {
  type: 'object',
  additionalProperties: false,
  properties: { note: { type: 'string' } },
} as const;

// React holds what follows a fallback back for up to 300 ms: a part that was asked for ahead has none.
it('draws the first dialog in the press that opens it when its part was asked for ahead', async () => {
  await loadDialogPart();
  const runner = setup();
  act(() => {
    triggerAction(runner, action(form), { subject: 'api' });
  });
  expect(screen.getByRole('dialog', { name: 'Scale api' })).toBeInTheDocument();
});
