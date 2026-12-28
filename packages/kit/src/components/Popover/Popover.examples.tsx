import { Button, Icon, KeyValue, Popover, Stack, Text } from '@omniviewdev/kit';
import { useState } from 'react';

/** The state of something at a glance, in the trigger's face: a glyph and a value. The detail is in the panel, opened by a press. */
export const Default = () => (
  <Popover
    label="Sync"
    face={
      <>
        <Icon name="refresh" />3
      </>
    }
  >
    <KeyValue
      labelWidth={96}
      rows={[
        { label: 'Pending', value: '3' },
        { label: 'Last run', value: '12:04:31' },
        { label: 'Target', value: 'registry.example.test', mono: true },
      ]}
    />
  </Popover>
);

/** Work under way: the glyph that starts the face turns where motion is allowed, and the description says the state to a screen reader after the name. */
export const Busy = () => (
  <Popover
    label="Export"
    description="45% done"
    busy
    face={
      <>
        <Icon name="loader-circle" />
        45%
      </>
    }
  >
    <KeyValue
      labelWidth={96}
      rows={[
        { label: 'Rows', value: '12,408' },
        { label: 'Size', value: '3.2 MiB' },
      ]}
    />
  </Popover>
);

/** A trigger at the end of a lane lines its panel up with its own end edge, and the panel is as wide as it is asked to be: narrow, standard or wide. */
export const AlignedToTheEnd = () => (
  <Stack direction="row" justify="end">
    <Popover label="Connections" align="end" width="wide" face={<Icon name="network" />}>
      <KeyValue
        labelWidth={130}
        rows={[
          { label: 'Cluster', value: 'kind-kind' },
          { label: 'API server', value: 'https://127.0.0.1:6443', mono: true },
          { label: 'Contexts', value: '1' },
        ]}
      />
    </Popover>
  </Stack>
);

/** The caller owns the state when it gives `open` and `onOpenChange`: it can open the panel from elsewhere, and it hears every change. */
export function Controlled() {
  const [open, setOpen] = useState(false);
  return (
    <Stack direction="row" gap={8} align="center">
      <Popover
        label="Queue"
        open={open}
        onOpenChange={setOpen}
        face={
          <>
            <Icon name="clock" />7
          </>
        }
      >
        <KeyValue
          labelWidth={96}
          rows={[
            { label: 'Waiting', value: '7' },
            { label: 'Running', value: '2' },
          ]}
        />
      </Popover>
      <Button
        size="compact"
        onClick={() => {
          setOpen((current) => !current);
        }}
      >
        {open ? 'Close queue' : 'Open queue'}
      </Button>
      <Text variant="caption" tone="muted">
        {open ? 'Open' : 'Closed'}
      </Text>
    </Stack>
  );
}
