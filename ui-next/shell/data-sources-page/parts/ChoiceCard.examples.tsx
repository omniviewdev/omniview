import { CardGrid, RovingGroup, Stack } from '@omniviewdev/kit';
import { useState } from 'react';
import { ChoiceCard } from './ChoiceCard';

const METRICS = [{ icon: 'chart-column', label: 'Metrics' }] as const;
const TYPES = [
  { id: 'one', title: 'Prometheus', icon: 'SiPrometheus', description: 'A metrics server you run. Also servers that speak its language.' },
  { id: 'two', title: 'Grafana', icon: 'SiGrafana', description: 'Reads the metrics your Grafana already has.' },
  { id: 'three', title: 'Another store', icon: 'database', description: 'The hosted metrics of an account.' },
] as const;

/** One of a choice: the cards share one Tab stop, the arrows move among them, Space or Enter chooses. */
export const Choice = () => {
  const [chosen, setChosen] = useState<string>('one');
  return (
    <RovingGroup label="Type of source" gap={8} wrap align="stretch">
      {TYPES.map((type) => (
        <ChoiceCard
          key={type.id}
          title={type.title}
          note="Metrics plugin"
          description={type.description}
          icon={type.icon}
          gives={METRICS}
          chosen={chosen === type.id}
          onSelect={() => {
            setChosen(type.id);
          }}
        />
      ))}
    </RovingGroup>
  );
};

/** Cards that start something, in a grid. */
export const Starters = () => (
  <CardGrid
    label="Add a source"
    items={TYPES}
    getKey={(type) => type.id}
    renderCard={(type) => <ChoiceCard title={type.title} note="Metrics plugin" description={type.description} icon={type.icon} gives={METRICS} onSelect={() => undefined} />}
  />
);

/** A card that cannot be chosen says why; a plugin's long words are cut. */
export const Edges = () => (
  <Stack gap={8}>
    <ChoiceCard title="Grafana" note="Metrics plugin" icon="SiGrafana" gives={METRICS} disabledReason="The plugin is off." onSelect={() => undefined} />
    <ChoiceCard
      title={'A very long product name of a plugin '.repeat(4)}
      note={'by a plugin with a long name of its own '.repeat(3)}
      description={'読み取り専用の長い説明です。'.repeat(20)}
      icon="__proto__"
      gives={METRICS}
      onSelect={() => undefined}
    />
  </Stack>
);
