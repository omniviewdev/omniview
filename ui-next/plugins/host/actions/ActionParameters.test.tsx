import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ActionDescriptor, Schema, SchemaProperty, Value } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { assertHostActionRequestBudget } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { installDialog } from '../../../shell/palette/testing';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { heldDrafts } from '../../../shell/core/drafts';
import { ActionParameters, FACTS_AGAIN_MS } from './ActionParameters';
import { declaredFacts } from './formState';
import { emptyParameters, needsParameters } from '../../../shell/core/actions/parameters';
import type { ActionItemV1 } from './types';

beforeAll(installDialog);
afterEach(cleanup);

const descriptor: ActionDescriptor = {
  id: 'test.input',
  label: 'Test input',
  description: '',
  icon: '',
  scope: 'plugin',
  streaming: false,
  effect: 'read',
};

function item(paramsSchema: Schema): ActionItemV1 {
  return {
    descriptor: { ...descriptor, paramsSchema },
    ref: { action: descriptor.id, target: { pluginID: 'test', route: { connection: '' } } },
  };
}

function mount(schema: Schema, validate?: (action: ActionItemV1, input: Value) => void) {
  const onSubmit = vi.fn();
  const onCancel = vi.fn();
  const action = item(schema);
  const validateInput =
    validate === undefined
      ? undefined
      : (input: Value) => {
          validate(action, input);
        };

  const view = render(
    <ActionParameters
      item={action}
      validateInput={validateInput}
      onSubmit={onSubmit}
      onCancel={onCancel}
    />,
  );
  return { onSubmit, onCancel, ...view };
}

/** A field to type in: a text, or a whole number with its steppers. */
const typed = (
  name: string | RegExp,
  scope: Pick<typeof screen, 'queryByRole' | 'getByRole'> = screen,
) => scope.queryByRole('textbox', { name }) ?? scope.getByRole('spinbutton', { name });
const text = (
  name: string | RegExp,
  value: string,
  scope: Pick<typeof screen, 'queryByRole' | 'getByRole'> = screen,
) => fireEvent.change(typed(name, scope), { target: { value } });
const select = (root: HTMLElement, name: string, option: string) => {
  const field = within(root).getByRole('combobox', { name });
  const choice = within(field).getByRole<HTMLOptionElement>('option', { name: option });
  fireEvent.change(field, { target: { value: choice.value } });
};

const click = (name: string, scope: Pick<typeof screen, 'getByRole'> = screen) =>
  fireEvent.click(scope.getByRole('button', { name }));

it('marks a field that is refused while the form waits for its answer, keeps what was typed, and offers to cancel the run it waits for', () => {
  const action = item({ type: 'object', properties: { mode: { type: 'string', title: 'Mode' } } });
  const form = (sent: Partial<Parameters<typeof ActionParameters>[0]>) => (
    <ActionParameters item={action} onSubmit={vi.fn()} onCancel={vi.fn()} {...sent} />
  );
  const view = render(form({}));
  text('Mode', 'lots');
  view.rerender(form({ sending: true, stops: true }));
  expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
  view.rerender(
    form({ refused: { draft: { mode: 'lots' }, fields: { '/mode': 'Write a number.' } } }),
  );
  expect(typed('Mode')).toHaveValue('lots');
  expect(typed('Mode')).toHaveAccessibleDescription(
    expect.stringContaining('test says: “Write a number.”'),
  );
  // Sent again, and answered with something that names no field: the old mark goes.
  view.rerender(
    form({
      sending: true,
      stops: true,
      refused: { draft: { mode: 'lots' }, fields: { '/mode': 'Write a number.' } },
    }),
  );
  view.rerender(form({ failure: 'It changed.' }));
  expect(screen.queryByText('test says: “Write a number.”')).toBeNull();
});

it('distinguishes undeclared, closed empty, and open empty schemas', () => {
  expect(needsParameters(descriptor)).toBe(false);
  expect(emptyParameters(descriptor)).toEqual({ kind: 'null' });
  const closed = {
    ...descriptor,
    paramsSchema: { type: 'object', additionalProperties: false } as const,
  };
  expect(needsParameters(closed)).toBe(false);
  expect(emptyParameters(closed)).toEqual({ kind: 'map', value: {} });
  expect(needsParameters({ ...descriptor, paramsSchema: { type: 'object' } })).toBe(true);
  expect(
    needsParameters({
      ...closed,
      paramsSchema: { ...closed.paramsSchema, properties: { note: { type: 'string' } } },
    }),
  ).toBe(true);
});

it('prefills the current revision as read-only without binding a nested field of the same name', () => {
  const revision = '  opaque/007  ';
  const revisionField = { type: 'string', minLength: '1' } as const;
  const base = item({
    type: 'object',
    additionalProperties: false,
    required: ['expectedSourceRevision', 'options'],
    properties: {
      expectedSourceRevision: revisionField,
      options: {
        type: 'object',
        additionalProperties: false,
        required: ['expectedSourceRevision'],
        properties: { expectedSourceRevision: revisionField },
      },
    },
  });
  const action: ActionItemV1 = {
    ...base,
    descriptor: { ...base.descriptor, scope: 'instance' },
    expectedSourceRevision: revision,
  };
  const onSubmit = vi.fn();
  render(<ActionParameters item={action} onSubmit={onSubmit} onCancel={() => undefined} />);

  expect(
    screen.getByDisplayValue(revision, { trim: false, collapseWhitespace: false }),
  ).toHaveAttribute('readonly');
  expect(
    within(screen.getByRole('group', { name: /Options/ })).getByRole('textbox', {
      name: 'Expected source revision',
    }),
  ).toHaveFocus();
  text('Expected source revision', 'typed', within(screen.getByRole('group', { name: /Options/ })));
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      expectedSourceRevision: { kind: 'string', value: revision },
      options: {
        kind: 'map',
        value: { expectedSourceRevision: { kind: 'string', value: 'typed' } },
      },
    },
  });
});

it('submits nested tagged input with exact signed and unsigned bounds, false and an empty enum', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['bounds', 'enabled', 'mode'],
    properties: {
      bounds: {
        type: 'object',
        additionalProperties: false,
        required: ['low', 'high'],
        properties: {
          low: { type: 'integer', minimum: '-9223372036854775808' },
          high: {
            type: 'integer',
            minimum: '18446744073709551615',
            maximum: '18446744073709551615',
          },
        },
      },
      enabled: { type: 'boolean' },
      mode: { type: 'string', enum: ['', 'fast'] },
      note: { type: 'string' },
    },
  });
  const dialog = screen.getByRole('dialog');
  text(/^Low/, '-9223372036854775808');
  text(/^High/, '18446744073709551614');
  fireEvent.click(
    within(within(dialog).getByRole('radiogroup', { name: 'Enabled' })).getByRole('radio', {
      name: 'Off',
    }),
  );
  select(dialog, 'Mode', '(empty)');
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(typed(/^High/)).toHaveAccessibleDescription(/minimum/);
  expect(typed(/^High/)).toHaveFocus();
  text(/^High/, '18446744073709551615');
  fireEvent.keyDown(typed(/^High/), { key: 'Enter' });
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      bounds: {
        kind: 'map',
        value: {
          low: { kind: 'int64', value: '-9223372036854775808' },
          high: { kind: 'uint64', value: '18446744073709551615' },
        },
      },
      enabled: { kind: 'bool', value: false },
      mode: { kind: 'string', value: '' },
    },
  });
});

it('reports nonfinite values and checks decimal bounds against the transmitted double', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['ratio', 'note'],
    properties: {
      ratio: { type: 'number', maximum: '0.1' },
      note: { type: 'string', minLength: '2' },
    },
  });
  text(/^Ratio/, '1e309');
  text(/^Note/, '🧩');
  click('Test input');
  expect(screen.getByRole('textbox', { name: /^Ratio/ })).toHaveAccessibleDescription(/finite/);
  expect(screen.getByRole('textbox', { name: /^Note/ })).toHaveAccessibleDescription(
    /2 characters/,
  );
  text(/^Ratio/, '0.1');
  text(/^Note/, '🧩a');
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^Ratio/ })).toHaveAccessibleDescription(/maximum/);
  text(/^Ratio/, '0.0625');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { ratio: { kind: 'double', value: 0.0625 }, note: { kind: 'string', value: '🧩a' } },
  });
});

it('takes an integer only as an integer literal, sent as an exact integer and never as a double', () => {
  const { onSubmit } = mount({
    type: 'object',
    properties: { revision: { type: 'integer', minimum: '0' } },
  });
  text(/^Revision/, '18446744073709551616');
  click('Test input');
  expect(typed(/^Revision/)).toHaveAccessibleDescription(/64-bit range/);
  // A Helm rollback reads only an int64: `2e0` would reach it as a double and pick revision zero.
  for (const written of ['2e0', '1.5', '2.0', '1e24', '1.00010e2']) {
    text(/^Revision/, written);
    click('Test input');
    expect(typed(/^Revision/)).toHaveAccessibleDescription(/whole number/);
    expect(onSubmit).not.toHaveBeenCalled();
  }

  text(/^Revision/, '2');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { revision: { kind: 'int64', value: '2' } },
  });
});

it('refuses a decimal or an exponent that a double cannot keep, rather than rounding it', () => {
  const { onSubmit } = mount({ type: 'object', properties: { ratio: { type: 'number' } } });
  for (const lossy of ['9007199254740993.0', '1e-400', '0.30000000000000001']) {
    text(/^Ratio/, lossy);
    click('Test input');
    expect(screen.getByRole('textbox', { name: /^Ratio/ })).toHaveAccessibleDescription(
      /cannot be sent exactly/,
    );
    expect(onSubmit).not.toHaveBeenCalled();
  }

  text(/^Ratio/, '0.1');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { ratio: { kind: 'double', value: 0.1 } },
  });
});

it('gives enum values that would read alike labels that do not', () => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['mode'],
    properties: { mode: { type: 'string', enum: ['', '(empty)'] } },
  });
  const options = within(screen.getByRole('combobox', { name: /^Mode/ }))
    .getAllByRole('option')
    .map((option) => option.textContent);
  expect(options).toEqual(['""', '"(empty)"']);
  select(screen.getByRole('dialog'), 'Mode', '"(empty)"');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { mode: { kind: 'string', value: '(empty)' } },
  });
});

it('sends a pasted command of several lines exactly as it was typed', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['command'],
    properties: { command: { type: 'array', items: { type: 'string' } } },
  });
  const pasted = 'set -e\ntool list items  -A\n\techo "done"';
  click('Add Command');
  text('Item 1', pasted);
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { command: { kind: 'list', value: [{ kind: 'string', value: pasted }] } },
  });
});

it('enters the free-form members of an open object, such as Helm values or a debug container env, with untyped values as JSON', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['name'],
    properties: {
      name: { type: 'string' },
      values: { type: 'object', description: 'Override values' },
      env: { type: 'object' },
    },
  });
  text('Name', 'web');
  click('Add Values member');
  text('Values member 1 name', 'replicaCount');
  text('Values member 1 value', '3');
  click('Add Values member');
  text('Values member 2 name', 'image');
  text('Values member 2 value', '{"tag": "1.2", "pull": null, "ratio": 0.5}');
  click('Add Env member');
  text('Env member 1 name', 'HOME');
  text('Env member 1 value', '"/root"');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      name: { kind: 'string', value: 'web' },
      values: {
        kind: 'map',
        value: {
          replicaCount: { kind: 'int64', value: '3' },
          image: {
            kind: 'map',
            value: {
              tag: { kind: 'string', value: '1.2' },
              pull: { kind: 'null' },
              ratio: { kind: 'double', value: 0.5 },
            },
          },
        },
      },
      env: { kind: 'map', value: { HOME: { kind: 'string', value: '/root' } } },
    },
  });
});

it('sends an explicit empty string, and the elements of a list that names no element type, as the RBAC actions take them', () => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['resourceVersion'],
    properties: {
      resourceVersion: { type: 'string' },
      group: { type: 'string' },
      groups: { type: 'array' },
      filters: { type: 'array' },
    },
  });
  text('Resource version', '7');
  text('Group', 'apps');
  text('Group', '');
  click('Add Groups');
  text('Item 1', '""');
  click('Add Groups');
  text(/Item 2/, '"apps"');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      resourceVersion: { kind: 'string', value: '7' },
      group: { kind: 'string', value: '' },
      groups: {
        kind: 'list',
        value: [
          { kind: 'string', value: '' },
          { kind: 'string', value: 'apps' },
        ],
      },
    },
  });
});

it('leaves out an optional list that was added to and emptied again, as if nobody touched it', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['name'],
    properties: { name: { type: 'string' }, command: { type: 'array', items: { type: 'string' } } },
  });
  text('Name', 'debugger');
  click('Add Command');
  click('Remove Item 1');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { name: { kind: 'string', value: 'debugger' } },
  });
});

it.each([
  ['(empty)', ''],
  ['(empty string)', '(empty string)'],
])('distinguishes the enum literal %s from other options', (option, value) => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['mode'],
    properties: { mode: { type: 'string', enum: ['', '(empty string)'] } },
  });
  select(screen.getByRole('dialog'), 'Mode', option);
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { mode: { kind: 'string', value } },
  });
});

it('keeps array values in order and distinguishes removing an optional field from supplying a value', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['items'],
    properties: {
      items: { type: 'array', items: { type: 'integer' } },
      note: { type: 'string' },
      removed: { type: 'string' },
    },
  });
  text('Note', 'kept');
  text('Removed', 'not sent');
  click('Unset Removed');
  click('Add Items');
  click('Add Items');
  text('Item 1', '37');
  text('Item 2', '42');
  click('Remove Item 1');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      items: { kind: 'list', value: [{ kind: 'int64', value: '42' }] },
      note: { kind: 'string', value: 'kept' },
    },
  });
});

it('sends an empty list for a required list nobody added to, and an empty object for a required object nobody started', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    required: ['items', 'options'],
    properties: {
      items: { type: 'array', items: { type: 'string' } },
      options: {
        type: 'object',
        additionalProperties: false,
        properties: { verbose: { type: 'boolean' } },
      },
    },
  });
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { items: { kind: 'list', value: [] }, options: { kind: 'map', value: {} } },
  });
});

it('takes a required name the schema does not describe as any JSON value, and asks for it', () => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['unconstrained'],
    properties: { declared: { type: 'string' } },
  });
  text('Declared', 'declared');
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^Unconstrained/ })).toHaveAccessibleDescription(
    /Required/,
  );
  text(/^Unconstrained/, '[1, "two"]');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: {
      declared: { kind: 'string', value: 'declared' },
      unconstrained: {
        kind: 'list',
        value: [
          { kind: 'int64', value: '1' },
          { kind: 'string', value: 'two' },
        ],
      },
    },
  });
});

it('keeps the form open when tagged nesting exceeds the actual unary envelope depth', () => {
  let child: SchemaProperty = { type: 'array', items: { type: 'string' } };
  for (let depth = 0; depth < 30; depth++) {
    child = {
      type: 'object',
      additionalProperties: false,
      required: ['node'],
      properties: { node: child },
    };
  }

  // Only the input is measured: a schema is as deep as the input it describes, and would fail the envelope by itself.
  const { onSubmit } = mount(
    {
      type: 'object',
      additionalProperties: false,
      required: ['node'],
      properties: { node: child },
    },
    ({ ref, descriptor }, input) => {
      assertHostActionRequestBudget(ref.target.pluginID, {
        lane: 'unary',
        request: {
          route: ref.target.route,
          action: ref.action,
          expectedDescriptor: { ...descriptor, paramsSchema: undefined },
          input,
        },
      });
    },
  );
  click('Add Node');
  text('Item 1', 'keep my draft');
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('alert')).toHaveTextContent(/action request limit/i);
  expect(screen.getByRole('textbox', { name: 'Item 1' })).toHaveValue('keep my draft');
  click('Remove Item 1');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledOnce();
});

it('keeps a shared draft open when a bulk envelope exceeds the actual UTF-8 byte budget', () => {
  const { onSubmit } = mount(
    { type: 'object', required: ['note'], properties: { note: { type: 'string' } } },
    ({ ref, descriptor: d }, input) => {
      const route = { connection: 'local' };
      const expectedDescriptor = { ...d, scope: 'instance', effect: 'write', bulk: true } as const;
      assertHostActionRequestBudget(ref.target.pluginID, {
        lane: 'bulk',
        request: {
          requests: Array.from({ length: 50 }, (_, id) => ({
            route,
            action: ref.action,
            expectedDescriptor,
            input,
            reference: {
              address: {
                provider: 'test',
                authority: 'local',
                type: 'items',
                scope: [],
                id: String(id),
              },
            },
          })),
        },
      });
    },
  );
  const draft = 'é'.repeat(340_000);
  text(/^Note/, draft);
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('alert')).toHaveTextContent(/action request limit/i);
  expect(screen.getByRole('textbox', { name: /^Note/ })).toHaveValue(draft);
  text(/^Note/, 'short');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledOnce();
});

it('cancels through the dialog without submitting or keeping the prior draft', () => {
  const schema: Schema = {
    type: 'object',
    required: ['token'],
    properties: { token: { type: 'string' } },
  };
  const { onCancel, onSubmit, unmount } = mount(schema);
  text(/^Token/, 'private draft');
  fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
  expect(onCancel).toHaveBeenCalledOnce();
  expect(onSubmit).not.toHaveBeenCalled();
  unmount();
  mount(schema);
  expect(screen.getByRole('textbox', { name: /^Token/ })).toHaveValue('');
});

it("sends what the form holds when Enter is pressed in a parameter's text field, as the command does, and breaks the line with Shift", () => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['reason'],
    properties: { reason: { type: 'string' } },
  });
  const field = screen.getByRole('textbox', { name: /^Reason/ });
  fireEvent.change(field, { target: { value: 'Rotate certificates' } });
  expect(fireEvent.keyDown(field, { key: 'Enter', shiftKey: true })).toBe(true);
  expect(onSubmit).not.toHaveBeenCalled();
  fireEvent.keyDown(field, { key: 'Enter' });
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { reason: { kind: 'string', value: 'Rotate certificates' } },
  });
});

it('holds a required field back with a sentence on the field and puts the focus on it', () => {
  const { onSubmit } = mount({
    type: 'object',
    required: ['reason'],
    properties: { reason: { type: 'string' } },
  });
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('textbox', { name: /^Reason/ })).toHaveAccessibleDescription(/Required/);
  expect(screen.getByRole('textbox', { name: /^Reason/ })).toHaveFocus();
});

it('sends nothing, and offers no command that does, when the schema cannot be drawn as a form', () => {
  const nameless: Record<string, SchemaProperty> = Object.fromEntries([['', { type: 'string' }]]);
  const { onSubmit } = mount({ type: 'object', required: [], properties: nameless });
  expect(screen.getByRole('alert')).toHaveTextContent(/cannot be drawn/);
  fireEvent.click(screen.getByRole('button', { name: 'Test input' }));
  expect(onSubmit).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Test input' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
});

it('draws what a plugin wrote as visible escapes, never as the characters', () => {
  mount({
    type: 'object',
    properties: { ['name\u202eexe']: { type: 'string', description: 'line\u0007bell' } },
  });
  const field = screen.getByRole('textbox', { name: /name/ });
  expect(field.getAttribute('aria-label') ?? field.id).not.toContain('\u202e');
  expect(document.body.textContent).not.toMatch(/[\u202e\u0007]/);
  expect(document.body.textContent?.toLowerCase()).toContain('202e');
});

it('says an action takes nothing to enter when no field of its schema is one a person can fill', () => {
  const { onSubmit } = mount({ type: 'object', additionalProperties: false });
  expect(screen.queryByText('This action has no parameters.')).toBeNull();
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({ kind: 'map', value: {} });
});

it('keeps what was typed readable and the command off while the action cannot be sent', () => {
  const action = item({ type: 'object', properties: { key: { type: 'string' } } });
  const onSubmit = vi.fn();
  const view = render(<ActionParameters item={action} onSubmit={onSubmit} onCancel={vi.fn()} />);
  text('Key', 'team');
  view.rerender(
    <ActionParameters
      item={action}
      blocked="This action is no longer offered for this resource."
      onSubmit={onSubmit}
      onCancel={vi.fn()}
    />,
  );
  expect(screen.getByRole('alert')).toHaveTextContent(
    'This action is no longer offered for this resource.',
  );
  expect(screen.getByRole('textbox', { name: 'Key' })).toHaveValue('team');
  click('Test input');
  expect(onSubmit).not.toHaveBeenCalled();
});

it('tells of every edit, so that a submit which waits is dropped', () => {
  const onEdit = vi.fn();
  render(
    <ActionParameters
      item={item({ type: 'object', properties: { key: { type: 'string' } } })}
      onEdit={onEdit}
      onSubmit={vi.fn()}
      onCancel={vi.fn()}
    />,
  );
  text('Key', 'team');
  expect(onEdit).toHaveBeenCalledOnce();
});

it('says that the resource changed when the bound revision moves under an open form', () => {
  const action = item({
    type: 'object',
    required: ['expectedSourceRevision'],
    properties: { expectedSourceRevision: { type: 'string' }, chart: { type: 'string' } },
  });
  const at = (expectedSourceRevision: string): ActionItemV1 => ({
    ...action,
    descriptor: { ...action.descriptor, scope: 'instance' },
    expectedSourceRevision,
  });
  const onSubmit = vi.fn();
  const view = render(<ActionParameters item={at('1')} onSubmit={onSubmit} onCancel={vi.fn()} />);
  text('Chart', 'nginx');
  expect(
    screen.queryByText('This resource changed after the form opened. Check what you typed.'),
  ).toBeNull();
  view.rerender(<ActionParameters item={at('2')} onSubmit={onSubmit} onCancel={vi.fn()} />);
  expect(
    screen.getByText('This resource changed after the form opened. Check what you typed.'),
  ).toBeVisible();
  expect(screen.getByRole('textbox', { name: /^Expected source revision/ })).toHaveValue('2');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledWith({
    kind: 'map',
    value: {
      chart: { kind: 'string', value: 'nginx' },
      expectedSourceRevision: { kind: 'string', value: '2' },
    },
  });
});

const gadget = {
  address: {
    provider: 'test',
    authority: 'a',
    type: 'gadgets',
    scope: [{ dimension: 'zone', value: 'east' }],
    id: 'pump\u202e',
  },
  incarnation: '1',
};
const onGadget = (targets?: number) => {
  const action = item({ type: 'object', properties: { note: { type: 'string' } } });
  render(
    <ActionParameters
      item={{
        ...action,
        descriptor: { ...action.descriptor, label: 'Resize', effect: 'destructive' },
        ref: {
          action: descriptor.id,
          target: { pluginID: 'test', route: { connection: 'north' }, reference: gadget },
        },
      }}
      targets={targets}
      onSubmit={vi.fn()}
      onCancel={vi.fn()}
    />,
  );
};

it('names the action and its object, and sends with the action as its verb', () => {
  onGadget();
  const dialog = screen.getByRole('dialog', { name: 'Resize pump⟦U+202E⟧' });
  expect(within(dialog).getByRole('button', { name: 'Resize' })).toHaveAttribute(
    'data-ov-tone',
    'danger',
  );
  expect(within(dialog).queryByRole('button', { name: 'Test input' })).toBeNull();
  expect(within(dialog).queryByText('Action parameters')).toBeNull();
});

it('says how many objects a batch runs on, and the name of none of them', () => {
  onGadget(3);
  expect(screen.getByRole('dialog', { name: 'Resize: 3 resources' })).toBeVisible();
});

it('says keys as words, draws a whole number with steppers and a yes-or-no as its answers, and sends nothing that was not touched', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    properties: {
      gracePeriodSeconds: { type: 'integer', minimum: '-1' },
      ignoreDaemonSets: { type: 'boolean' },
      'app.example/note': { type: 'string' },
    },
  });
  expect(screen.getByRole('spinbutton', { name: 'Grace period seconds' })).toHaveAttribute(
    'placeholder',
    'Default',
  );
  expect(screen.getByRole('button', { name: 'Increase Grace period seconds' })).toBeVisible();
  expect(
    within(screen.getByRole('radiogroup', { name: 'Ignore daemon sets' })).getByRole('radio', {
      name: 'Default',
    }),
  ).toBeChecked();
  expect(screen.getByRole('textbox', { name: 'app.example/note' })).toHaveAttribute(
    'placeholder',
    'Default',
  );
  expect(screen.queryByText('Not set')).toBeNull();
  click('Test input');
  expect(onSubmit).toHaveBeenLastCalledWith({ kind: 'map', value: {} });
  // A step invents no start: from "Default" it would have sent 0, or the minimum, which nobody asked for.
  for (const name of ['Increase Grace period seconds', 'Decrease Grace period seconds']) {
    expect(screen.getByRole('button', { name })).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(screen.getByRole('button', { name }));
  }

  click('Test input');
  expect(onSubmit).toHaveBeenLastCalledWith({ kind: 'map', value: {} });
});

it.each([
  ['Cancel', 'Cancel web'],
  [' preview ', 'preview web'],
  ['Close', 'Close web'],
  ['   ', 'test.input'],
  ['​‎', 'test.input'],
  ['Restart‮ all', 'Restart⟦U+202E⟧ all'],
  ['Roll '.repeat(40), `${'Roll '.repeat(40).slice(0, 39)}…`],
])(
  'names the button of an action labelled %j so that it says what it does and is no other button',
  (label, button) => {
    const action = item({ type: 'object', properties: { note: { type: 'string' } } });
    render(
      <ActionParameters
        item={{ ...action, descriptor: { ...action.descriptor, label } }}
        subject="web"
        onSubmit={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    expect(screen.getAllByRole('button', { name: button })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Cancel' })).toHaveLength(1);
  },
);

it('reads where the action runs as part of the description of the form', () => {
  const names = new ConnectionNames();
  names.learn('test', 'c-1', 'North lab');
  const action = item({ type: 'object', properties: { note: { type: 'string' } } });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ActionParameters
        item={{
          ...action,
          ref: { ...action.ref, target: { pluginID: 'test', route: { connection: 'c-1' } } },
        }}
        names={names}
        onSubmit={vi.fn()}
        onCancel={vi.fn()}
      />
    </QueryClientProvider>,
  );
  expect(screen.getByRole('dialog')).toHaveAccessibleDescription(/North lab/);
});

it('names the button "Run Cancel" where an action labelled Cancel has no object to be named with', () => {
  const action = item({ type: 'object', properties: { note: { type: 'string' } } });
  render(
    <ActionParameters
      item={{ ...action, descriptor: { ...action.descriptor, label: 'Cancel' } }}
      onSubmit={vi.fn()}
      onCancel={vi.fn()}
    />,
  );
  expect(screen.getByRole('button', { name: 'Run Cancel' })).toBeVisible();
  expect(screen.getAllByRole('button', { name: 'Cancel' })).toHaveLength(1);
});

const standing = (replicas: string, most = '8'): Value => ({
  kind: 'map',
  value: {
    fields: {
      kind: 'map',
      value: {
        replicas: {
          kind: 'map',
          value: {
            current: { kind: 'int64', value: replicas },
            minimum: { kind: 'int64', value: '2' },
            maximum: { kind: 'int64', value: most },
            unit: { kind: 'string', value: 'replicas' },
            setBy: { kind: 'string', value: 'web-hpa' },
          },
        },
        grace: { kind: 'map', value: { current: { kind: 'int64', value: '30' } } },
      },
    },
  },
});
/** The marks on the slider of the one field that has bounds, as they read. */
const marks = () =>
  [...document.querySelectorAll('[data-ov-part="now"], [data-ov-part="marks"] > span')].map(
    (mark) => mark.textContent,
  );
const counts = () =>
  item({
    type: 'object',
    additionalProperties: false,
    required: ['replicas'],
    properties: {
      replicas: { type: 'integer', minimum: '0' },
      grace: { type: 'integer', minimum: '0' },
    },
  });

it('shows what stands now, sends the required field with it and leaves an optional one empty', async () => {
  const read = vi.fn<(signal: AbortSignal) => Promise<Value>>().mockResolvedValue(standing('3'));
  const onSubmit = vi.fn();
  const view = render(
    <ActionParameters
      item={counts()}
      state={{ version: '1', read }}
      onSubmit={onSubmit}
      onCancel={() => undefined}
    />,
  );
  await waitFor(() => {
    expect(marks()).toEqual(['now 3', 'min 2', 'max 8']);
  });
  // The marks say it once: no line repeats them, and who keeps the bounds is behind the field's mark.
  expect(screen.queryByText(/Now 3 replicas/)).toBeNull();
  expect(typed('Replicas')).toHaveAccessibleDescription(/now 3, min 2, max 8/);
  expect(typed('Replicas')).toHaveAccessibleDescription(/Set by web-hpa/);
  await waitFor(() => {
    expect(typed('Replicas')).toHaveProperty('value', '3');
  });
  expect(typed('Grace')).toHaveProperty('value', '');
  expect(screen.getByRole<HTMLInputElement>('slider', { name: 'Replicas' }).max).toBe('8');
  click('Test input');
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
    kind: 'map',
    value: { replicas: { kind: 'int64', value: '3' } },
  });
  // Past a bound the line says so, and not what stands again: the mark says that.
  text('Replicas', '20');
  expect(screen.getByText('Outside 2 to 8, set by web-hpa')).toBeDefined();
  view.unmount();
  expect(read.mock.calls[0]?.[0].aborted).toBe(true);
});

// The object was changed by somebody else meanwhile: the person's number stays in the field, and what stands is said beside it.
it('keeps the number of a form opened anew, and says the one that stands now', async () => {
  const read = vi
    .fn<(signal: AbortSignal) => Promise<Value>>()
    .mockResolvedValue(standing('9', '12'));
  render(
    <ActionParameters
      item={counts()}
      typed={{ replicas: '5' }}
      state={{ version: '1', read }}
      onSubmit={vi.fn()}
      onCancel={() => undefined}
    />,
  );
  await waitFor(() => {
    expect(marks()).toEqual(['now 9', 'min 2', 'max 12']);
  });
  expect(typed('Replicas')).toHaveProperty('value', '5');
});

it('gets a state from an object that changes faster than the read answers, one read at a time, and calls nothing current that is older than the object', async () => {
  const answers = [
    Promise.withResolvers<Value>(),
    Promise.withResolvers<Value>(),
    Promise.withResolvers<Value>(),
  ];
  const read = vi.fn<(signal: AbortSignal) => Promise<Value>>();
  for (const answer of answers) {
    read.mockReturnValueOnce(answer.promise);
  }

  const action = counts();
  const form = (version: string) => (
    <ActionParameters
      item={action}
      state={{ version, read }}
      onSubmit={() => undefined}
      onCancel={() => undefined}
    />
  );
  const answer = async (at: number, value: Value) => {
    await act(async () => {
      answers[at]?.resolve(value);
    });
  };

  const view = render(form('1'));
  view.rerender(form('2'));
  // The read in flight is left to answer: a change is not a reason to lose it.
  expect(read).toHaveBeenCalledTimes(1);
  await answer(0, standing('3'));
  expect(screen.getByText(/3 replicas when read · 2 to 8 · Set by web-hpa/)).toBeDefined();
  expect(screen.queryByText(/Now 3/)).toBeNull();
  expect(typed('Replicas')).toHaveProperty('value', '');
  expect(read).toHaveBeenCalledTimes(2);
  view.rerender(form('3'));
  await answer(1, standing('4'));
  expect(screen.getByText(/4 replicas when read/)).toBeDefined();
  expect(read).toHaveBeenCalledTimes(3);
  await answer(2, standing('5'));
  expect(marks()).toEqual(['now 5', 'min 2', 'max 8']);
  expect(typed('Replicas')).toHaveProperty('value', '5');
  expect(read).toHaveBeenCalledTimes(3);
});

it('keeps the last answer when a later read fails, says when a number is outside the bounds, and calls nothing current once nothing can be sent', async () => {
  const read = vi
    .fn<(signal: AbortSignal) => Promise<Value>>()
    .mockResolvedValueOnce(standing('3'))
    .mockRejectedValue(new Error('gone'));
  const action = counts();
  const form = (version: string, blocked?: string) => (
    <ActionParameters
      item={action}
      state={{ version, read }}
      blocked={blocked}
      onSubmit={() => undefined}
      onCancel={() => undefined}
    />
  );
  const view = render(form('1'));
  await waitFor(() => {
    expect(typed('Replicas')).toHaveProperty('value', '3');
  });
  await act(async () => {
    view.rerender(form('2'));
  });
  expect(typed('Replicas')).toHaveProperty('value', '3');
  expect(screen.getByText(/3 replicas when read · 2 to 8 · Set by web-hpa/)).toBeDefined();
  // What the host knows, and nothing of what will follow: at 0 an autoscaler may well stand still.
  for (const outside of ['20', '1', '0']) {
    text('Replicas', outside);
    expect(screen.getByText(/3 replicas when read · Outside 2 to 8, set by web-hpa/)).toBeDefined();
  }

  view.rerender(form('2', 'This resource was deleted.'));
  expect(screen.queryByText(/replicas/)).toBeNull();
});

it('calls nothing current from the moment the object moves on, and keeps the last answer when a later one cannot be read', async () => {
  const later = Promise.withResolvers<Value>();
  const read = vi
    .fn<(signal: AbortSignal) => Promise<Value>>()
    .mockResolvedValueOnce(standing('3'))
    .mockReturnValue(later.promise);
  const action = counts();
  const form = (version: string) => (
    <ActionParameters
      item={action}
      state={{ version, read }}
      onSubmit={() => undefined}
      onCancel={() => undefined}
    />
  );
  const view = render(form('1'));
  await waitFor(() => {
    expect(typed('Replicas')).toHaveProperty('value', '3');
  });
  view.rerender(form('2'));
  expect(screen.queryByText(/Now 3/)).toBeNull();
  expect(screen.getByText(/3 replicas when read/)).toBeDefined();
  await act(async () => {
    later.resolve({ kind: 'null' });
  });
  expect(screen.getByText(/3 replicas when read · 2 to 8/)).toBeDefined();
  expect(typed('Replicas')).toHaveProperty('value', '3');
});

it('keeps the form without state for an answer it cannot hold to the schema', async () => {
  const action = item({
    type: 'object',
    additionalProperties: false,
    required: ['replicas'],
    properties: { replicas: { type: 'integer' } },
  });
  const bad: Value = {
    kind: 'map',
    value: {
      fields: {
        kind: 'map',
        value: {
          replicas: { kind: 'map', value: { current: { kind: 'string', value: 'three' } } },
        },
      },
    },
  };
  const read = vi.fn(async () => bad);
  render(
    <ActionParameters
      item={action}
      state={{ version: '1', read }}
      onSubmit={() => undefined}
      onCancel={() => undefined}
    />,
  );
  await act(async () => {
    await read.mock.results[0]?.value;
  });
  expect(typed('Replicas')).toHaveProperty('value', '');
  expect(screen.queryByText(/Now /)).toBeNull();
});

it('takes no Enter that is still held from before the form was there for the press of its button', () => {
  const { onSubmit } = mount({
    type: 'object',
    additionalProperties: false,
    properties: { replicas: { type: 'integer' } },
  });
  text(/^Replicas/, '3');
  expect(fireEvent.keyDown(typed(/^Replicas/), { key: 'Enter', repeat: true })).toBe(false);
  expect(onSubmit).not.toHaveBeenCalled();
  fireEvent.keyDown(typed(/^Replicas/), { key: 'Enter' });
  expect(onSubmit).toHaveBeenCalledOnce();
});

it('submits a form whose run destroys from no field and no switch, only by its button, and a form that writes from its number', () => {
  const schema: Schema = {
    type: 'object',
    properties: {
      wipe: { type: 'boolean', default: 'true' },
      grace: { type: 'integer' },
      reason: { type: 'string' },
    },
  };
  const press = (effect: 'write' | 'destructive') => {
    const onSubmit = vi.fn();
    const view = render(
      <ActionParameters
        item={{ ...item(schema), descriptor: { ...item(schema).descriptor, effect } }}
        onSubmit={onSubmit}
        onCancel={() => undefined}
      />,
    );
    text(/^Grace/, '5');
    for (const control of [
      screen.getByRole('switch', { name: 'Wipe' }),
      typed(/^Grace/),
      typed(/^Reason/),
    ]) {
      for (const chord of [{}, { ctrlKey: true }, { metaKey: true }]) {
        fireEvent.keyDown(control, { key: 'Enter', ...chord });
      }
    }

    return { onSubmit, view };
  };

  const destroys = press('destructive');
  expect(destroys.onSubmit).not.toHaveBeenCalled();
  click('Test input');
  expect(destroys.onSubmit).toHaveBeenCalledOnce();
  destroys.view.unmount();

  const writes = press('write');
  writes.onSubmit.mockClear();
  fireEvent.keyDown(typed(/^Grace/), { key: 'Enter' });
  expect(writes.onSubmit).toHaveBeenCalledOnce();
});

it('draws the lines a form-state read declares before its answer, fills them with it and says Not known of what it left out', async () => {
  const answer = Promise.withResolvers<Value>();
  const read = vi.fn(async () => answer.promise);
  const facts = declaredFacts({
    type: 'object',
    properties: {
      facts: {
        type: 'object',
        required: ['evicted', 'budgets', 'localData', 'unowned'],
        properties: {
          unowned: { type: 'object', title: 'No owner' },
          evicted: { type: 'object', title: 'Moved' },
          budgets: { type: 'object', title: 'Blocked' },
          localData: { type: 'object', title: 'Local data' },
          unsaid: { type: 'object', title: 'Not required, so no line' },
        },
      },
    },
  });
  render(
    <ActionParameters
      item={item({ type: 'object', properties: { force: { type: 'boolean', default: 'false' } } })}
      state={{ version: '1', read, facts }}
      onSubmit={vi.fn()}
      onCancel={() => undefined}
    />,
  );
  const rows = () =>
    [...document.querySelectorAll('[data-ov-part="key-value"] [data-ov-part="row"]')].map((row) =>
      [...row.children].map((cell) => cell.textContent).join(': '),
    );
  expect(rows()).toEqual(['Moved: …', 'Blocked: …', 'Local data: …', 'No owner: …']);

  const text = (value: string): Value => ({ kind: 'string', value });
  const fact = (value: string, detail?: string, tone?: string): Value => ({
    kind: 'map',
    value: {
      value: text(value),
      ...(detail === undefined ? {} : { detail: text(detail) }),
      ...(tone === undefined ? {} : { tone: text(tone) }),
    },
  });
  await act(async () => {
    answer.resolve({
      kind: 'map',
      value: {
        fields: { kind: 'map', value: {} },
        facts: {
          kind: 'map',
          value: {
            evicted: fact('9 items'),
            budgets: fact('2 items', 'guard allows 0', 'error'),
            localData: fact('<b>1</b>'),
            undeclared: fact('5'),
          },
        },
      },
    });
  });
  expect(rows()).toEqual([
    'Moved: 9 items',
    'Blocked: 2 itemsguard allows 0',
    'Local data: Not known',
    'No owner: Not known',
  ]);
  expect(
    document
      .querySelector('[data-ov-part="key-value"] [data-ov-role]')
      ?.getAttribute('data-ov-role'),
  ).toBe('error');
});

it('says Not known on every declared line when the read fails, and draws no lines for an action that declares none', async () => {
  const read = vi.fn(async () => Promise.reject(new Error('forbidden')));
  const facts = [{ key: 'evicted', label: 'Moved' }];
  const view = render(
    <ActionParameters
      item={item({ type: 'object' })}
      state={{ version: '1', read, facts }}
      onSubmit={vi.fn()}
      onCancel={() => undefined}
    />,
  );
  await act(async () => undefined);
  expect(screen.getByText('Not known')).toBeTruthy();
  view.unmount();
  render(
    <ActionParameters
      item={item({ type: 'object' })}
      state={{ version: '1', read }}
      onSubmit={vi.fn()}
      onCancel={() => undefined}
    />,
  );
  await act(async () => undefined);
  expect(document.querySelector('[data-ov-part="key-value"]')).toBeNull();
});

it('reads the lines again while the form stands, not while a press is held, and says Not known when a later read fails', async () => {
  vi.useFakeTimers();
  try {
    const said = (value: string): Value => ({
      kind: 'map',
      value: {
        fields: { kind: 'map', value: {} },
        facts: {
          kind: 'map',
          value: { evicted: { kind: 'map', value: { value: { kind: 'string', value } } } },
        },
      },
    });
    const read = vi
      .fn<(signal: AbortSignal) => Promise<Value>>()
      .mockResolvedValueOnce(said('60 items'))
      .mockResolvedValueOnce(said('200 items'))
      .mockRejectedValue(new Error('gone'));
    const facts = [{ key: 'evicted', label: 'Moved' }];
    const view = render(
      <ActionParameters
        item={item({ type: 'object' })}
        state={{ version: '1', read, facts }}
        onSubmit={vi.fn()}
        onCancel={() => undefined}
      />,
    );
    const line = () =>
      document.querySelector('[data-ov-part="key-value"] [data-ov-part="value"]')?.textContent;
    const pass = async () =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(FACTS_AGAIN_MS);
      });
    await act(async () => undefined);
    expect(line()).toBe('60 items');

    fireEvent.pointerDown(screen.getByRole('button', { name: 'Cancel' }));
    await pass();
    await pass();
    expect([read.mock.calls.length, line()]).toEqual([1, '60 items']);
    fireEvent.pointerUp(window);

    await pass();
    expect([read.mock.calls.length, line()]).toEqual([2, '200 items']);
    await pass();
    expect([read.mock.calls.length, line()]).toEqual([3, 'Not known']);

    // A form that is gone reads nothing more.
    view.unmount();
    await pass();
    expect(read).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
  }
});

it('reads once for a form whose read declares no line', async () => {
  vi.useFakeTimers();
  try {
    const read = vi.fn(async (): Promise<Value> => ({
      kind: 'map',
      value: { fields: { kind: 'map', value: {} } },
    }));
    render(
      <ActionParameters
        item={item({ type: 'object' })}
        state={{ version: '1', read }}
        onSubmit={vi.fn()}
        onCancel={() => undefined}
      />,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FACTS_AGAIN_MS * 4);
    });
    expect(read).toHaveBeenCalledOnce();
  } finally {
    vi.useRealTimers();
  }
});

const counted = (value: string): Value => ({
  kind: 'map',
  value: {
    fields: { kind: 'map', value: {} },
    facts: {
      kind: 'map',
      value: { evicted: { kind: 'map', value: { value: { kind: 'string', value } } } },
    },
  },
});
const countedLine = () =>
  document.querySelector('[data-ov-part="key-value"] [data-ov-part="value"]')?.textContent;
const passes = async (ms = FACTS_AGAIN_MS) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

/** A form of counted lines whose reads are answered by hand. */
function counting() {
  const asked: Array<{
    readonly signal: AbortSignal;
    readonly answer: (value: string) => Promise<void>;
  }> = [];
  const read = vi.fn(async (signal: AbortSignal) => {
    const reply = Promise.withResolvers<Value>();
    asked.push({
      signal,
      answer: async (value) =>
        act(async () => {
          reply.resolve(counted(value));
        }),
    });
    return reply.promise;
  });
  const facts = [{ key: 'evicted', label: 'Moved' }];
  // One object, as a dialog keeps its action: only the version moves.
  const action = item({ type: 'object' });
  const form = (version: string) => (
    <ActionParameters
      item={action}
      state={{ version, read, facts }}
      onSubmit={vi.fn()}
      onCancel={() => undefined}
    />
  );
  return { asked, read, form, view: render(form('1')) };
}

it('knows a press that began before the first answer, shows that answer after the release and reads nothing meanwhile', async () => {
  vi.useFakeTimers();
  try {
    const { asked } = counting();
    fireEvent.pointerDown(document.body, { pointerId: 1 });
    await asked[0].answer('60 items');
    expect(countedLine()).toBe('…');
    await passes(FACTS_AGAIN_MS * 3);
    expect(asked).toHaveLength(1);
    fireEvent.pointerUp(window, { pointerId: 1 });
    expect(countedLine()).toBe('60 items');
    await passes();
    expect(asked).toHaveLength(2);
  } finally {
    vi.useRealTimers();
  }
});

it('keeps an answer that comes during a press for after it, and takes a released key for no released pointer', async () => {
  vi.useFakeTimers();
  try {
    const { asked } = counting();
    await asked[0].answer('60 items');
    await passes();
    fireEvent.keyDown(document.body, { code: 'ShiftLeft', key: 'Shift' });
    fireEvent.pointerDown(document.body, { pointerId: 1 });
    await asked[1].answer('200 items');
    fireEvent.keyUp(document.body, { code: 'ShiftLeft', key: 'Shift' });
    expect(countedLine()).toBe('60 items');
    await passes(FACTS_AGAIN_MS * 2);
    expect(asked).toHaveLength(2);
    fireEvent.pointerUp(window, { pointerId: 1 });
    expect(countedLine()).toBe('200 items');

    // A window that loses the focus hears no release: it holds nothing from then on.
    fireEvent.keyDown(document.body, { code: 'Space', key: ' ' });
    fireEvent.pointerDown(document.body, { pointerId: 2 });
    fireEvent.blur(window);
    await passes();
    expect(asked).toHaveLength(3);
  } finally {
    vi.useRealTimers();
  }
});

it('arms the next read after the one under way has settled, and ends none by its clock', async () => {
  vi.useFakeTimers();
  try {
    const { asked, form, view } = counting();
    await asked[0].answer('60 items');
    await passes(FACTS_AGAIN_MS - 1000);
    view.rerender(form('2'));
    await passes(FACTS_AGAIN_MS * 2);
    expect(asked).toHaveLength(2);
    expect(asked[1].signal.aborted).toBe(false);
    await asked[1].answer('90 items');
    expect(countedLine()).toBe('90 items');

    // A version that moves on while a read by the clock is under way waits for it too.
    await passes();
    view.rerender(form('3'));
    expect(asked).toHaveLength(3);
    expect(asked[2].signal.aborted).toBe(false);
    await asked[2].answer('91 items');
    expect(asked).toHaveLength(4);
  } finally {
    vi.useRealTimers();
  }
});

it('is busy while its answer is awaited: nothing is sent by a second press or by Enter, and the refusal stands under the fields', () => {
  const onSubmit = vi.fn();
  const action = item({ type: 'object', properties: { note: { type: 'string' } } });
  const form = (sending: boolean, failure?: string) => (
    <ActionParameters
      item={action}
      typed={{ note: 'five' }}
      sending={sending}
      failure={failure}
      onSubmit={onSubmit}
      onCancel={vi.fn()}
    />
  );
  const view = render(form(true));
  const primary = screen.getByRole('button', { name: 'Test input' });
  expect([primary.getAttribute('aria-busy'), primary.getAttribute('aria-disabled')]).toEqual([
    'true',
    'true',
  ]);
  fireEvent.click(primary);
  fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' });
  expect(onSubmit).not.toHaveBeenCalled();
  view.rerender(form(false, 'Refused by a rule.'));
  const notice = screen.getByRole('alert');
  expect(notice.textContent).toContain('Refused by a rule.');
  expect(
    screen.getByRole('textbox').compareDocumentPosition(notice) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  // With the buttons, outside what scrolls: a form that fills the window would otherwise hold the line below what is in view.
  expect([
    notice.closest('[data-ov-part="footer"]') === null,
    notice.closest('[data-ov-part="body"]'),
  ]).toEqual([false, null]);
});

// What is typed in the dialog and not sent is asked about before its window goes; a form as it opened is not.
it('holds what a person typed as a draft of the window, and nothing for a form that holds only its defaults', () => {
  const held = () => heldDrafts().map((draft) => draft.title);
  const view = mount({
    type: 'object',
    properties: { note: { type: 'string' } },
    additionalProperties: false,
  });
  expect(held()).toEqual([]);
  text('Note', 'by hand');
  expect(held()).toHaveLength(1);
  text('Note', '');
  expect(held()).toEqual([]);
  text('Note', 'again');
  view.unmount();
  expect(held()).toEqual([]);
});

it('does not hold what the action’s own read filled in', async () => {
  const action = item({
    type: 'object',
    required: ['note'],
    properties: { note: { type: 'string' } },
    additionalProperties: false,
  });
  const read = async () =>
    ({
      kind: 'map',
      value: {
        fields: {
          kind: 'map',
          value: {
            note: { kind: 'map', value: { current: { kind: 'string', value: 'as it is' } } },
          },
        },
      },
    }) satisfies Value;
  render(
    <ActionParameters
      item={action}
      state={{ read, version: '1' }}
      onSubmit={() => undefined}
      onCancel={() => undefined}
    />,
  );
  await waitFor(() => {
    expect(typed(/^Note/)).toHaveValue('as it is');
  });
  expect(heldDrafts()).toEqual([]);
  text(/^Note/, 'by hand');
  expect(heldDrafts()).toHaveLength(1);
});

it.each(['true', 'false'])(
  'does not hold a required switch that starts at %s and was pressed and pressed back',
  (stated) => {
    mount({
      type: 'object',
      required: ['force'],
      properties: { force: { type: 'boolean', default: stated } },
      additionalProperties: false,
    });
    fireEvent.click(screen.getByRole('switch', { name: /^Force/ }));
    expect(heldDrafts()).toHaveLength(1);
    fireEvent.click(screen.getByRole('switch', { name: /^Force/ }));
    expect(heldDrafts()).toEqual([]);
  },
);

it('does not hold a value that was typed as the default states it', () => {
  mount({
    type: 'object',
    properties: { note: { type: 'string', default: '"as usual"' } },
    additionalProperties: false,
  });
  text(/^Note/, 'as usual');
  expect(heldDrafts()).toEqual([]);
  text(/^Note/, 'as usual, and more');
  expect(heldDrafts()).toHaveLength(1);
});

it('starts a field that names a path with what stands, sends only what the person changed, and says what an emptied one does', async () => {
  const path = (member: string) => ({ type: 'string' as const, path: `/spec/${member}` });
  const action = item({
    type: 'object',
    properties: {
      cpu: path('cpu'),
      memory: path('memory'),
      disk: path('disk'),
      gpu: path('gpu'),
      mode: { ...path('mode'), enum: ['auto'] },
      note: { type: 'string' },
    },
  });
  const current = (value: string): Value => ({
    kind: 'map',
    value: { current: { kind: 'string', value } },
  });
  const stands = (value: string): Value => ({
    kind: 'map',
    value: { stands: { kind: 'string', value } },
  });
  const read = vi.fn(async (): Promise<Value> => ({
    kind: 'map',
    value: {
      fields: {
        kind: 'map',
        value: {
          cpu: current('96'),
          memory: current('64Gi'),
          disk: stands('differs'),
          gpu: stands('unknown'),
          mode: current('manual'),
        },
      },
    },
  }));
  const onSubmit = vi.fn();
  render(
    <ActionParameters
      item={action}
      state={{ version: undefined, host: true, read }}
      onSubmit={onSubmit}
      onCancel={vi.fn()}
    />,
  );
  await waitFor(() => {
    expect(typed(/^Cpu/)).toHaveValue('96');
  });
  expect(typed(/^Disk/)).toHaveProperty('placeholder', 'Stays as is');
  expect(typed(/^Note/)).toHaveProperty('placeholder', 'Default');
  for (const [name, said] of [
    [/^Cpu/, 'Now 96'],
    [/^Disk/, 'Differs'],
    [/^Gpu/, 'Not known'],
  ] as const) {
    expect(typed(name).closest('[data-ov-part]')?.parentElement?.textContent).toContain(said);
  }

  // Nothing typed, nothing held, and nothing sent: a value left as it stood is not written back.
  expect(heldDrafts()).toEqual([]);
  click('Test input');
  expect(onSubmit.mock.lastCall?.[0]).toEqual({ kind: 'map', value: {} });
  text(/^Cpu/, '128');
  text(/^Memory/, '');
  click('Test input');
  expect(onSubmit.mock.lastCall?.[0]).toEqual({
    kind: 'map',
    value: { cpu: { kind: 'string', value: '128' } },
  });
  expect(typed(/^Memory/)).toHaveProperty('placeholder', 'Stays as is');
  // Typed back to what stood, it is the person's own value, and is sent.
  text(/^Cpu/, '96');
  click('Test input');
  expect(onSubmit.mock.lastCall?.[0]).toEqual({
    kind: 'map',
    value: { cpu: { kind: 'string', value: '96' } },
  });
});
