import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { projectBulk } from './bulk';

const descriptor: ActionDescriptor = {
  id: 'restart',
  label: 'Restart',
  description: '',
  icon: '',
  scope: 'instance',
  effect: 'write',
  streaming: false,
  bulk: true,
};

it('names a bulk command by the host menu id form and the action id', () => {
  expect(projectBulk(descriptor)?.id).toBe('omniview.menu:bulk:restart');
});
