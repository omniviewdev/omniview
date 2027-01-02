import { Field, RichSelect, type RichSelectOption } from '@omniviewdev/kit';
import { useState } from 'react';

// The data is neutral: the services of an imaginary organisation, each with the mark a person knows it by. A mark may also be an `image` (a path on the window's own origin, as a plugin's icon is); an example has none to serve, and a path that
// answers 404 is a page error in the parts probe, so every mark here is a glyph in a hue.

const SERVICES: readonly RichSelectOption[] = [
  { value: 'atlas', label: 'Atlas Deploy', visual: { icon: 'rocket', tone: 'teal' } },
  { value: 'borealis', label: 'Borealis Registry', visual: { icon: 'package', tone: 'blue' } },
  { value: 'cirrus', label: 'Cirrus Metrics', visual: { icon: 'gauge', tone: 'orange' } },
  { value: 'delta', label: 'Delta Vault', visual: { icon: 'lock', tone: 'purple' } },
];

/** A select written the way a consumer writes it: in a field, the caller holding the choice. */
function Chosen({
  initial,
  options = SERVICES,
  placeholder = 'Choose a service',
  label = 'Service',
  required = true,
}: {
  readonly initial: string;
  readonly options?: readonly RichSelectOption[];
  readonly placeholder?: string;
  readonly label?: string;
  readonly required?: boolean;
}) {
  const [value, setValue] = useState(initial);
  return (
    <Field label={label} layout="stacked" required={required}>
      <RichSelect
        value={value}
        onValueChange={setValue}
        options={options}
        placeholder={placeholder}
      />
    </Field>
  );
}

/** Nothing chosen: the placeholder, muted. The list opens on its first row that can be chosen. */
export const Placeholder = () => <Chosen initial="" />;

/** One chosen: its mark and its words in the closed select, and in the list the same marks with the chosen row ticked. The list opens on the chosen row. */
export const WithChoice = () => <Chosen initial="borealis" />;

/** Options that carry a glyph in a hue and no image: the kinds of a thing, known by their glyphs. */
export const Kinds = () => (
  <Chosen
    label="Kind"
    placeholder="Choose a kind"
    initial="key"
    options={[
      { value: 'key', label: 'Access key', visual: { icon: 'key-round', tone: 'blue' } },
      { value: 'login', label: 'Username and password', visual: { icon: 'lock', tone: 'purple' } },
      {
        value: 'certificate',
        label: 'Certificate',
        visual: { icon: 'shield-check', tone: 'green' },
      },
      { value: 'shell', label: 'Shell key', visual: { icon: 'square-terminal', tone: 'orange' } },
    ]}
  />
);

/** A second line under each label, muted. When any option has one every row is two lines high. */
export const WithSecondLine = () => (
  <Chosen
    label="Kind"
    placeholder="Choose a kind"
    initial=""
    options={[
      {
        value: 'key',
        label: 'Access key',
        description: 'Key ID, secret',
        visual: { icon: 'key-round', tone: 'blue' },
      },
      {
        value: 'login',
        label: 'Username and password',
        description: 'Username, password',
        visual: { icon: 'lock', tone: 'purple' },
      },
    ]}
  />
);

/** An option that cannot be chosen now says why in its second line and its tooltip. The arrows still reach it, and nothing happens when it is chosen. */
export const OptionUnavailable = () => (
  <Chosen
    initial=""
    options={SERVICES.map((option) =>
      option.value === 'cirrus' ? { ...option, disabledReason: 'Not running.' } : option,
    )}
  />
);

/** The value is a fact: it does not open, and the lane of its field says why. */
export const Locked = () => (
  <Field label="Service" layout="stacked" disabledReason="The service is chosen.">
    <RichSelect value="atlas" onValueChange={() => undefined} options={SERVICES} />
  </Field>
);

/** A field that says what is wrong: the select takes the error edge, and the lane says it. */
export const Invalid = () => (
  <Field
    label="Service"
    layout="stacked"
    required
    message={{ kind: 'error', text: 'Choose a service.' }}
  >
    <RichSelect
      value=""
      onValueChange={() => undefined}
      options={SERVICES}
      placeholder="Choose a service"
      invalid
    />
  </Field>
);

const TARGETS: readonly RichSelectOption[] = Array.from({ length: 24 }, (_, at) => ({
  value: `target-${String(at)}`,
  label: `${['orders', 'billing', 'search', 'media'][at % 4] ?? 'orders'}-${String(at + 1).padStart(2, '0')}`,
  description: `${['orders', 'billing', 'search', 'media'][at % 4] ?? 'orders'}-${String(at + 1)}.north-1.example.test`,
  meta: at % 3 === 0 ? 'Gateway' : 'Balancer · north-1',
  visual: at % 3 === 0 ? { icon: 'globe', tone: 'purple' } : { icon: 'network', tone: 'orange' },
}));

/** Too many options to read: the list has a field that narrows it by the label and the second line, and every option ends in a few muted words, which the closed select says too. */
export const Searchable = () => {
  const [value, setValue] = useState('target-1');
  return (
    <Field label="Target" layout="stacked">
      <RichSelect
        value={value}
        onValueChange={setValue}
        options={TARGETS}
        search="Search targets"
        placeholder="Choose a target"
      />
    </Field>
  );
};
