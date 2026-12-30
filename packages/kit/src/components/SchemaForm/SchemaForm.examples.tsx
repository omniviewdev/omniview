import {
  SchemaForm,
  type SchemaFormField,
  type SchemaFormObject,
  type SchemaFormSubmission,
} from '@omniviewdev/kit';
import { useState, type ReactElement } from 'react';
import styles from './SchemaForm.examples.module.css';

// A form written the way a consumer writes it: the caller owns the draft and the errors, and decides what a submit does. The examples only say which fields a
// submit changed, never a value: a value may be a secret.
function useDraft(initial: SchemaFormObject): {
  readonly value: SchemaFormObject;
  readonly onValueChange: (next: SchemaFormObject) => void;
  readonly onSubmit: (submission: SchemaFormSubmission) => void;
  readonly note: ReactElement;
} {
  const [value, setValue] = useState<SchemaFormObject>(initial);
  const [sent, setSent] = useState<SchemaFormSubmission | undefined>(undefined);
  const changed = sent?.changes.map((entry) => entry.pointer).join(', ');
  return {
    value,
    onValueChange: setValue,
    onSubmit: setSent,
    note: (
      <pre className={styles.note}>
        {sent === undefined
          ? 'Nothing sent yet.'
          : `Asked to send changes to ${changed === '' ? 'nothing' : (changed ?? 'nothing')}`}
      </pre>
    ),
  };
}

const WIDGET: readonly SchemaFormField[] = [
  {
    name: 'name',
    label: 'Name',
    types: ['string'],
    required: true,
    description: 'The name the widget is ordered by.',
    default: 'bolt-m6',
  },
  {
    name: 'quantity',
    label: 'Quantity',
    types: ['integer'],
    description: 'How many are in stock.',
    default: 100,
  },
  {
    name: 'finish',
    label: 'Finish',
    types: ['string'],
    enum: ['zinc', 'black', 'plain'],
    default: 'zinc',
  },
  { name: 'active', label: 'Active', types: ['boolean'] },
  {
    name: 'notes',
    label: 'Notes',
    types: ['string'],
    format: 'textarea',
    description: 'Anything the packer should know.',
  },
  { name: 'created', label: 'Created', types: ['string'], readOnly: true },
];

/** Required fields have a star and a submit with none is held back, with the focus on the first field that says why. A default is the placeholder of its field and is never put in the draft. A read-only field is not drawn. */
export const Basics = () => {
  const draft = useDraft({});
  return (
    <div className={styles.frame}>
      <SchemaForm
        label="Widget"
        fields={WIDGET}
        value={draft.value}
        onValueChange={draft.onValueChange}
        onSubmit={draft.onSubmit}
        submit={{ label: 'Save' }}
      />
      {draft.note}
    </div>
  );
};

const SERVICE: readonly SchemaFormField[] = [
  { name: 'mode', label: 'Mode', types: ['string'], enum: ['plain', 'tls'], required: true },
  {
    name: 'certificate',
    label: 'Certificate name',
    types: ['string'],
    applicability: 'conditional',
    conditions: [{ when: [{ path: ['mode'], equals: ['tls'] }] }],
    description: 'Drawn while the mode is tls.',
  },
  {
    name: 'token',
    label: 'Token',
    types: ['string'],
    writeOnly: true,
    default: 'never-shown',
    description: 'Its value is never shown back.',
  },
  {
    name: 'limits',
    label: 'Limits',
    types: ['object'],
    children: [
      { name: 'cpu', label: 'CPU', types: ['number'], description: 'Cores.' },
      {
        name: 'memory',
        label: 'Memory',
        types: ['integer'],
        description: 'Mebibytes.',
        deprecated: true,
      },
    ],
  },
  { name: 'ports', label: 'Port', types: ['array'], items: { types: ['integer'] } },
];

/** A conditional field is drawn while one of its conditions holds. A write-only field is a secret input. An object is a group, and a list has Add and Remove. */
export const Conditional = () => {
  const draft = useDraft({ mode: 'plain', ports: [80] });
  return (
    <div className={styles.frame}>
      <SchemaForm
        label="Service"
        fields={SERVICE}
        value={draft.value}
        onValueChange={draft.onValueChange}
        onSubmit={draft.onSubmit}
        submit={{ label: 'Save' }}
      />
      {draft.note}
    </div>
  );
};

const ROUTES: readonly SchemaFormField[] = [
  {
    name: 'rules',
    label: 'Rule',
    types: ['array'],
    items: {
      types: ['object'],
      children: [
        { name: 'host', label: 'Host name', types: ['string'] },
        {
          name: 'paths',
          label: 'Path',
          types: ['array'],
          items: {
            types: ['object'],
            children: [
              { name: 'prefix', label: 'Path prefix', types: ['string'] },
              {
                name: 'match',
                label: 'Match',
                types: ['string'],
                enum: ['exact', 'prefix', 'regular expression'],
              },
              { name: 'weight', label: 'Weight', types: ['integer'] },
            ],
          },
        },
      ],
    },
  },
];

/** A list of objects that hold a list of objects. In a narrow place a field's label stands above its control, and a group takes little of the width. */
export const Nested = () => {
  const draft = useDraft({
    rules: [{ host: 'shop.example.com', paths: [{ prefix: '/cart', weight: 10 }] }],
  });
  return (
    <div className={styles.frame}>
      <SchemaForm
        label="Routes"
        fields={ROUTES}
        value={draft.value}
        onValueChange={draft.onValueChange}
        onSubmit={draft.onSubmit}
        submit={{ label: 'Save' }}
      />
      {draft.note}
    </div>
  );
};

/** What the server said of each field, by JSON Pointer, is drawn on its field and named to a screen reader; one that no drawn field takes is drawn above the form. */
export const WithErrors = () => {
  const draft = useDraft({ name: '', quantity: 1 });
  return (
    <div className={styles.frame}>
      <SchemaForm
        label="Widget"
        fields={WIDGET}
        value={draft.value}
        onValueChange={draft.onValueChange}
        onSubmit={draft.onSubmit}
        errors={{
          '/name': 'Name taken. Choose another.',
          '/quantity': 'Must be at least 10.',
          '/weight': 'Not a field of this widget.',
        }}
        submit={{ label: 'Save' }}
        cancel={{ label: 'Cancel', onSelect: () => undefined }}
      />
      {draft.note}
    </div>
  );
};

/** A field model the form cannot trust (a name twice) is refused with a sentence, never narrowed. */
export const Refused = () => (
  <div className={styles.frame}>
    <SchemaForm
      label="Widget"
      fields={[
        { name: 'name', types: ['string'] },
        { name: 'name', types: ['integer'] },
      ]}
      value={{}}
      onValueChange={() => undefined}
    />
  </div>
);
