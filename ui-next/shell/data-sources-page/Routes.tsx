import { Button, Field, Notice, SectionCard, Select, Stack, Text } from '@omniviewdev/kit';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostConnection } from '../../plugins/host/connections';
import styles from './DataSourcesPage.module.css';
import type { Binding, CatalogSignal, Datasource, DatasourcesClient, Preference, Provider, Source, Target } from './types';
import { sentenceOf } from './words';

// The saved routes of a connection: the providers' connections that are bound to it, so that they can answer for its resources, and which source serves a signal that more than one can. A binding tells the other plugin of the connection's resources, so the host asks a
// person before it adds one; it is added from a press and from nowhere else. Nothing is shown as bound or chosen until the list says so.

/** A connection of a provider, by what a person reads. */
export type NamedTarget = { readonly target: Target; readonly title: string };

const AUTOMATIC = 'automatic';
const NO_DATASOURCE = 'none';
const NO_SIGNALS = 'This connection\'s plugin serves no signals, so nothing can be bound to it.';
const keyOf = (plugin: string, connection: string, datasource = ''): string => JSON.stringify([plugin, connection, datasource]);

type RoutesProps = {
  readonly client: DatasourcesClient;
  readonly about: Target;
  /** The connections of providers that can be bound. */
  readonly providers: readonly NamedTarget[];
  readonly nameOf: (plugin: string, connection: string) => string;
  /** Moves when the person asks for everything again. */
  readonly turn: number;
};

type Held = { readonly bindings: readonly Binding[]; readonly preferences: readonly Preference[]; readonly signals: readonly CatalogSignal[] };

/** The sources that claim a signal, each once. */
function sourcesOf(signal: CatalogSignal): readonly Source[] {
  const found = new Map<string, Source>();
  for (const source of [signal.source, ...signal.alternatives.map((other) => other.source)]) {
    found.set(keyOf(source.pluginId, source.connectionId, source.datasourceUid), source);
  }

  return [...found.values()];
}

function Routes({ client, about, providers, nameOf, turn }: RoutesProps) {
  const [held, setHeld] = useState<Held | undefined>(undefined);
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [chosen, setChosen] = useState('');
  const [datasources, setDatasources] = useState<readonly Datasource[]>([]);
  const [datasource, setDatasource] = useState(NO_DATASOURCE);
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const { plugin, connection } = about;

  const run = useCallback((call: () => Promise<void>): void => {
    if (running.current) {
      return;
    }

    running.current = true;
    setBusy(true);
    void call().finally(() => {
      running.current = false;
      setBusy(false);
    });
  }, []);
  const relist = useCallback(async (): Promise<void> => {
    const of = { plugin, connection };
    try {
      const bindings = await client.bindings(of);
      const preferences = await client.preferences(of);
      // The bound sources are listed whether or not the catalog answers.
      const signals = await client.signals(of).catch(() => []);
      setHeld({ bindings, preferences, signals });
    } catch (error) {
      setHeld(undefined);
      setRefused(sentenceOf(error));
    }
  }, [client, plugin, connection]);

  useEffect(() => {
    run(relist);
  }, [run, relist, turn]);

  /** Makes a change, and then shows what the lists say of it, whatever the host answered. */
  const change = (call: () => Promise<void>): void => {
    run(async () => {
      setRefused(undefined);
      let failed: string | undefined;
      try {
        await call();
      } catch (error) {
        failed = sentenceOf(error);
      }

      await relist();
      if (failed !== undefined) {
        setRefused(failed);
      }
    });
  };

  const provider = providers.find((candidate) => keyOf(candidate.target.plugin, candidate.target.connection) === chosen);
  const choose = (next: string): void => {
    setChosen(next);
    setDatasource(NO_DATASOURCE);
    setDatasources([]);
    const of = providers.find((candidate) => keyOf(candidate.target.plugin, candidate.target.connection) === next);
    if (of !== undefined) {
      run(async () => {
        // A provider with no datasources to name is bound as a whole.
        setDatasources((await client.list(of.target).catch(() => undefined))?.datasources ?? []);
      });
    }
  };

  const bind = (): void => {
    if (provider !== undefined) {
      change(async () => client.addBinding(about, provider.target, datasource === NO_DATASOURCE ? '' : datasource));
    }
  };

  const working = busy ? 'Working' : undefined;

  return (
    <Stack gap={12}>
      {held?.bindings.length === 0 ? <Text tone="muted">Nothing is bound to this connection.</Text> : null}
      {held?.bindings.map((binding) => {
        const of = { plugin: binding.provider.pluginId, connection: binding.provider.connection };
        const title = `${nameOf(of.plugin, of.connection)}${binding.datasource === '' ? '' : ` (${binding.datasource})`}`;
        return (
          <div key={keyOf(of.plugin, of.connection, binding.datasource)} className={styles.row}>
            <span className={styles.name}>{[title, ...binding.values.map((value) => `${value.name}=${value.value}`)].join(' · ')}</span>
            <Button variant="ghost" size="compact" tone="danger" disabledReason={working} onClick={() => {
              change(async () => client.removeBinding(about, of, binding.datasource)); 
            }}>{`Remove ${title}`}</Button>
          </div>
        );
      })}
      <Field label="Bind to">
        <Select
          value={chosen}
          onValueChange={choose}
          options={providers.filter(({ target }) => target.plugin !== plugin || target.connection !== connection).map(({ target, title }) => ({ value: keyOf(target.plugin, target.connection), label: title }))}
          placeholder="Choose a source"
        />
      </Field>
      {datasources.length === 0 ? null : (
        <Field label="Data source">
          <Select value={datasource} onValueChange={setDatasource} options={[{ value: NO_DATASOURCE, label: 'Any' }, ...datasources.map((each) => ({ value: each.id, label: each.name }))]} />
        </Field>
      )}
      <Text tone="muted">A binding tells the other plugin the names, kinds and scopes of this connection&apos;s resources.</Text>
      <Button disabledReason={working ?? (provider === undefined ? 'Choose a source.' : undefined)} onClick={bind}>Bind</Button>
      {held?.signals.map((signal) => {
        const sources = sourcesOf(signal);
        const preference = held.preferences.find((each) => each.signal === signal.id);
        if (sources.length < 2 && preference === undefined) {
          return null;
        }

        const value = preference === undefined ? AUTOMATIC : keyOf(preference.source.pluginId, preference.source.connection, preference.datasource);
        return (
          <Field key={signal.id} label={signal.display || signal.id}>
            <Select
              value={value}
              onValueChange={(next) => {
                const source = sources.find((each) => keyOf(each.pluginId, each.connectionId, each.datasourceUid) === next);
                change(async () => client.setPreference(about, signal.id, source === undefined ? null : { plugin: source.pluginId, connection: source.connectionId }, source?.datasourceUid ?? ''));
              }}
              options={[
                { value: AUTOMATIC, label: 'Automatic' },
                ...sources.map((each) => ({ value: keyOf(each.pluginId, each.connectionId, each.datasourceUid), label: `${nameOf(each.pluginId, each.connectionId)}${each.datasourceUid === '' ? '' : ` (${each.datasourceUid})`}` })),
              ]}
            />
          </Field>
        );
      })}
      {refused === undefined ? null : <Notice tone="error" live="alert">{refused}</Notice>}
    </Stack>
  );
}

type SectionProps = {
  readonly client: DatasourcesClient;
  readonly serving: readonly Provider[];
  readonly connections: readonly HostConnection[];
  readonly providers: readonly NamedTarget[];
  readonly turn: number;
};

/** The routes of the connection a person chooses among those of the window. */
export function RoutesSection({ client, serving, connections, providers, turn }: SectionProps) {
  const [chosen, setChosen] = useState('');
  const about = connections.find((candidate) => keyOf(candidate.plugin, candidate.key) === chosen);
  const nameOf = (plugin: string, connection: string): string => {
    const provided = providers.find(({ target }) => target.plugin === plugin && target.connection === connection);
    return provided?.title ?? connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection)?.name ?? plugin;
  };

  const serves = about !== undefined && serving.some((provider) => provider.pluginId === about.plugin);

  return (
    <section aria-label="Sources of a connection">
      <SectionCard title="Sources of a connection" pad>
        <Stack gap={12}>
          <Field label="Connection">
            <Select
              value={chosen}
              onValueChange={setChosen}
              options={connections.map((candidate) => ({ value: keyOf(candidate.plugin, candidate.key), label: `${candidate.name} \u00b7 ${serving.find((provider) => provider.pluginId === candidate.plugin)?.name ?? candidate.plugin}` }))}
              placeholder="Choose a connection"
            />
          </Field>
          {about !== undefined && !serves ? <Text tone="muted">{NO_SIGNALS}</Text> : null}
          {about !== undefined && serves ? <Routes key={chosen} client={client} about={{ plugin: about.plugin, connection: about.key }} providers={providers} nameOf={nameOf} turn={turn} /> : null}
        </Stack>
      </SectionCard>
    </section>
  );
}
