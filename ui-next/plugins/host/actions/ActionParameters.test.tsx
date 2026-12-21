import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ActionDescriptor, Schema, SchemaProperty, Value } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { assertHostActionRequestBudget } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { installDialog } from '../../../shell/palette/testing';
import { ActionParameters } from './ActionParameters';
import { emptyParameters, needsParameters } from './parameters';
import type { ActionItemV1 } from './types';

beforeAll(installDialog);
afterEach(cleanup);

const descriptor: ActionDescriptor = {
  id: 'test.input', label: 'Test input', description: '', icon: '', scope: 'plugin', streaming: false, effect: 'read',
};

function item(paramsSchema: Schema): ActionItemV1 {
  return { descriptor: { ...descriptor, paramsSchema }, ref: { action: descriptor.id, target: { pluginID: 'test', route: { connection: '' } } } };
}

function mount(schema: Schema, validate?: (action: ActionItemV1, input: Value) => void) {
  const onSubmit = vi.fn();
  const onCancel = vi.fn();
  const action = item(schema);
  const validateInput = validate === undefined ? undefined : (input: Value) => {
    validate(action, input); 
  };

  const view = render(<ActionParameters item={action} validateInput={validateInput} onSubmit={onSubmit} onCancel={onCancel} />);
  return { onSubmit, onCancel, ...view };
}

const text = (name: string | RegExp, value: string, scope: Pick<typeof screen, 'getByRole'> = screen) => fireEvent.change(scope.getByRole('textbox', { name }), { target: { value } });
const select = (root: HTMLElement, name: string, option: string) => {
  const field = within(root).getByRole('combobox', { name });
  const choice = within(field).getByRole<HTMLOptionElement>('option', { name: option });
  fireEvent.change(field, { target: { value: choice.value } });
};

const click = (name: string, scope: Pick<typeof screen, 'getByRole'> = screen) => fireEvent.click(scope.getByRole('button', { name }));

it('distinguishes undeclared, closed empty, and open empty schemas', () => {
  expect(needsParameters(descriptor)).toBe(false);
  expect(emptyParameters(descriptor)).toEqual({ kind: 'null' });
  const closed = { ...descriptor, paramsSchema: { type: 'object', additionalProperties: false } as const };
  expect(needsParameters(closed)).toBe(false);
  expect(emptyParameters(closed)).toEqual({ kind: 'map', value: {} });
  expect(needsParameters({ ...descriptor, paramsSchema: { type: 'object' } })).toBe(true);
  expect(needsParameters({ ...closed, paramsSchema: { ...closed.paramsSchema, properties: { note: { type: 'string' } } } })).toBe(true);
});

it('prefills the current revision as read-only without binding a nested field of the same name', () => {
  const revision = '  opaque/007  ';
  const revisionField = { type: 'string', minLength: '1' } as const;
  const base = item({
    type: 'object', additionalProperties: false, required: ['expectedSourceRevision', 'options'],
    properties: {
      expectedSourceRevision: revisionField,
      options: { type: 'object', additionalProperties: false, required: ['expectedSourceRevision'], properties: { expectedSourceRevision: revisionField } },
    },
  });
  const action: ActionItemV1 = {
    ...base, descriptor: { ...base.descriptor, scope: 'instance' }, expectedSourceRevision: revision,
  };
  const onSubmit = vi.fn();
  render(<ActionParameters item={action} onSubmit={onSubmit} onCancel={() => undefined} />);

  expect(screen.getByDisplayValue(revision, { trim: false, collapseWhitespace: false })).toHaveAttribute('readonly');
  expect(within(screen.getByRole('group', { name: /options/ })).getByRole('textbox', { name: 'expectedSourceRevision' })).toHaveFocus();
  text('expectedSourceRevision', 'typed', within(screen.getByRole('group', { name: /options/ })));
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {
    expectedSourceRevision: { kind: 'string', value: revision },
    options: { kind: 'map', value: { expectedSourceRevision: { kind: 'string', value: 'typed' } } },
  } });
});

it('submits nested tagged input with exact signed and unsigned bounds, false and an empty enum', () => {
  const { onSubmit } = mount({
    type: 'object', additionalProperties: false, required: ['bounds', 'enabled', 'mode'],
    properties: {
      bounds: {
        type: 'object', additionalProperties: false, required: ['low', 'high'], properties: {
          low: { type: 'integer', minimum: '-9223372036854775808' },
          high: { type: 'integer', minimum: '18446744073709551615', maximum: '18446744073709551615' },
        },
      },
      enabled: { type: 'boolean' }, mode: { type: 'string', enum: ['', 'fast'] }, note: { type: 'string' },
    },
  });
  const dialog = screen.getByRole('dialog');
  text(/^low/, '-9223372036854775808');
  text(/^high/, '18446744073709551614');
  select(dialog, 'enabled', 'false');
  select(dialog, 'mode', '(empty)');
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^high/ })).toHaveAccessibleDescription(/minimum/);
  expect(screen.getByRole('textbox', { name: /^high/ })).toHaveFocus();
  text(/^high/, '18446744073709551615');
  fireEvent.keyDown(screen.getByRole('textbox', { name: /^high/ }), { key: 'Enter' });
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {
    bounds: { kind: 'map', value: {
      low: { kind: 'int64', value: '-9223372036854775808' }, high: { kind: 'uint64', value: '18446744073709551615' },
    } },
    enabled: { kind: 'bool', value: false }, mode: { kind: 'string', value: '' },
  } });
});

it('reports nonfinite values and checks decimal bounds against the transmitted double', () => {
  const { onSubmit } = mount({
    type: 'object', additionalProperties: false, required: ['ratio', 'note'], properties: {
      ratio: { type: 'number', maximum: '0.1' }, note: { type: 'string', minLength: '2' },
    },
  });
  text(/^ratio/, '1e309');
  text(/^note/, '🧩');
  click('Continue');
  expect(screen.getByRole('textbox', { name: /^ratio/ })).toHaveAccessibleDescription(/finite/);
  expect(screen.getByRole('textbox', { name: /^note/ })).toHaveAccessibleDescription(/2 characters/);
  text(/^ratio/, '0.1');
  text(/^note/, '🧩a');
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^ratio/ })).toHaveAccessibleDescription(/maximum/);
  text(/^ratio/, '0.0625');
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {
    ratio: { kind: 'double', value: 0.0625 }, note: { kind: 'string', value: '🧩a' },
  } });
});

it('allows explicit integral doubles in an integer schema without rounding plain large integers', () => {
  const { onSubmit } = mount({ type: 'object', required: ['count'], properties: { count: { type: 'integer' } } });
  text(/^count/, '18446744073709551616');
  click('Continue');
  expect(screen.getByRole('textbox', { name: /^count/ })).toHaveAccessibleDescription(/64-bit range/);
  for (const fractional of ['1.5', '1.0000000000000001', '1e-400', '1000e-4', '1.00010e2']) {
    text(/^count/, fractional);
    click('Continue');
    expect(screen.getByRole('textbox', { name: /^count/ })).toHaveAccessibleDescription(/whole number/);
    expect(onSubmit).not.toHaveBeenCalled();
  }

  text(/^count/, '1e24');
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: { count: { kind: 'double', value: 1e24 } } });
});

it.each([['(empty)', ''], ['(empty string)', '(empty string)']])('distinguishes the enum literal %s from other options', (option, value) => {
  const { onSubmit } = mount({
    type: 'object', required: ['mode'], properties: { mode: { type: 'string', enum: ['', '(empty string)'] } },
  });
  select(screen.getByRole('dialog'), 'mode', option);
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: { mode: { kind: 'string', value } } });
});

it('keeps array values in order and distinguishes removing an optional field from supplying a value', () => {
  const { onSubmit } = mount({
    type: 'object', additionalProperties: false, required: ['items'], properties: {
      items: { type: 'array', items: { type: 'integer' } }, note: { type: 'string' }, removed: { type: 'string' },
    },
  });
  text('note', 'kept');
  text('removed', 'not sent');
  text('removed', '');
  click('Add items');
  click('Add items');
  text('Item 1', '37');
  text('Item 2', '42');
  click('Remove Item 1');
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {
    items: { kind: 'list', value: [{ kind: 'int64', value: '42' }] }, note: { kind: 'string', value: 'kept' },
  } });
});

it('sends an empty list for a required list nobody added to, and an empty object for a required object nobody started', () => {
  const { onSubmit } = mount({
    type: 'object', additionalProperties: false, required: ['items', 'options'], properties: {
      items: { type: 'array', items: { type: 'string' } },
      options: { type: 'object', additionalProperties: false, properties: { verbose: { type: 'boolean' } } },
    },
  });
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {
    items: { kind: 'list', value: [] }, options: { kind: 'map', value: {} },
  } });
});

it('names what it cannot edit and sends nothing that the person could not see', () => {
  const { onSubmit } = mount({ type: 'object', required: ['unconstrained'], properties: { declared: { type: 'string' }, free: { type: 'object' } } });
  expect(screen.getByRole('group', { name: 'free' })).toHaveTextContent('Not edited here');
  expect(screen.getByRole('group', { name: /unconstrained/ })).toHaveTextContent('Not edited here');
  text('declared', 'declared');
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('group', { name: /unconstrained/ })).toHaveTextContent(/cannot be entered here/);
});

it('keeps the form open when tagged nesting exceeds the actual unary envelope depth', () => {
  let child: SchemaProperty = { type: 'array', items: { type: 'string' } };
  for (let depth = 0; depth < 30; depth++) {
    child = { type: 'object', additionalProperties: false, required: ['node'], properties: { node: child } };
  }

  // Only the input is measured: a schema is as deep as the input it describes, and would fail the envelope by itself.
  const { onSubmit } = mount({
    type: 'object', additionalProperties: false, required: ['node'], properties: { node: child },
  }, ({ ref, descriptor }, input) => {
    assertHostActionRequestBudget(ref.target.pluginID, {
      lane: 'unary', request: { route: ref.target.route, action: ref.action, expectedDescriptor: { ...descriptor, paramsSchema: undefined }, input },
    }); 
  });
  click('Add node');
  text('Item 1', 'keep my draft');
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('alert')).toHaveTextContent(/action request limit/i);
  expect(screen.getByRole('textbox', { name: 'Item 1' })).toHaveValue('keep my draft');
  click('Remove Item 1');
  click('Continue');
  expect(onSubmit).toHaveBeenCalledOnce();
});

it('keeps a shared draft open when a bulk envelope exceeds the actual UTF-8 byte budget', () => {
  const { onSubmit } = mount({
    type: 'object', required: ['note'], properties: { note: { type: 'string' } },
  }, ({ ref, descriptor: d }, input) => {
    const route = { connection: 'local' };
    const expectedDescriptor = { ...d, scope: 'instance', effect: 'write', bulk: true } as const;
    assertHostActionRequestBudget(ref.target.pluginID, {
      lane: 'bulk', request: { requests: Array.from({ length: 50 }, (_, id) => ({
        route, action: ref.action, expectedDescriptor, input,
        reference: { address: { provider: 'test', authority: 'local', type: 'items', scope: [], id: String(id) } },
      })) },
    });
  });
  const draft = 'é'.repeat(340_000);
  text(/^note/, draft);
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('alert')).toHaveTextContent(/action request limit/i);
  expect(screen.getByRole('textbox', { name: /^note/ })).toHaveValue(draft);
  text(/^note/, 'short');
  click('Continue');
  expect(onSubmit).toHaveBeenCalledOnce();
});

it('cancels through the dialog without submitting or keeping the prior draft', () => {
  const schema: Schema = { type: 'object', required: ['token'], properties: { token: { type: 'string' } } };
  const { onCancel, onSubmit, unmount } = mount(schema);
  text(/^token/, 'private draft');
  fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
  expect(onCancel).toHaveBeenCalledOnce();
  expect(onSubmit).not.toHaveBeenCalled();
  unmount();
  mount(schema);
  expect(screen.getByRole('textbox', { name: /^token/ })).toHaveValue('');
});

it('sends what the form holds when Enter is pressed in a field, as the Continue command does', () => {
  const { onSubmit } = mount({ type: 'object', required: ['reason'], properties: { reason: { type: 'string' } } });
  const field = screen.getByRole('textbox', { name: /^reason/ });
  fireEvent.change(field, { target: { value: 'Rotate certificates' } });
  fireEvent.keyDown(field, { key: 'Enter' });
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: { reason: { kind: 'string', value: 'Rotate certificates' } } });
});

it('holds a required field back with a sentence on the field and puts the focus on it', () => {
  const { onSubmit } = mount({ type: 'object', required: ['reason'], properties: { reason: { type: 'string' } } });
  click('Continue');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^reason/ })).toHaveAccessibleDescription(/Required/);
  expect(screen.getByRole('textbox', { name: /^reason/ })).toHaveFocus();
});

it('sends nothing, and offers no command that does, when the schema cannot be drawn as a form', () => {
  const nameless: Record<string, SchemaProperty> = Object.fromEntries([['', { type: 'string' }]]);
  const { onSubmit } = mount({ type: 'object', required: [], properties: nameless });
  expect(screen.getByRole('alert')).toHaveTextContent(/cannot be drawn/);
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Continue' })).toHaveAttribute('aria-disabled', 'true');
});

it('draws what a plugin wrote as visible escapes, never as the characters', () => {
  mount({ type: 'object', properties: { ['name\u202eexe']: { type: 'string', description: 'line\u0007bell' } } });
  const field = screen.getByRole('textbox', { name: /name/ });
  expect(field.getAttribute('aria-label') ?? field.id).not.toContain('\u202e');
  expect(document.body.textContent).not.toMatch(/[\u202e\u0007]/);
  expect(document.body.textContent?.toLowerCase()).toContain('202e');
});

it('says an action takes nothing to enter when no field of its schema is one a person can fill', () => {
  const { onSubmit } = mount({ type: 'object', additionalProperties: false });
  expect(screen.getByText('This action has no parameters.')).toBeVisible();
  click('Continue');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {} });
});
