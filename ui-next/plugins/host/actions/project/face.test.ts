import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { actionFace, previewLabel } from './face';

const action = (more: Partial<ActionDescriptor>): ActionDescriptor => ({
  id: 'one',
  label: 'Scale',
  description: '',
  icon: '',
  scope: 'instance',
  effect: 'write',
  streaming: false,
  ...more,
});
const form = {
  type: 'object',
  properties: { replicas: { type: 'integer' } },
  additionalProperties: false,
} as const;

it('says with "…" that a form follows, once, and is red only where nothing is asked first', () => {
  expect(actionFace(action({}))).toEqual({ label: 'Scale', destructive: false });
  expect(actionFace(action({ paramsSchema: form }))).toEqual({
    label: 'Scale…',
    destructive: false,
  });
  expect(actionFace(action({ label: 'Debug…', paramsSchema: form })).label).toBe('Debug…');
  expect(actionFace(action({ effect: 'destructive' })).destructive).toBe(true);
  expect(actionFace(action({ effect: 'destructive', paramsSchema: form }))).toEqual({
    label: 'Scale…',
    destructive: false,
  });
  const none = { type: 'object', additionalProperties: false } as const;
  expect(actionFace(action({ paramsSchema: none })).label).toBe('Scale');
});

it('names a preview in sentence case, and leaves an abbreviation alone', () => {
  expect(previewLabel('Pause rollout')).toBe('Preview pause rollout');
  expect(previewLabel('DNS flush')).toBe('Preview DNS flush');
});
