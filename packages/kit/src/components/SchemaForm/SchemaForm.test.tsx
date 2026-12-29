import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler, useState, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type * as TextInputModule from '../TextInput';
import type * as DraftModule from './draft';
import { SchemaForm, type SchemaFormProps } from './SchemaForm';
import { SCHEMA_FORM_BUDGETS, type SchemaFormField } from './model';
import type { SchemaFormObject } from './draft';

const renders = vi.hoisted(() => ({ text: 0 }));
vi.mock('../TextInput', async (original) => {
  const actual = await original<typeof TextInputModule>();
  return {
    ...actual,
    TextInput: (props: Parameters<typeof TextInputModule.TextInput>[0]) => {
      renders.text += 1;
      return actual.TextInput(props);
    },
  };
});

/** How many times the form placed the caller's errors among its fields: a walk of every field it draws. */
const walks = vi.hoisted(() => ({ placed: 0 }));
vi.mock('./draft', async (original) => {
  const actual = await original<typeof DraftModule>();
  return {
    ...actual,
    placedOf: (...args: Parameters<typeof actual.placedOf>) => {
      walks.placed += 1;
      return actual.placedOf(...args);
    },
  };
});

const SENTINEL = 'sk-live-7f3a9c2e41-SENTINEL';

type Harness = Partial<Omit<SchemaFormProps, 'fields' | 'value' | 'onValueChange'>> & {
  readonly fields: readonly SchemaFormField[];
  readonly initial?: unknown;
  readonly seen?: (value: SchemaFormObject) => void;
};

/** The draft is the caller's: the form says what changed, and this keeps it, as a consumer does. */
function Draft({ fields, initial = {}, seen, ...rest }: Harness): ReactElement {
  const [value, setValue] = useState<unknown>(initial);
  return (
    <SchemaForm
      label="Widget"
      fields={fields}
      value={value}
      onValueChange={(next) => {
        seen?.(next);
        setValue(next);
      }}
      {...rest}
    />
  );
}

const WIDGET: readonly SchemaFormField[] = [
  { name: 'name', label: 'Name', types: ['string'], required: true },
  { name: 'size', label: 'Size', types: ['integer'], default: 7 },
  { name: 'note', label: 'Note', types: ['string'], default: 'hello' },
];

/** What describes a control, as assistive technology reads it. */
const described = (element: HTMLElement): string =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .filter((id) => id !== '')
    .map((id) => element.ownerDocument.getElementById(id)?.textContent ?? '')
    .join(' ');

const input = (name: string): HTMLInputElement =>
  screen.getByRole<HTMLInputElement>('textbox', { name });
const spin = (name: string): HTMLInputElement =>
  screen.getByRole<HTMLInputElement>('spinbutton', { name });
/** What a submit reported: the draft, and the changes the person made. */
const submitted = (value: unknown) => expect.objectContaining({ value });

/** Every place the document says something: attributes and text, but not the `value` of an input. */
function everything(): string {
  const found: string[] = [];
  for (const element of document.body.querySelectorAll('*')) {
    found.push(element.textContent ?? '');
    for (const attribute of element.attributes) {
      found.push(attribute.value);
    }
  }

  return found.join('\n');
}

/** Every place the document holds text, the values of its controls too. */
const anywhere = (): string =>
  `${everything()}\n${[...document.querySelectorAll<HTMLInputElement>('input, textarea, select')].map((control) => control.value).join('\n')}`;

describe('SchemaForm', () => {
  it('does not draw a read-only field at all', () => {
    render(
      <Draft
        fields={[
          { name: 'name', label: 'Name', types: ['string'] },
          { name: 'uid', label: 'Identifier', types: ['string'], readOnly: true },
          {
            name: 'ro',
            label: 'Settings',
            types: ['object'],
            readOnly: true,
            children: [{ name: 'x', label: 'Inner', types: ['string'] }],
          },
        ]}
        initial={{ name: 'a', uid: 'abc', ro: { x: 'y' } }}
      />,
    );
    expect(screen.getAllByRole('textbox')).toHaveLength(1);
    expect(screen.queryByText('Identifier')).toBeNull();
    expect(screen.queryByText('Settings')).toBeNull();
    expect(screen.queryByText('Inner')).toBeNull();
    expect(everything()).not.toContain('abc');
  });

  it('draws a write-only field as a secret input, and never shows its default', () => {
    render(
      <Draft
        fields={[
          {
            name: 'token',
            label: 'Token',
            types: ['string'],
            writeOnly: true,
            default: SENTINEL,
            description: 'Its value is never shown back.',
          },
        ]}
      />,
    );
    const field = screen.getByLabelText<HTMLInputElement>('Token');
    expect(field.type).toBe('password');
    expect(field.placeholder).not.toContain(SENTINEL);
    expect(everything()).not.toContain(SENTINEL);
    expect(field.value).toBe('');
  });

  it('puts what is typed into a secret into the draft, and takes it out when it is cleared', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'token', label: 'Token', types: ['string'], writeOnly: true }]}
        seen={seen}
      />,
    );
    fireEvent.change(screen.getByLabelText('Token'), { target: { value: SENTINEL } });
    expect(seen).toHaveBeenLastCalledWith({ token: SENTINEL });
    expect(everything()).not.toContain(SENTINEL);
    fireEvent.change(screen.getByLabelText('Token'), { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({});
  });

  it('shows a default as the placeholder and never puts it in the draft unless it is typed', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft fields={WIDGET.slice(1)} seen={seen} onSubmit={sent} submit={{ label: 'Save' }} />,
    );
    expect(input('Note').placeholder).toBe('hello');
    expect(input('Note').value).toBe('');
    expect(screen.getByRole('spinbutton', { name: 'Size' })).toHaveProperty('placeholder', '7');
    expect(seen).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({ value: {}, changes: [] });
    fireEvent.change(input('Note'), { target: { value: 'typed' } });
    expect(seen).toHaveBeenLastCalledWith({ note: 'typed' });
    // An empty text is a value, apart from no value: only Unset takes the member away.
    fireEvent.change(input('Note'), { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({ note: '' });
    expect(input('Note').placeholder).toBe('');
    fireEvent.click(screen.getByRole('button', { name: 'Unset Note' }));
    expect(seen).toHaveBeenLastCalledWith({});
    expect(input('Note').placeholder).toBe('hello');
    expect(screen.queryByRole('button', { name: 'Unset Note' })).toBeNull();
  });

  it('draws a conditional field while its condition holds, and keeps the value of one that left', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          {
            name: 'mode',
            label: 'Mode',
            types: ['string'],
            enum: ['plain', 'tls'],
            required: true,
          },
          {
            name: 'cert',
            label: 'Certificate',
            types: ['string'],
            applicability: 'conditional',
            conditions: [{ when: [{ path: ['mode'], equals: ['tls'] }] }],
          },
        ]}
        initial={{ mode: 'plain' }}
        seen={seen}
      />,
    );
    expect(screen.queryByRole('textbox', { name: 'Certificate' })).toBeNull();
    fireEvent.change(screen.getByRole('combobox', { name: 'Mode' }), { target: { value: '1' } });
    expect(seen).toHaveBeenLastCalledWith({ mode: 'tls' });
    fireEvent.change(input('Certificate'), { target: { value: 'my-cert' } });
    fireEvent.change(screen.getByRole('combobox', { name: 'Mode' }), { target: { value: '0' } });
    expect(screen.queryByRole('textbox', { name: 'Certificate' })).toBeNull();
    // What is not drawn is not edited: its value stays in the draft.
    expect(seen).toHaveBeenLastCalledWith({ mode: 'plain', cert: 'my-cert' });
    fireEvent.change(screen.getByRole('combobox', { name: 'Mode' }), { target: { value: '1' } });
    expect(input('Certificate').value).toBe('my-cert');
  });

  it('marks a required field, offers the choices of an enum, and an optional one can be set back to nothing', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          {
            name: 'tier',
            label: 'Tier',
            types: ['string'],
            enum: ['gold', 'silver'],
            required: true,
          },
          { name: 'size', label: 'Size', types: ['integer'], enum: [1, 2, 3] },
          { name: 'on', label: 'On', types: ['boolean'], default: true },
        ]}
        seen={seen}
      />,
    );
    const label = document.querySelector('label[for]');
    expect(label?.textContent).toContain('*');
    expect(screen.getByRole<HTMLInputElement>('combobox', { name: 'Tier' }).required).toBe(true);
    // A required field has no way back to nothing: it says "Choose…" until a choice is made.
    expect(
      within(screen.getByRole('combobox', { name: 'Tier' }))
        .getAllByRole('option')
        .map((option) => option.textContent),
    ).toEqual(['gold', 'silver']);
    expect(screen.getByRole<HTMLSelectElement>('combobox', { name: 'Tier' }).value).toBe('');
    expect(
      within(screen.getByRole('combobox', { name: 'Size' }))
        .getAllByRole('option')
        .map((option) => option.textContent),
    ).toEqual(['Not set', '1', '2', '3']);
    // A yes-or-no that states what the server uses is a switch that shows it, and nothing is sent until it is pressed.
    expect(screen.getByRole('switch', { name: 'On' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.change(screen.getByRole('combobox', { name: 'Size' }), { target: { value: '2' } });
    expect(seen).toHaveBeenLastCalledWith({ size: 3 });
    fireEvent.change(screen.getByRole('combobox', { name: 'Size' }), { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({});
    fireEvent.click(screen.getByRole('switch', { name: 'On' }));
    expect(seen).toHaveBeenLastCalledWith({ on: false });
    fireEvent.click(screen.getByRole('button', { name: 'Unset On' }));
    expect(seen).toHaveBeenLastCalledWith({});
  });

  it('offers a yes-or-no that states no default as its three answers, and claims neither on nor off', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'force', label: 'Force', types: ['boolean'] },
          { name: 'sure', label: 'Sure', types: ['boolean'], required: true },
        ]}
        seen={seen}
        unsetLabel="Default"
      />,
    );
    const answers = within(screen.getByRole('radiogroup', { name: 'Force' })).getAllByRole('radio');
    expect(answers.map((answer) => answer.textContent)).toEqual(['Default', 'On', 'Off']);
    expect(answers[0]!.getAttribute('aria-checked')).toBe('true');
    const required = within(screen.getByRole('radiogroup', { name: /^Sure/ })).getAllByRole(
      'radio',
    );
    expect(required.map((answer) => answer.textContent)).toEqual(['On', 'Off']);
    expect(required.filter((answer) => answer.getAttribute('aria-checked') === 'true')).toEqual([]);
    fireEvent.click(answers[2]!);
    expect(seen).toHaveBeenLastCalledWith({ force: false });
    fireEvent.click(answers[0]!);
    expect(seen).toHaveBeenLastCalledWith({});
  });

  it('steps a whole number kept as its text, draws a slider where the bounds are near, and submits on Enter and not on a step', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          {
            name: 'replicas',
            label: 'Replicas',
            types: ['string'],
            format: 'integer',
            minimum: 0,
            maximum: 10,
          },
          {
            name: 'grace',
            label: 'Grace',
            types: ['string'],
            format: 'integer',
            minimum: -1,
            maximum: 9_000_000,
          },
        ]}
        seen={seen}
        onSubmit={sent}
        unsetLabel="Default"
      />,
    );
    // Nothing is known, so no slider claims a place.
    expect(screen.queryByRole('slider')).toBeNull();
    expect(spin('Grace').placeholder).toBe('Default');
    // A step invents no start: with nothing known it does nothing.
    await userEvent.click(screen.getByRole('button', { name: 'Increase Replicas' }));
    expect(seen).not.toHaveBeenCalled();
    fireEvent.change(spin('Replicas'), { target: { value: '1' } });
    expect(seen).toHaveBeenLastCalledWith({ replicas: '1' });
    expect(screen.getByRole<HTMLInputElement>('slider', { name: 'Replicas' }).value).toBe('1');
    expect(screen.queryByRole('slider', { name: 'Grace' })).toBeNull();
    fireEvent.change(screen.getByRole('slider', { name: 'Replicas' }), { target: { value: '7' } });
    expect(seen).toHaveBeenLastCalledWith({ replicas: '7' });
    expect(spin('Replicas').value).toBe('7');
    expect(sent).not.toHaveBeenCalled();
    fireEvent.keyDown(spin('Replicas'), { key: 'Enter' });
    expect(sent).toHaveBeenCalledExactlyOnceWith(submitted({ replicas: '7' }));
    fireEvent.change(spin('Replicas'), { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({});
  });

  it('holds a submit back until a required field has a value, and puts the focus on it', async () => {
    const sent = vi.fn();
    render(<Draft fields={WIDGET} onSubmit={sent} submit={{ label: 'Save' }} />);
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(input('Name'));
    expect(input('Name').getAttribute('aria-invalid')).toBe('true');
    expect(described(input('Name'))).toContain('Error: Required.');
    fireEvent.change(input('Name'), { target: { value: 'bolt' } });
    expect(input('Name').getAttribute('aria-invalid')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({
      value: { name: 'bolt' },
      changes: [{ op: 'set', pointer: '/name', path: ['name'], value: 'bolt' }],
    });
  });

  it('draws an error keyed by JSON Pointer on its field, named for a screen reader', () => {
    render(
      <Draft
        fields={WIDGET}
        initial={{ name: 'x', size: 1 }}
        errors={{ '/size': 'Must be at least 10.' }}
      />,
    );
    const size = screen.getByRole('spinbutton', { name: 'Size' });
    expect(size.getAttribute('aria-invalid')).toBe('true');
    expect(described(size)).toContain('Error: Must be at least 10.');
    expect(input('Name').getAttribute('aria-invalid')).toBeNull();
  });

  it('draws an error that no field takes above the form, and counts what it could not keep', () => {
    render(
      <Draft
        fields={WIDGET}
        errors={{ '/gone': 'Not a field.', '/name': 'Taken.', '/x': 4 as unknown as string }}
      />,
    );
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.getByText('/gone')).toBeTruthy();
    expect(screen.getByText('Not a field.')).toBeTruthy();
    expect(screen.getByText('1 error could not be shown.')).toBeTruthy();
    expect(described(input('Name'))).toContain('Taken.');
  });

  it('is filled and submitted from the keyboard alone', async () => {
    const sent = vi.fn();
    render(
      <Draft
        fields={WIDGET}
        onSubmit={sent}
        submit={{ label: 'Save' }}
        cancel={{ label: 'Cancel', onSelect: () => undefined }}
      />,
    );
    await userEvent.tab();
    expect(document.activeElement).toBe(input('Name'));
    await userEvent.keyboard('bolt');
    await userEvent.tab();
    expect(document.activeElement).toBe(screen.getByRole('spinbutton', { name: 'Size' }));
    await userEvent.keyboard('12');
    await userEvent.tab();
    expect(document.activeElement).toBe(input('Note'));
    await userEvent.keyboard('hi{Enter}');
    expect(sent).toHaveBeenCalledWith(submitted({ name: 'bolt', size: 12, note: 'hi' }));
  });

  it('submits from the command with Enter', async () => {
    const sent = vi.fn();
    render(
      <Draft
        fields={[{ name: 'name', label: 'Name', types: ['string'] }]}
        initial={{ name: 'a' }}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    screen.getByRole('button', { name: 'Save' }).focus();
    await userEvent.keyboard('{Enter}');
    expect(sent).toHaveBeenCalledWith({ value: { name: 'a' }, changes: [] });
  });

  it('keeps the text of a number that is not one, says so, and holds the submit back', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[{ name: 'size', label: 'Size', types: ['integer'] }]}
        initial={{ size: 3 }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    const size = screen.getByRole<HTMLInputElement>('spinbutton', { name: 'Size' });
    fireEvent.change(size, { target: { value: '1.5' } });
    expect(size.value).toBe('1.5');
    expect(described(size)).toContain('Enter a whole number.');
    // The draft is what it was: the text on screen is not a value.
    expect(seen).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
    fireEvent.change(size, { target: { value: '15' } });
    expect(seen).toHaveBeenLastCalledWith({ size: 15 });
    expect(described(size)).not.toContain('Enter a whole number.');
    fireEvent.change(size, { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({});
  });

  it('adds and removes the elements of a list, and edits the elements as fields', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'ports', label: 'Port', types: ['array'], items: { types: ['integer'] } }]}
        initial={{ ports: [80] }}
        seen={seen}
      />,
    );
    expect(screen.getByRole('spinbutton', { name: 'Port 1' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Add Port' }));
    expect(seen).toHaveBeenLastCalledWith({ ports: [80, 0] });
    fireEvent.change(screen.getByRole('spinbutton', { name: 'Port 2' }), {
      target: { value: '443' },
    });
    expect(seen).toHaveBeenLastCalledWith({ ports: [80, 443] });
    fireEvent.click(screen.getByRole('button', { name: 'Remove Port 1' }));
    expect(seen).toHaveBeenLastCalledWith({ ports: [443] });
  });

  it('keeps every member of the draft that no field describes', () => {
    const seen = vi.fn();
    render(<Draft fields={WIDGET} initial={{ name: 'a', extra: { deep: [1, 2] } }} seen={seen} />);
    fireEvent.change(input('Name'), { target: { value: 'b' } });
    expect(seen).toHaveBeenLastCalledWith({ name: 'b', extra: { deep: [1, 2] } });
  });

  it("does not touch the caller's object", () => {
    const initial = { name: 'a', nested: { x: 1 } };
    const before = JSON.stringify(initial);
    render(<Draft fields={WIDGET} initial={initial} />);
    fireEvent.change(input('Name'), { target: { value: 'b' } });
    expect(JSON.stringify(initial)).toBe(before);
    expect(Object.isFrozen(initial)).toBe(false);
  });

  it('says it cannot edit a field it does not understand, or a value that is not what the schema says, and leaves it alone', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'free', label: 'Free form', types: ['object'] },
          { name: 'count', label: 'Count', types: ['integer'] },
          { name: 'name', label: 'Name', types: ['string'] },
        ]}
        initial={{ free: { a: 1 }, count: 'many' }}
        seen={seen}
      />,
    );
    expect(screen.getByRole('group', { name: 'Free form' }).textContent).toContain(
      'Not edited here. The schema does not describe its members.',
    );
    expect(screen.getByRole('group', { name: 'Count' }).textContent).toContain(
      'Its current value is not what the schema says it is.',
    );
    expect(screen.queryByRole('spinbutton', { name: 'Count' })).toBeNull();
    fireEvent.change(input('Name'), { target: { value: 'z' } });
    expect(seen).toHaveBeenLastCalledWith({ free: { a: 1 }, count: 'many', name: 'z' });
  });

  it('draws a control and bidi formatting character in a label as its escape', () => {
    render(
      <Draft
        fields={[
          { name: 'a', label: 'Admin\u202Eenabled', types: ['string'], description: 'x\u0007y' },
        ]}
      />,
    );
    expect(screen.getByRole('textbox', { name: 'Admin\\u202Eenabled' })).toBeTruthy();
    expect(document.body.textContent).toContain('x\\u0007y');
    expect(document.body.textContent).not.toContain('\u202E');
  });

  it('refuses a model it cannot trust with a sentence, and draws no field', () => {
    render(<Draft fields={[{ name: 'a' }, { name: 'a' }]} />);
    expect(screen.getByText('This form cannot be drawn')).toBeTruthy();
    expect(screen.getByText(/names "a" twice/)).toBeTruthy();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it('refuses a draft that holds a getter, never runs it, and says where', () => {
    const run = vi.fn(() => 'secret');
    const initial = Object.defineProperty({ name: 'a' }, 'trap', { get: run, enumerable: true });
    render(<Draft fields={WIDGET} initial={initial} />);
    expect(screen.getByText('This object cannot be edited here')).toBeTruthy();
    expect(screen.getByText(/\/trap as a getter/)).toBeTruthy();
    expect(run).not.toHaveBeenCalled();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it.each([
    ['a model it refuses', [{ name: 'a' }, { name: 'a' }], {}],
    [
      'a draft it refuses',
      [{ name: 'a' }],
      Object.defineProperty({}, 'trap', { get: () => 1, enumerable: true }),
    ],
    [
      'more fields than it draws',
      Array.from({ length: SCHEMA_FORM_BUDGETS.controls + 1 }, (_, i) => ({
        name: `f${String(i)}`,
        types: ['string' as const],
      })),
      {},
    ],
  ])('passes data attributes to the notice it draws for %s', (_case, fields, value) => {
    render(
      <SchemaForm
        label="Object"
        fields={fields}
        value={value}
        onValueChange={() => undefined}
        data-testid="probe"
      />,
    );
    expect(screen.getByTestId('probe').getAttribute('data-ov-part')).toBe('notice');
  });

  it('reads the model once for each fields object, not again for each render', () => {
    const seenFields = vi.fn();
    const fields = new Proxy([...WIDGET], {
      getOwnPropertyDescriptor: (target, key) => {
        seenFields(key);
        return Reflect.getOwnPropertyDescriptor(target, key);
      },
    });
    const { rerender } = render(
      <SchemaForm label="W" fields={fields} value={{}} onValueChange={() => undefined} />,
    );
    const first = seenFields.mock.calls.length;
    rerender(<SchemaForm label="W" fields={fields} value={{}} onValueChange={() => undefined} />);
    expect(first).toBeGreaterThan(0);
    // The same fields object: not read again. (The draft is a new object here, and is read again.)
    expect(seenFields.mock.calls.length).toBe(first);
  });

  it('mounts a model of 500 fields in one render', () => {
    const fields: SchemaFormField[] = Array.from({ length: 500 }, (_, index) => ({
      name: `f${String(index)}`,
      label: `Field ${String(index)}`,
      types: ['string'] as const,
    }));
    const onRender = vi.fn();
    renders.text = 0;
    render(
      <Profiler id="form" onRender={onRender}>
        <SchemaForm label="Big" fields={fields} value={{}} onValueChange={() => undefined} />
      </Profiler>,
    );
    expect(screen.getAllByRole('textbox')).toHaveLength(500);
    expect(onRender).toHaveBeenCalledTimes(1);
    expect(onRender.mock.calls[0]?.[1]).toBe('mount');
    // Each field was drawn once.
    expect(renders.text).toBe(500);
  });

  it('draws again only the field that changed', () => {
    const fields: SchemaFormField[] = Array.from({ length: 500 }, (_, index) => ({
      name: `f${String(index)}`,
      label: `Field ${String(index)}`,
      types: ['string'] as const,
    }));
    render(<Draft fields={fields} />);
    renders.text = 0;
    act(() => {
      fireEvent.change(input('Field 7'), { target: { value: 'x' } });
    });
    expect(renders.text).toBeLessThanOrEqual(2);
    expect(input('Field 7').value).toBe('x');
  });

  it('refuses a model over the budget of fields', () => {
    const fields = Array.from({ length: SCHEMA_FORM_BUDGETS.fields + 1 }, (_, index) => ({
      name: `f${String(index)}`,
      types: ['string'] as const,
    }));
    render(<Draft fields={fields} />);
    expect(screen.getByText(/more than 5000 entries/)).toBeTruthy();
  });

  it("hands out the draft frozen, sharing what did not change with its last draft and nothing with the caller's object", () => {
    const drafts: SchemaFormObject[] = [];
    const initial = { g: { x: '1' }, other: [1] };
    render(
      <Draft
        fields={[
          ...WIDGET,
          {
            name: 'g',
            label: 'G',
            types: ['object'],
            children: [{ name: 'x', label: 'X', types: ['string'] }],
          },
        ]}
        initial={initial}
        seen={(next) => drafts.push(next)}
      />,
    );
    fireEvent.change(input('Name'), { target: { value: 'b' } });
    fireEvent.change(input('X'), { target: { value: '2' } });
    const [first, second] = drafts;
    expect(Object.isFrozen(second)).toBe(true);
    expect(second?.other).toEqual([1]);
    expect(second?.other).toBe(first?.other);
    expect(second?.g).not.toBe(first?.g);
    expect(first?.other).not.toBe(initial.other);
    expect(first?.g).not.toBe(initial.g);
  });

  it('refuses an object that would draw more fields than the budget, and draws none', () => {
    const item = {
      types: ['object'] as const,
      children: [
        { name: 'a', types: ['string'] as const },
        { name: 'b', types: ['string'] as const },
        { name: 'c', types: ['string'] as const },
      ],
    };
    walks.placed = 0;
    render(
      <Draft
        fields={[{ name: 'list', label: 'Entry', types: ['array'], items: item }]}
        initial={{ list: Array.from({ length: 1700 }, () => ({})) }}
        errors={{ '/list/0/a': 'Bad.' }}
      />,
    );
    expect(screen.getByText(/more than 5000 fields/)).toBeTruthy();
    expect(screen.queryByRole('textbox')).toBeNull();
    // The budget is asked first: the errors are not placed among fields that are not drawn.
    expect(walks.placed).toBe(0);
  });

  it('starts a list that is not in the draft as a list when an element is added', () => {
    const seen = vi.fn<(value: SchemaFormObject) => void>();
    render(
      <Draft
        fields={[{ name: 'ports', label: 'Port', types: ['array'], items: { types: ['integer'] } }]}
        seen={seen}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add Port' }));
    expect(seen).toHaveBeenLastCalledWith({ ports: [0] });
    expect(Array.isArray(seen.mock.lastCall?.[0].ports)).toBe(true);
  });
});

describe('SchemaForm maps and JSON values', () => {
  it('edits the members an object does not name as rows of a name and a value, and checks every name', async () => {
    const seen = vi.fn<(value: SchemaFormObject) => void>();
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'env', label: 'Env', types: ['object'], additional: { types: ['string'] } },
        ]}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add Env member' }));
    fireEvent.change(input('Env member 1 name'), { target: { value: 'A' } });
    fireEvent.change(input('Env member 1 value'), { target: { value: 'x' } });
    expect(seen).toHaveBeenLastCalledWith({ env: { A: 'x' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add Env member' }));
    fireEvent.change(input('Env member 2 name'), { target: { value: 'A' } });
    expect(described(input('Env member 2 name'))).toContain('This name is used twice.');
    // A value is entered under a name the draft can hold.
    expect(screen.queryByRole('textbox', { name: 'Env member 2 value' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
    fireEvent.change(input('Env member 2 name'), { target: { value: '__proto__' } });
    fireEvent.change(input('Env member 2 value'), { target: { value: 'y' } });
    const last = seen.mock.lastCall?.[0];
    expect(last).toEqual(JSON.parse('{"env":{"A":"x","__proto__":"y"}}'));
    expect(JSON.stringify(last)).toBe('{"env":{"A":"x","__proto__":"y"}}');
    expect('y' in {}).toBe(false);
    fireEvent.click(screen.getByRole('button', { name: 'Remove Env member 1' }));
    expect(input('Env member 1 name').value).toBe('__proto__');
    expect(input('Env member 1 value').value).toBe('y');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({
      value: JSON.parse('{"env":{"__proto__":"y"}}'),
      changes: [
        { op: 'set', pointer: '/env', path: ['env'], value: JSON.parse('{"__proto__":"y"}') },
      ],
    });
  });

  it('edits a member of the top the fields do not name, and an empty name holds the submit back', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[{ name: 'a', label: 'A', types: ['string'] }]}
        additional={{}}
        initial={{ a: 'x', extra: [1] }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    expect(input('Widget member 1 name').value).toBe('extra');
    expect(input('Widget member 1 value').value).toBe('[1]');
    fireEvent.click(screen.getByRole('button', { name: 'Add Widget member' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
    expect(described(input('Widget member 2 name'))).toContain('Enter a name.');
    fireEvent.change(input('Widget member 2 name'), { target: { value: 'b' } });
    fireEvent.change(input('Widget member 2 value'), { target: { value: 'true' } });
    expect(seen).toHaveBeenLastCalledWith({ a: 'x', extra: [1], b: true });
  });

  it('takes a value with no type as JSON text, checks it, and refuses a number it cannot keep exactly', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[{ name: 'any', label: 'Any' }]}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.change(input('Any'), { target: { value: '{"a": [1, true, null]}' } });
    expect(seen).toHaveBeenLastCalledWith({ any: { a: [1, true, null] } });
    expect(input('Any').value).toBe('{"a": [1, true, null]}');
    fireEvent.change(input('Any'), { target: { value: '{"a": ' } });
    expect(described(input('Any'))).toContain('Enter a JSON value.');
    fireEvent.change(input('Any'), { target: { value: '[9007199254740993]' } });
    expect(described(input('Any'))).toContain('cannot be kept exactly');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
    fireEvent.change(input('Any'), { target: { value: '"text"' } });
    expect(seen).toHaveBeenLastCalledWith({ any: 'text' });
  });

  it('unsets an optional list, and a list emptied of what the person added is absent again', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'ports', label: 'Port', types: ['array'], items: { types: ['integer'] } },
          { name: 'tags', label: 'Tag', types: ['array'], items: { types: ['string'] } },
        ]}
        initial={{ ports: [80] }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Unset Port' }));
    expect(seen).toHaveBeenLastCalledWith({});
    fireEvent.click(screen.getByRole('button', { name: 'Add Tag' }));
    expect(seen).toHaveBeenLastCalledWith({ tags: [''] });
    fireEvent.click(screen.getByRole('button', { name: 'Remove Tag 1' }));
    expect(seen).toHaveBeenLastCalledWith({});
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({
      value: {},
      changes: [{ op: 'remove', pointer: '/ports', path: ['ports'] }],
    });
  });

  it('refuses a whole number past the safe range, which a JavaScript number would hold as another one, typed or in JSON text', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'size', label: 'Size', types: ['integer'] },
          { name: 'any', label: 'Any' },
        ]}
        seen={seen}
      />,
    );
    // The shortest decimal of the double reads 1000000000000000100, and the double is 1000000000000000128.
    fireEvent.change(spin('Size'), { target: { value: '1000000000000000100' } });
    expect(described(spin('Size'))).toContain('cannot be kept exactly');
    fireEvent.change(input('Any'), { target: { value: '{"n": 1000000000000000100}' } });
    expect(described(input('Any'))).toContain('cannot be kept exactly');
    fireEvent.change(input('Any'), { target: { value: '1e300' } });
    expect(described(input('Any'))).toContain('cannot be kept exactly');
    expect(seen).not.toHaveBeenCalled();
  });

  it('clears what the person typed under a field that is unset: a field added again shows what it sends', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'tags', label: 'Tag', types: ['array'], items: {} }]}
        initial={{ tags: [1] }}
        errors={{ '/tags/0': 'Bad tag.' }}
        seen={seen}
      />,
    );
    expect(described(input('Tag 1'))).toContain('Bad tag.');
    fireEvent.change(input('Tag 1'), { target: { value: '[1, 2]' } });
    expect(input('Tag 1').value).toBe('[1, 2]');
    fireEvent.click(screen.getByRole('button', { name: 'Unset Tag' }));
    expect(seen).toHaveBeenLastCalledWith({});
    fireEvent.click(screen.getByRole('button', { name: 'Add Tag' }));
    expect(seen).toHaveBeenLastCalledWith({ tags: [null] });
    expect(input('Tag 1').value).toBe('null');
    expect(described(input('Tag 1'))).not.toContain('Bad tag.');
  });

  it('submits the members by name of an object that is an element of a list', async () => {
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          {
            name: 'maps',
            label: 'Map',
            types: ['array'],
            items: { types: ['object'], additional: { types: ['string'] } },
          },
        ]}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add Map' }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Map 1 member' }));
    fireEvent.change(input('Map 1 member 1 name'), { target: { value: 'A' } });
    fireEvent.change(input('Map 1 member 1 value'), { target: { value: 'x' } });
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith(submitted({ maps: [{ A: 'x' }] }));
  });

  it('labels choices that would read alike so that they do not', () => {
    render(
      <Draft
        fields={[
          {
            name: 'mode',
            label: 'Mode',
            types: ['string'],
            enum: ['', '(empty)', 'x'],
            required: true,
          },
        ]}
      />,
    );
    expect(
      within(screen.getByRole('combobox', { name: 'Mode' }))
        .getAllByRole('option')
        .map((option) => option.textContent),
    ).toEqual(['""', '"(empty)"', '"x"']);
  });
});

describe('SchemaForm secrets', () => {
  const TOKEN: SchemaFormField = {
    name: 'token',
    label: 'Token',
    types: ['string'],
    writeOnly: true,
  };

  it('never draws an error under a write-only object as written, though the object has nothing to draw', () => {
    render(
      <Draft
        fields={[
          {
            name: 'creds',
            label: 'Creds',
            types: ['object'],
            writeOnly: true,
            additional: { types: ['string'] },
          },
          { name: 'note', label: 'Note', types: ['string'] },
        ]}
        initial={{ creds: { user: SENTINEL } }}
        errors={{
          '/creds/user': `${SENTINEL} is not accepted.`,
          '/creds': `${SENTINEL} is wrong.`,
        }}
      />,
    );
    expect(anywhere()).not.toContain(SENTINEL);
    expect(screen.getAllByText(/This value was not accepted\./)).toHaveLength(2);
  });

  it('draws every field under a write-only one as a secret, and never puts a supplied secret, or an error that names it, in the document', () => {
    render(
      <Draft
        fields={[
          {
            name: 'auth',
            label: 'Auth',
            types: ['object'],
            writeOnly: true,
            children: [
              { name: 'user', label: 'User', types: ['string'], default: SENTINEL },
              { name: 'pin', label: 'Pin', types: ['integer'] },
            ],
          },
        ]}
        initial={{ auth: { user: SENTINEL, pin: 918_273 } }}
        errors={{ '/auth/user': `${SENTINEL} is not accepted.`, '/auth/pin': '918273 is wrong.' }}
      />,
    );
    expect(screen.getByLabelText<HTMLInputElement>('User').type).toBe('password');
    expect(screen.queryByRole('spinbutton', { name: 'Pin' })).toBeNull();
    expect(anywhere()).not.toContain(SENTINEL);
    expect(anywhere()).not.toContain('918273');
    expect(described(screen.getByLabelText('User'))).toContain('This value was not accepted.');
  });

  it('keeps a supplied secret unchanged until a replacement is typed, reports only what was typed, and Escape goes back to it', async () => {
    const seen = vi.fn<(value: SchemaFormObject) => void>();
    const sent = vi.fn();
    render(
      <Draft
        fields={[TOKEN, { name: 'name', label: 'Name', types: ['string'] }]}
        initial={{ token: SENTINEL, name: 'a' }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    expect(screen.getByLabelText<HTMLInputElement>('Token').placeholder).toBe('Saved · hidden');
    expect(anywhere()).not.toContain(SENTINEL);
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenLastCalledWith({ value: { token: SENTINEL, name: 'a' }, changes: [] });
    await userEvent.click(screen.getByRole('button', { name: 'Replace Token' }));
    await userEvent.type(screen.getByLabelText('Token'), 'new');
    expect(seen).toHaveBeenLastCalledWith({ token: 'new', name: 'a' });
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenLastCalledWith({
      value: { token: 'new', name: 'a' },
      changes: [{ op: 'set', pointer: '/token', path: ['token'], value: 'new' }],
    });
    await userEvent.type(screen.getByLabelText('Token'), '{Escape}');
    expect(seen).toHaveBeenLastCalledWith({ token: SENTINEL, name: 'a' });
    expect(screen.getByLabelText<HTMLInputElement>('Token').placeholder).toBe('Saved · hidden');
    expect(anywhere()).not.toContain(SENTINEL);
    expect(seen.mock.calls.some(([value]) => value.token === '')).toBe(false);
  });

  it('removes the row asked for from a list of equal elements, and each row keeps its own secret, number text and error', () => {
    const seen = vi.fn();
    const fields: SchemaFormField[] = [
      {
        name: 'ports',
        label: 'Port',
        types: ['array'],
        items: {
          types: ['object'],
          children: [
            { name: 'port', label: 'Number', types: ['integer'] },
            { name: 'token', label: 'Token', types: ['string'], writeOnly: true },
          ],
        },
      },
    ];
    render(
      <Draft
        fields={fields}
        initial={{ ports: [{ port: 80 }, { port: 80 }, { port: 80 }] }}
        errors={{ '/ports/2/port': 'Port in use.' }}
        seen={seen}
      />,
    );
    const tokens = () => screen.getAllByLabelText<HTMLInputElement>('Token');
    const numbers = () => screen.getAllByRole<HTMLInputElement>('spinbutton', { name: 'Number' });
    fireEvent.change(tokens()[1]!, { target: { value: 'typed-secret' } });
    fireEvent.change(numbers()[1]!, { target: { value: '8x' } });
    const second = tokens()[1];
    fireEvent.click(screen.getByRole('button', { name: 'Remove Port 1' }));
    expect(tokens()).toHaveLength(2);
    expect(tokens()[0]).toBe(second);
    expect(second?.value).toBe('typed-secret');
    expect(numbers()[0]?.value).toBe('8x');
    expect(described(numbers()[0]!)).toContain('Enter a whole number.');
    expect(described(numbers()[1]!)).toContain('Port in use.');
    expect(seen).toHaveBeenLastCalledWith({
      ports: [{ port: 80, token: 'typed-secret' }, { port: 80 }],
    });
  });

  it('does not edit a list of secrets, nor draw an error under it as written', () => {
    render(
      <Draft
        fields={[
          {
            name: 'tokens',
            label: 'Tokens',
            types: ['array'],
            items: { types: ['string'], writeOnly: true },
          },
          {
            name: 'creds',
            label: 'Credentials',
            types: ['array'],
            items: {
              types: ['object'],
              writeOnly: true,
              children: [{ name: 'key', label: 'Key', types: ['string'] }],
            },
          },
        ]}
        initial={{ tokens: [SENTINEL], creds: [{ key: SENTINEL }] }}
        errors={{
          '/tokens/0': `${SENTINEL} is revoked.`,
          '/creds/0/key': `${SENTINEL} is revoked.`,
        }}
      />,
    );
    expect(screen.queryByRole('button', { name: /^Add/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(anywhere()).not.toContain(SENTINEL);
    expect(screen.getAllByText(/This value was not accepted\./)).toHaveLength(2);
  });

  it('reports a list that had an element removed and one added as one change of the whole list, and no secret as replaced', async () => {
    const sent = vi.fn();
    const fields: SchemaFormField[] = [
      {
        name: 'ports',
        label: 'Port',
        types: ['array'],
        items: {
          types: ['object'],
          children: [
            { name: 'port', label: 'Number', types: ['integer'] },
            { name: 'token', label: 'Token', types: ['string'], writeOnly: true },
          ],
        },
      },
    ];
    render(
      <Draft
        fields={fields}
        initial={{
          ports: [
            { port: 1, token: 'S-A', extra: 'x' },
            { port: 2, token: 'S-B' },
          ],
        }}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Remove Port 1' }));
    fireEvent.click(screen.getByRole('button', { name: 'Add Port' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({
      value: { ports: [{ port: 2, token: 'S-B' }, {}] },
      changes: [
        { op: 'set', pointer: '/ports', path: ['ports'], value: [{ port: 2, token: 'S-B' }, {}] },
      ],
    });
  });

  it('goes back to a supplied null, not to nothing, when a replacement is dropped', async () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'token', label: 'Token', types: ['string', 'null'], writeOnly: true }]}
        initial={{ token: null }}
        seen={seen}
      />,
    );
    await userEvent.type(screen.getByLabelText('Token'), 'x');
    expect(seen).toHaveBeenLastCalledWith({ token: 'x' });
    await userEvent.type(screen.getByLabelText('Token'), '{Escape}');
    expect(seen).toHaveBeenLastCalledWith({ token: null });
  });

  it('clears a saved secret only with its Clear command: a removal, or null for a required field that may be null', async () => {
    const seen = vi.fn();
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          TOKEN,
          {
            name: 'pass',
            label: 'Pass',
            types: ['string', 'null'],
            writeOnly: true,
            required: true,
          },
        ]}
        initial={{ token: SENTINEL, pass: SENTINEL }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Clear saved Token' }));
    expect(seen).toHaveBeenLastCalledWith({ pass: SENTINEL });
    expect(screen.getByLabelText<HTMLInputElement>('Token').placeholder).toBe('Not set');
    await userEvent.click(screen.getByRole('button', { name: 'Clear saved Pass' }));
    expect(seen).toHaveBeenLastCalledWith({ pass: null });
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenLastCalledWith({
      value: { pass: null },
      changes: [
        { op: 'remove', pointer: '/token', path: ['token'] },
        { op: 'set', pointer: '/pass', path: ['pass'], value: null },
      ],
    });
    await userEvent.click(screen.getByRole('button', { name: 'Keep saved Token' }));
    expect(seen).toHaveBeenLastCalledWith({ pass: null, token: SENTINEL });
    expect(screen.getByLabelText<HTMLInputElement>('Token').placeholder).toBe('Saved · hidden');
    expect(anywhere()).not.toContain(SENTINEL);
  });

  it('keeps a list element that is cleared: an element goes only when Remove is asked', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'tags', label: 'Tag', types: ['array'], items: { types: ['string'] } }]}
        initial={{ tags: ['a', 'a'] }}
        seen={seen}
      />,
    );
    fireEvent.change(input('Tag 1'), { target: { value: '' } });
    expect(seen).toHaveBeenLastCalledWith({ tags: ['', 'a'] });
    expect(screen.getAllByRole('textbox')).toHaveLength(2);
  });
});

describe('SchemaForm numbers', () => {
  it('keeps the text of a decimal while it is typed, keeps -0, and refuses a number it cannot hold exactly', async () => {
    const seen = vi.fn<(value: SchemaFormObject) => void>();
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'ratio', label: 'Ratio', types: ['number'] },
          { name: 'big', label: 'Big', types: ['integer'] },
        ]}
        initial={{ ratio: 0 }}
        seen={seen}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    await userEvent.clear(spin('Ratio'));
    await userEvent.type(spin('Ratio'), '1.5');
    expect(spin('Ratio').value).toBe('1.5');
    expect(seen).toHaveBeenLastCalledWith({ ratio: 1.5 });
    await userEvent.clear(spin('Ratio'));
    await userEvent.type(spin('Ratio'), '0');
    await userEvent.clear(spin('Ratio'));
    await userEvent.type(spin('Ratio'), '-0');
    expect(Object.is(seen.mock.lastCall?.[0].ratio, -0)).toBe(true);
    await userEvent.type(spin('Big'), '9007199254740993');
    expect(spin('Big').value).toBe('9007199254740993');
    expect(described(spin('Big'))).toContain('cannot be kept exactly');
    expect(seen.mock.calls.some(([value]) => value.big === 9_007_199_254_740_992)).toBe(false);
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).not.toHaveBeenCalled();
  });
});

describe('SchemaForm submit', () => {
  it('submits through one gate: Enter is held while the command is unavailable, and an empty required text is no value', async () => {
    const sent = vi.fn();
    const { rerender } = render(
      <Draft
        fields={WIDGET}
        initial={{ name: '' }}
        onSubmit={sent}
        submit={{ label: 'Save', disabledReason: 'Saving is off.' }}
      />,
    );
    await userEvent.type(input('Note'), 'x{Enter}');
    expect(sent).not.toHaveBeenCalled();
    rerender(
      <Draft fields={WIDGET} initial={{ name: '' }} onSubmit={sent} submit={{ label: 'Save' }} />,
    );
    await userEvent.type(input('Note'), '{Enter}');
    expect(sent).not.toHaveBeenCalled();
    expect(described(input('Name'))).toContain('Required.');
  });

  it('checks only the fields that are drawn, and reports the pointers the person changed, never a hidden or unknown member', async () => {
    const sent = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'mode', label: 'Mode', types: ['string'], enum: ['plain', 'tls'] },
          {
            name: 'port',
            label: 'Port',
            types: ['integer'],
            applicability: 'conditional',
            conditions: [{ when: [{ path: ['mode'], equals: ['tls'] }] }],
          },
          { name: 'name', label: 'Name', types: ['string'] },
        ]}
        initial={{ mode: 'tls', port: 1, name: 'a', unknown: { x: 1 } }}
        onSubmit={sent}
        submit={{ label: 'Save' }}
      />,
    );
    fireEvent.change(spin('Port'), { target: { value: 'x' } });
    fireEvent.change(screen.getByRole('combobox', { name: 'Mode' }), { target: { value: '0' } });
    fireEvent.change(input('Name'), { target: { value: 'b' } });
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(sent).toHaveBeenCalledWith({
      value: { mode: 'plain', port: 1, name: 'b', unknown: { x: 1 } },
      changes: [
        { op: 'set', pointer: '/mode', path: ['mode'], value: 'plain' },
        { op: 'set', pointer: '/name', path: ['name'], value: 'b' },
      ],
    });
  });
});

describe('SchemaForm examples', () => {
  it('steps a number with no value only from a default that is stated, and says nothing of one for an empty element of a list', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'grace', label: 'Grace', types: ['string'], format: 'integer', minimum: -1 },
          { name: 'retries', label: 'Retries', types: ['string'], format: 'integer', default: '3' },
          {
            name: 'args',
            label: 'Args',
            types: ['array'],
            items: { label: 'Item', types: ['string'] },
          },
        ]}
        seen={seen}
        unsetLabel="Default"
      />,
    );
    expect(
      screen.getByRole('button', { name: 'Increase Grace' }).getAttribute('aria-disabled'),
    ).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: 'Increase Grace' }));
    fireEvent.click(screen.getByRole('button', { name: 'Increase Retries' }));
    expect(seen).toHaveBeenCalledExactlyOnceWith({ retries: '4' });
    fireEvent.click(screen.getByRole('button', { name: 'Add Args' }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Item 1' }).placeholder).toBe('');
  });
});

describe('SchemaForm with what is true now', () => {
  const FIELDS: readonly SchemaFormField[] = [
    {
      name: 'replicas',
      label: 'Replicas',
      types: ['string'],
      format: 'integer',
      minimum: 0,
      maximum: 2_147_483_647,
      required: true,
    },
    { name: 'grace', label: 'Grace', types: ['string'], format: 'integer', minimum: 0 },
  ];

  it('says what stands now beside its field, keeps the bounds that hold now, and steps from the value that stands', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '3' }}
        seen={seen}
        unsetLabel="Default"
        live={{
          '/replicas': {
            status: 'Now 3 replicas · 2 to 8 · Set by web-hpa',
            minimum: 2,
            maximum: 8,
          },
          '/grace': { status: 'Now 30 s', start: '30' },
        }}
      />,
    );
    expect(screen.getByText(/Now 3 replicas · 2 to 8 · Set by web-hpa/)).toBeDefined();
    const slider = screen.getByRole<HTMLInputElement>('slider', { name: 'Replicas' });
    expect([slider.min, slider.max, slider.value]).toEqual(['2', '8', '3']);
    fireEvent.click(screen.getByRole('button', { name: 'Increase Grace' }));
    expect(seen).toHaveBeenLastCalledWith({ replicas: '3', grace: '31' });
    // An empty field sends nothing: what stands now is said, not filled in.
    expect(spin('Replicas').value).toBe('3');
  });

  it('takes a value that stands into a field nobody changed, follows it, and never writes over a person', () => {
    const seen = vi.fn();
    const form = (fill: Readonly<Record<string, string>>) => (
      <Draft fields={FIELDS} fill={fill} seen={seen} unsetLabel="Default" />
    );
    const view = render(form({ '/replicas': '3' }));
    expect(spin('Replicas').value).toBe('3');
    expect(seen).toHaveBeenLastCalledWith({ replicas: '3' });
    view.rerender(form({ '/replicas': '5' }));
    expect(spin('Replicas').value).toBe('5');
    // No longer known: what was taken goes, so nothing stale is sent.
    view.rerender(form({}));
    expect(spin('Replicas').value).toBe('');
    view.rerender(form({ '/replicas': '5' }));
    fireEvent.change(spin('Replicas'), { target: { value: '7' } });
    view.rerender(form({ '/replicas': '9' }));
    expect(spin('Replicas').value).toBe('7');
  });

  const marksOf = (container: HTMLElement) =>
    [...container.querySelectorAll('[data-ov-part="now"], [data-ov-part="marks"] > span')].map(
      (mark) => mark.textContent,
    );
  const range = () => screen.getByRole<HTMLInputElement>('slider', { name: 'Replicas' });
  const type = (value: string) => fireEvent.change(spin('Replicas'), { target: { value } });

  it('shows what stands and the bounds as marks on the slider, once, with what keeps them behind the info mark', () => {
    const { container } = render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '5' }}
        unsetLabel="Default"
        live={{
          '/replicas': {
            status: 'Now 3 replicas · 2 to 8 · Set by web-hpa',
            start: '3',
            minimum: 2,
            maximum: 8,
            note: 'Set by web-hpa',
          },
        }}
      />,
    );
    expect(marksOf(container)).toEqual(['now 3', 'min 2', 'max 8']);
    // One number: the field's. The slider has no readout of its own, and no line repeats what the marks say.
    expect(screen.queryByText('5')).toBeNull();
    expect(screen.queryByText(/Now 3 replicas · 2 to 8/)).toBeNull();
    expect(described(spin('Replicas'))).toContain('now 3, min 2, max 8');
    expect(described(spin('Replicas'))).toContain('Set by web-hpa');
  });

  it('keeps what stands and the slider while the number is typed past a bound', () => {
    const { container } = render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '5' }}
        unsetLabel="Default"
        live={{
          '/replicas': {
            start: '3',
            minimum: 2,
            maximum: 8,
            outside: 'Outside 2 to 8, set by web-hpa',
          },
        }}
      />,
    );
    type('20');
    expect([range().max, range().value, marksOf(container)]).toEqual([
      '8',
      '8',
      ['now 3', 'min 2', 'max 8'],
    ]);
    expect(screen.getByText(/Outside 2 to 8/)).toBeDefined();
  });

  it('sets the scale once where no bound is near, and only grows it, to a round number, for a number typed past it', () => {
    const { container } = render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '3' }}
        unsetLabel="Default"
        live={{ '/replicas': { status: 'Now 3 replicas', start: '3' } }}
      />,
    );
    expect([range().min, range().max]).toEqual(['0', '10']);
    expect(marksOf(container)).toEqual(['now 3', '0', '10']);
    type('14');
    expect([range().max, range().value]).toEqual(['20', '14']);
    // A move on the slider rescales nothing: the thumb stays where the hand is.
    fireEvent.change(range(), { target: { value: '10' } });
    expect([range().max, range().value]).toEqual(['20', '10']);
    type('61');
    expect(range().max).toBe('70');
    type('5');
    expect(range().max).toBe('70');
    // Past what a slider takes, it stays and the thumb stands at its end.
    type('5000');
    expect([range().max, range().value]).toEqual(['100', '100']);
    // The steppers keep the schema's bounds: the slider's end is no limit.
    expect(spin('Replicas').getAttribute('aria-valuemax')).toBe('2147483647');
  });

  it('keeps the field, and what is typed in it, when the slider comes and goes', () => {
    const form = (live?: SchemaFormProps['live']) => (
      <Draft fields={FIELDS} live={live} unsetLabel="Default" />
    );
    const view = render(form());
    const field = spin('Replicas');
    field.focus();
    view.rerender(form({ '/replicas': { minimum: 2, maximum: 8 } }));
    expect(spin('Replicas')).toBe(field);
    expect(document.activeElement).toBe(field);
    fireEvent.change(field, { target: { value: '3' } });
    expect(screen.getByRole('slider', { name: 'Replicas' })).toBeDefined();
    view.rerender(form());
    expect(spin('Replicas')).toBe(field);
    expect(document.activeElement).toBe(field);
  });

  it('writes nothing into a field a person is using: one with a value that has the focus, or one a key was pressed in', () => {
    const form = (fill: Readonly<Record<string, string>>) => (
      <Draft fields={FIELDS} fill={fill} unsetLabel="Default" />
    );
    const view = render(form({ '/replicas': '6' }));
    spin('Replicas').focus();
    view.rerender(form({ '/replicas': '3' }));
    expect(spin('Replicas').value).toBe('6');
    spin('Replicas').blur();
    view.rerender(form({ '/replicas': '4' }));
    expect(spin('Replicas').value).toBe('4');
    // The same number typed again changes no value, and is still the person's.
    spin('Replicas').focus();
    fireEvent.keyDown(spin('Replicas'), { key: '4' });
    spin('Replicas').blur();
    view.rerender(form({ '/replicas': '9' }));
    expect(spin('Replicas').value).toBe('4');
  });

  it('fills an empty field that has the focus, as a form that opens on it does, with its text selected so that typing replaces it', () => {
    const form = (fill?: Readonly<Record<string, string>>) => (
      <Draft fields={FIELDS} fill={fill} unsetLabel="Default" />
    );
    const view = render(form());
    spin('Replicas').focus();
    // Moving through a field is not an edit.
    fireEvent.keyDown(spin('Replicas'), { key: 'Shift' });
    view.rerender(form({ '/replicas': '3' }));
    expect([
      spin('Replicas').value,
      spin('Replicas').selectionStart,
      spin('Replicas').selectionEnd,
    ]).toEqual(['3', 0, 1]);
  });

  it('has its own line while a number stands outside the bounds that hold now', () => {
    render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '20' }}
        unsetLabel="Default"
        live={{
          '/replicas': {
            status: '2 to 8 · Set by web-hpa',
            minimum: 2,
            maximum: 8,
            outside: 'Outside 2 to 8, set by web-hpa',
          },
        }}
      />,
    );
    expect(screen.getByText(/Outside 2 to 8, set by web-hpa/)).toBeDefined();
    fireEvent.change(spin('Replicas'), { target: { value: '1' } });
    expect(screen.getByText(/Outside 2 to 8, set by web-hpa/)).toBeDefined();
    fireEvent.change(spin('Replicas'), { target: { value: '5' } });
    expect(screen.queryByText(/Outside/)).toBeNull();
  });

  it("leaves the schema's bounds to the steppers where the ones that hold now do not overlap them", async () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          {
            name: 'count',
            label: 'Count',
            types: ['string'],
            format: 'integer',
            minimum: 0,
            maximum: 10,
          },
        ]}
        initial={{ count: '5' }}
        seen={seen}
        unsetLabel="Default"
        live={{ '/count': { minimum: 20, maximum: 30, status: '20 to 30' } }}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Increase Count' }));
    expect(seen).toHaveBeenLastCalledWith({ count: '6' });
  });

  it('starts over when the caller replaces the draft: what stands is taken again, also into a field that had been edited', () => {
    const fill = { '/replicas': '3' };
    // A caller that keeps the draft the form reports, and starts it over when it is given another.
    function Caller({ from }: { readonly from: Record<string, unknown> }): ReactElement {
      const [value, setValue] = useState<unknown>(from);
      const [started, setStarted] = useState(from);
      if (started !== from) {
        setStarted(from);
        setValue(from);
      }

      return (
        <SchemaForm
          label="Form"
          fields={FIELDS}
          value={value}
          fill={fill}
          onValueChange={setValue}
          unsetLabel="Default"
        />
      );
    }

    const view = render(<Caller from={{}} />);
    fireEvent.change(spin('Replicas'), { target: { value: '7' } });
    expect(spin('Replicas').value).toBe('7');
    view.rerender(<Caller from={{}} />);
    expect(spin('Replicas').value).toBe('3');
  });

  it('keeps a value the caller already had', () => {
    render(
      <Draft
        fields={FIELDS}
        initial={{ replicas: '1' }}
        fill={{ '/replicas': '3' }}
        unsetLabel="Default"
      />,
    );
    expect(spin('Replicas').value).toBe('1');
  });

  it('names a default with its value, and a yes-or-no stands on its default as a switch', () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'retries', label: 'Retries', types: ['string'], format: 'integer', default: '3' },
          { name: 'mode', label: 'Mode', types: ['string'], default: 'fast' },
          { name: 'force', label: 'Force', types: ['boolean'], default: true },
        ]}
        seen={seen}
        unsetLabel="Default"
      />,
    );
    // The control shows the default itself: no word beside it says so again.
    expect(spin('Retries').placeholder).toBe('3');
    expect(screen.queryByText('default')).toBeNull();
    expect(input('Mode').placeholder).toBe('Default (fast)');
    const force = screen.getByRole('switch', { name: 'Force' });
    expect(force.getAttribute('aria-checked')).toBe('true');
    fireEvent.click(force);
    expect(seen).toHaveBeenLastCalledWith({ force: false });
    fireEvent.click(force);
    expect(seen).toHaveBeenLastCalledWith({});
  });
});

describe('what the caller says at a field', () => {
  const SPEC: readonly SchemaFormField[] = [
    {
      name: 'spec',
      label: 'spec',
      types: ['object'],
      children: [
        { name: 'farbe', label: 'farbe', types: ['string'] },
        { name: 'form', label: 'form', types: ['string'] },
      ],
    },
  ];

  it('says of an empty secret whose value it was not given that it is unchanged, and "Not set" only where the draft holds null', () => {
    render(
      <Draft
        fields={[
          { name: 'token', label: 'Token', types: ['string'], writeOnly: true },
          { name: 'pass', label: 'Pass', types: ['string', 'null'], writeOnly: true },
        ]}
        initial={{ pass: null }}
        secretsWithheld
      />,
    );
    expect(screen.getByLabelText<HTMLInputElement>('Token').placeholder).toBe('Unchanged');
    expect(described(screen.getByLabelText('Token'))).toContain('Leave it empty to keep it.');
    expect(screen.getByLabelText<HTMLInputElement>('Pass').placeholder).toBe('Not set');
  });

  it('draws a note within the field of its pointer, and one whose field is not drawn above the form', () => {
    render(
      <Draft
        fields={SPEC}
        initial={{ spec: { farbe: 'blau' } }}
        notes={{ '/spec/farbe': <p>Theirs: gruen</p>, '/spec/gone': <p>Theirs: nothing</p> }}
      />,
    );
    const farbe = screen.getByRole('textbox', { name: 'farbe' });
    expect(
      screen.getByText('Theirs: gruen').closest('[data-ov-at]')?.getAttribute('data-ov-at'),
    ).toBe('/spec/farbe');
    expect(farbe.closest('[data-ov-at]')?.getAttribute('data-ov-at')).toBe('/spec/farbe');
    const above = screen.getByText('Theirs: nothing');
    expect(above.closest('[data-ov-at]')).toBeNull();
    expect(above.compareDocumentPosition(farbe) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('names a group by its label alone where the command that unsets it stands in its heading', () => {
    render(<Draft fields={SPEC} initial={{ spec: { farbe: 'blau' } }} />);
    const group = screen.getByRole('group', { name: 'spec' });
    expect(screen.getByRole('button', { name: 'Unset spec' }).closest('legend')).toBe(
      group.querySelector('legend'),
    );
  });
});

describe('what a field is for, and what it is when nothing is sent', () => {
  it('keeps a description, short or long, off the page: behind the mark beside the label, and as the description of its control', () => {
    render(
      <Draft
        fields={[
          { name: 'wait', label: 'Wait', types: ['string'], description: 'Seconds to wait.' },
        ]}
      />,
    );
    const control = screen.getByRole('textbox', { name: 'Wait' });

    expect(screen.getByRole('img', { name: 'About Wait' }).getAttribute('tabindex')).toBe('0');
    expect([
      described(control).trim(),
      screen.getAllByText('Seconds to wait.').every((copy) => copy.closest('[hidden]') !== null),
    ]).toEqual(['Seconds to wait.', true]);
  });

  it('stands a yes or no with a default on it without a word beside it, sends nothing for it, and takes it back when it is pressed back', async () => {
    const seen = vi.fn();
    render(
      <Draft
        fields={[{ name: 'skip', label: 'Skip', types: ['boolean'], default: true }]}
        seen={seen}
        unsetLabel="Default"
      />,
    );
    const control = screen.getByRole('switch', { name: 'Skip' });
    const at = () => [
      control.getAttribute('aria-checked'),
      screen.queryByText('default'),
      described(control).trim(),
    ];

    expect(at()).toEqual(['true', null, '']);
    await userEvent.click(control);
    expect([at(), seen.mock.lastCall?.[0]]).toEqual([['false', null, ''], { skip: false }]);
    await userEvent.click(control);
    expect([at(), seen.mock.lastCall?.[0]]).toEqual([['true', null, ''], {}]);
  });
});

describe('Enter in a form', () => {
  it('does nothing on a switch or a choice: it neither turns them nor submits', () => {
    const sent = vi.fn();
    const seen = vi.fn();
    render(
      <Draft
        fields={[
          { name: 'wipe', label: 'Wipe', types: ['boolean'], default: true },
          { name: 'skip', label: 'Skip', types: ['boolean'] },
        ]}
        unsetLabel="Default"
        seen={seen}
        onSubmit={sent}
      />,
    );
    // A button's own Enter is a click: the key is taken, so none follows.
    for (const control of [
      screen.getByRole('switch', { name: 'Wipe' }),
      screen.getByRole('radio', { name: 'On' }),
    ]) {
      expect(fireEvent.keyDown(control, { key: 'Enter' })).toBe(false);
      expect(fireEvent.keyDown(control, { key: ' ' })).toBe(true);
    }

    expect([sent.mock.calls.length, seen.mock.calls.length]).toEqual([0, 0]);
  });

  it('submits from a field of one line, which still takes a break with Shift and keeps a pasted one', () => {
    const sent = vi.fn();
    render(
      <Draft
        fields={[{ name: 'key', label: 'Key', types: ['string'], format: 'line' }]}
        initial={{ key: 'a' }}
        onSubmit={sent}
      />,
    );
    const field = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Key' });
    expect(field.rows).toBe(1);
    expect(fireEvent.keyDown(field, { key: 'Enter', shiftKey: true })).toBe(true);
    expect(sent).not.toHaveBeenCalled();
    expect(fireEvent.keyDown(field, { key: 'Enter' })).toBe(false);
    expect(sent).toHaveBeenCalledOnce();
    fireEvent.change(field, { target: { value: 'a\nb' } });
    expect(field.rows).toBeGreaterThan(1);
  });
});

describe('the Remove of a list element', () => {
  const ROUTES: readonly SchemaFormField[] = [
    {
      name: 'rules',
      label: 'Rule',
      types: ['array'],
      items: {
        types: ['object'],
        children: [
          {
            name: 'paths',
            label: 'Path',
            types: ['array'],
            items: { types: ['object'], children: [{ name: 'prefix', types: ['string'] }] },
          },
        ],
      },
    },
    { name: 'ports', label: 'Port', types: ['array'], items: { types: ['integer'] } },
  ];

  it('stands on the heading line of an element that is a group, each on its own', () => {
    render(
      <Draft fields={ROUTES} initial={{ rules: [{ paths: [{ prefix: 'a' }] }], ports: [80] }} />,
    );
    for (const name of ['Rule 1', 'Path 1']) {
      const heading = screen
        .getByRole('group', { name })
        .querySelector<HTMLElement>(':scope > legend')!;
      expect(within(heading).getByRole('button', { name: `Remove ${name}` })).toBeTruthy();
      expect(screen.getAllByRole('button', { name: `Remove ${name}` })).toHaveLength(1);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Remove Path 1' }));
    expect(screen.queryByRole('group', { name: 'Path 1' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove Rule 1' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove Port 1' }).closest('legend')).toBeNull();
  });
});
