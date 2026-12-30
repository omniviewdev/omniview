import { fireEvent, render, screen } from '@testing-library/react';
import { useState, type ReactElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type * as ModelModule from './model';
import { SchemaForm } from './SchemaForm';
import type { SchemaFormField } from './model';

// Small budgets, so that what passes them is a few rows and a short text.
vi.mock('./model', async (original) => {
  const actual = await original<typeof ModelModule>();
  return {
    ...actual,
    SCHEMA_FORM_BUDGETS: Object.freeze({
      ...actual.SCHEMA_FORM_BUDGETS,
      controls: 6,
      valueText: 64,
    }),
  };
});

afterEach(() => {
  vi.restoreAllMocks();
});

function Draft({ fields }: { readonly fields: readonly SchemaFormField[] }): ReactElement {
  const [value, setValue] = useState<unknown>({});
  return <SchemaForm label="Widget" fields={fields} value={value} onValueChange={setValue} />;
}

const input = (name: string): HTMLInputElement =>
  screen.getByRole<HTMLInputElement>('textbox', { name });

describe('SchemaForm budgets', () => {
  it('counts the member rows that hold no member yet against the controls budget', () => {
    render(
      <Draft
        fields={[
          { name: 'env', label: 'Env', types: ['object'], additional: { types: ['string'] } },
        ]}
      />,
    );
    // The group is one control; a row of a name and a value is two, named or not.
    fireEvent.click(screen.getByRole('button', { name: 'Add Env member' }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Env member' }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Env member' }));
    expect(screen.queryByRole('textbox', { name: 'Env member 3 name' })).toBeNull();
    expect(screen.getAllByRole('textbox')).toHaveLength(2);
  });

  it('refuses a JSON text longer than the text budget without parsing it', () => {
    const parse = vi.spyOn(JSON, 'parse');
    render(<Draft fields={[{ name: 'any', label: 'Any' }]} />);
    const long = `"${'a'.repeat(100)}"`;
    fireEvent.change(input('Any'), { target: { value: long } });
    expect(parse.mock.calls.filter(([text]) => text === long)).toEqual([]);
    expect(screen.getByText(/too long/i)).toBeTruthy();
  });
});
