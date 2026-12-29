import {
  Button,
  ScopePicker,
  useScopePicker,
  type ScopePickerModel,
  type ScopePickerOption,
} from '@omniviewdev/kit';
import { useState } from 'react';

const available = { role: 'info', word: 'Available' } as const;
const options: readonly ScopePickerOption[] = [
  { id: 'north', label: 'North', state: available },
  { id: 'south', label: 'South', state: available },
];
const regions = {
  title: 'Regions',
  placeholder: 'Search regions',
  empty: 'No regions',
  icon: 'layers',
  options,
} as const;

function Trigger({ label, picker }: { readonly label: string; readonly picker: ScopePickerModel }) {
  const { triggerProps, popupProps } = useScopePicker(picker);
  return (
    <>
      <Button
        icon={picker.icon}
        size="compact"
        chevron
        aria-haspopup={triggerProps['aria-haspopup']}
        aria-expanded={triggerProps['aria-expanded']}
        aria-controls={triggerProps['aria-controls']}
        onPointerDown={triggerProps.onPointerDown}
        onClick={triggerProps.onClick}
        onKeyDown={triggerProps.onKeyDown}
      >
        {label}
      </Button>
      {popupProps === null ? null : (
        <ScopePicker
          picker={popupProps.picker}
          anchor={popupProps.anchor}
          id={popupProps.id}
          onClose={popupProps.onClose}
        />
      )}
    </>
  );
}

export function OneRegion() {
  const [current, setCurrent] = useState('north');
  return (
    <Trigger
      label={`Region: ${options.find((option) => option.id === current)?.label ?? 'Choose'}`}
      picker={{ ...regions, current, onChoose: setCurrent }}
    />
  );
}

export function ManyRegions() {
  const [chosen, setChosen] = useState<readonly string[]>([]);
  const label = chosen.length === 0 ? 'All regions' : `${String(chosen.length)} selected`;
  return (
    <Trigger
      label={label}
      picker={{ ...regions, many: { all: 'All regions', chosen, onChange: setChosen } }}
    />
  );
}

export function TypedRegion() {
  const [chosen, setChosen] = useState<readonly string[]>([]);
  return (
    <Trigger
      label={chosen.length === 0 ? 'All regions' : chosen.join(', ')}
      picker={{
        ...regions,
        options: chosen.map((id) => ({ id, label: id, state: { role: 'info', word: 'Chosen' } })),
        note: 'The list could not be read. Type a region to choose it.',
        many: { all: 'All regions', chosen, onChange: setChosen, accept: true },
      }}
    />
  );
}
