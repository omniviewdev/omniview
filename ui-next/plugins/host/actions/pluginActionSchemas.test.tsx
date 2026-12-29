import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { cleanup, render } from '@testing-library/react';
import { SchemaForm, type SchemaFormField, type SchemaFormItem } from '@omniviewdev/kit';
import type { ActionScope, Schema, SchemaProperty } from '@omniviewdev/runtime/ui/v2';
import { afterEach, expect, it } from 'vitest';
import { requiresSourceRevision } from '../../../shell/core/actions/parameters';
import { schemaAdditional, schemaFields } from '../../../shell/core/actions/schemaModel';

afterEach(cleanup);

type Entry = { readonly id: string; readonly scope: ActionScope; readonly paramsSchema: Schema };

/** The input schema of every action of a first-party plugin's catalog, at the commit `source` names, in neutral words (see the file). */
const { actions } = JSON.parse(
  readFileSync(resolve(__dirname, 'testdata/plugin-action-schemas.json'), 'utf8'),
) as { readonly actions: readonly Entry[] };

const withInput = actions.filter(
  ({ paramsSchema }) => Object.keys(paramsSchema.properties ?? {}).length > 0,
);

/** Whether a field draws the property it maps, and everything the property holds: a type the form edits, every member, an element, a free-form member. */
function lost(
  property: SchemaProperty,
  field: SchemaFormItem | undefined,
  where: string,
): string[] {
  if (field === undefined) {
    return [`${where}: dropped`];
  }

  switch (property.type) {
    case 'object': {
      const children = field.children ?? [];
      const found = Object.entries(property.properties ?? {}).flatMap(([name, member]) =>
        lost(
          member,
          children.find((child) => child.name === name),
          `${where}/${name}`,
        ),
      );
      const open = property.additionalProperties !== false;
      return [
        ...found,
        ...(open && field.additional === undefined ? [`${where}: free-form members dropped`] : []),
      ];
    }

    case 'array':
      // An array that names no element type takes any JSON value as an element.
      return property.items === undefined
        ? field.items?.types === undefined
          ? []
          : [`${where}/*: typed`]
        : lost(property.items, field.items, `${where}/*`);
    case 'string':
      if (field.types?.join() !== 'string') {
        return [`${where}: not text`];
      }

      // A `line` field keeps a pasted line break and takes one with Shift+Enter, as a `multiline` one does with Enter.
      return property.enum === undefined && field.format !== 'multiline' && field.format !== 'line'
        ? [`${where}: line breaks lost`]
        : [];
    case 'integer':
    case 'number':
      return field.types?.join() === 'string' ? [] : [`${where}: not typed as text`];
    case 'boolean':
      return field.types?.join() === 'boolean' ? [] : [`${where}: not a choice`];
  }
}

it('maps every property of every action input of a first-party plugin to a field the form draws, and drops none', () => {
  const ids = [...new Set(withInput.map(({ id }) => id))].sort();
  expect(ids).toEqual([
    'add',
    'add-taint',
    'cluster.rbac-permissions.v1',
    'cluster.secret-value.v1',
    'cluster.workload-rbac-permissions.v1',
    'debug-create',
    'diff-revisions',
    'drain',
    'dry-run-install',
    'dry-run-upgrade',
    'exec',
    'get-chart-detail',
    'get-history',
    'get-manifest',
    'get-readme',
    'get-values',
    'install',
    'remove-taint',
    'rollback',
    'scale',
    'uninstall',
    'upgrade',
  ]);

  let properties = 0;
  for (const { id, scope, paramsSchema } of withInput) {
    const binds = requiresSourceRevision({
      id,
      scope,
      paramsSchema,
      label: id,
      description: '',
      icon: '',
      streaming: false,
      effect: 'read',
    });
    const fields: readonly SchemaFormField[] = schemaFields(paramsSchema, binds);
    const top: SchemaFormItem = {
      types: ['object'],
      children: fields,
      additional: schemaAdditional(paramsSchema),
    };
    expect(lost(paramsSchema, top, `${id} (${scope})`)).toEqual([]);
    properties += Object.keys(paramsSchema.properties ?? {}).length;

    const { container, unmount } = render(
      <SchemaForm
        label={id}
        fields={fields}
        additional={schemaAdditional(paramsSchema)}
        value={{}}
        onValueChange={() => undefined}
      />,
    );
    expect(container.querySelector('form')).not.toBeNull();
    // Nothing the form draws says it cannot be edited: no input of the action is out of reach.
    expect(container.querySelector('[data-ov-part="unsupported"]')).toBeNull();
    const drawn = new Set(
      [...container.querySelectorAll('label, legend')].map((element) =>
        element.textContent.replace(/\s*\*$/, '').trim(),
      ),
    );
    for (const field of fields) {
      if (field.readOnly !== true) {
        expect(drawn, `${id}: ${field.name}`).toContain(field.label ?? field.name);
      }
    }

    unmount();
  }

  // 23 distinct action input schemas with at least one property (22 action ids; `get-values` has two), 92 properties at their top level.
  expect([withInput.length, properties]).toEqual([23, 92]);
});
