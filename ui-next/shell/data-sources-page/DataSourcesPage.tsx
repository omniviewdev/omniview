import { Button, EmptyState, ErrorBody, Field, FormActions, LoadingBody, Notice, PageHeader, SectionCard, SegmentedControl, Select, Sheet, Stack, Text, TextInput, ViewFrame } from '@omniviewdev/kit';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { BindSheet, type BindMode } from '../credentials-page/BindSheet';
import { boundTo } from '../credentials-page/core/bindings';
import type { CredentialsClient } from '../credentials-page/core/types';
import { createCredentialsStore, type ConnectionSource, type CredentialsStore } from '../credentials-page/store';
import styles from './DataSourcesPage.module.css';
import type { Datasource, DatasourcesClient, Form, Provider, SettingField, Target, TestResult } from './types';

// The Data sources page of the host: for every connection of a plugin that serves signals and answers a form, the datasources saved for it, and the form to add, test, change and delete one. It is a host page and knows no plugin: what a datasource
// takes, what it is called and what it may be bound to are what the plugin's form says. No setting is a secret; a credential is bound to a slot of a SAVED datasource with the sheet of the Credentials page, and never passes through this one.
//
// The host asks a person before it saves, deletes or tests. Nothing is shown as saved until the list says so. A connection runs one call at a time. What the page read it keeps only while it is drawn.

export const DATA_SOURCES_PAGE = 'data-sources';
export const DATA_SOURCES_ROUTE = { plugin: HOST_PLUGIN, contribution: DATA_SOURCES_PAGE } as const;

export type DataSourcesPageDeps = { readonly client: DatasourcesClient; readonly credentials: CredentialsClient };

const NO_CONNECTIONS_STATE = { loaded: true, failed: false, connections: [] } as const;
const NO_CONNECTIONS: ConnectionSource = { subscribe: () => () => undefined, getSnapshot: () => NO_CONNECTIONS_STATE, refresh: async () => undefined };
const NO_SLOT = 'none';
const NEW: Datasource = { id: '', name: '', credentialSlot: '', settings: [] };
const ISSUES: Readonly<Record<string, string>> = {
  required: 'It is required.',
  invalid: 'It is not valid.',
  unreachable: 'It could not be reached.',
  unauthorized: 'The credential was refused.',
  failed: 'The test failed.',
};
const issueWords = (code: string): string => (Object.hasOwn(ISSUES, code) ? ISSUES[code] : ISSUES.failed) ?? 'The test failed.';
const sentenceOf = (error: unknown): string => parseAppError(error).detail || 'Omniview did not answer.';

/** A connection the page shows. `fixed`: the host fixes it for the plugin, and a credential is then bound to each datasource; else to the connection. */
type Shown = { readonly target: Target; readonly title: string; readonly fixed: boolean; readonly connected: boolean };

function SettingInput({ field, value, onChange }: { readonly field: SettingField; readonly value: string; readonly onChange: (value: string) => void }) {
  if (field.type === 'boolean') {
    return (
      <SegmentedControl
        label={field.display}
        value={value === 'true' ? 'true' : 'false'}
        onValueChange={onChange}
        options={[{ value: 'false', label: 'Off' }, { value: 'true', label: 'On' }]}
      />
    );
  }

  if (field.type === 'choice') {
    return <Select value={value} onValueChange={onChange} options={field.choices.map((choice) => ({ value: choice, label: choice }))} placeholder="Choose" />;
  }

  return <TextInput label={field.display} value={value} onValueChange={onChange} mono={field.type !== 'text'} />;
}

type EditorProps = {
  readonly client: DatasourcesClient;
  readonly target: Target;
  readonly form: Form;
  readonly saved: Datasource;
  /** Whether a call of this connection runs, and how one is started: a second while one runs is not made. */
  readonly busy: boolean;
  readonly run: (call: () => Promise<void>) => void;
  readonly relist: () => Promise<void>;
  readonly onClose: () => void;
};

function Editor({ client, target, form, saved, busy, run, relist, onClose }: EditorProps) {
  const [name, setName] = useState(saved.name);
  const [slot, setSlot] = useState(saved.credentialSlot);
  const [values, setValues] = useState<ReadonlyMap<string, string>>(() => new Map(saved.settings.map((setting) => [setting.name, setting.value])));
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [tested, setTested] = useState<TestResult | undefined>(undefined);
  const [changed, setChanged] = useState(false);
  const edited = (): void => {
    setChanged(true);
    setTested(undefined);
  };

  const typed = (): Datasource => ({
    id: saved.id,
    name,
    credentialSlot: slot,
    settings: form.fields.flatMap((field) => {
      const value = values.get(field.name) ?? '';
      return value === '' ? [] : [{ name: field.name, value }];
    }),
  });
  const save = (): void => {
    run(async () => {
      setRefused(undefined);
      try {
        await client.save(target, typed());
      } catch (error) {
        setRefused(sentenceOf(error));
        // Whether it was saved may not be known: the list says.
        await relist();
        return;
      }

      await relist();
      onClose();
    });
  };

  const test = (): void => {
    run(async () => {
      setRefused(undefined);
      setTested(undefined);
      // A saved datasource that is as it was is tested by its id, with its credential; values that are not saved are tested with none.
      const asked = saved.id !== '' && !changed ? { ...NEW, id: saved.id } : { ...typed(), id: '', credentialSlot: '' };
      try {
        setTested(await client.test(target, asked));
      } catch (error) {
        setRefused(sentenceOf(error));
      }
    });
  };

  const issuesOf = (field: string): string | undefined => tested?.issues.find((issue) => issue.field === field)?.code;
  const general = issuesOf('');
  const missing = name === '' ? 'Give it a name.' : form.fields.some((field) => field.required && field.type !== 'boolean' && (values.get(field.name) ?? '') === '') ? 'Fill the required fields.' : undefined;
  const working = busy ? 'Working' : undefined;

  return (
    <Sheet
      title={saved.id === '' ? 'Add data source' : 'Edit data source'}
      icon="database"
      size="narrow"
      onClose={onClose}
      closeDisabledReason={working}
      footer={
        <FormActions
          cancel={{ label: 'Cancel', onSelect: busy ? () => undefined : onClose }}
          secondary={[{ label: 'Test', onSelect: test, disabledReason: working ?? missing }]}
          primary={{ label: 'Save', onSelect: save, disabledReason: working ?? missing }}
        />
      }
    >
      <Field label="Name" required>
        <TextInput label="Name" value={name} onValueChange={(next) => {
          setName(next); edited(); 
        }} />
      </Field>
      {form.fields.map((field) => {
        const issue = issuesOf(field.name);
        return (
          <Field key={field.name} label={field.display} required={field.required} help={issue === undefined ? field.help || undefined : issueWords(issue)}>
            <SettingInput
              field={field}
              value={values.get(field.name) ?? ''}
              onChange={(next) => {
                setValues((before) => new Map(before).set(field.name, next));
                edited();
              }}
            />
          </Field>
        );
      })}
      {form.credentialSlots.length === 0 ? null : (
        <Field label="Credential slot" help="A credential is bound to the slot after the data source is saved.">
          <Select
            value={slot === '' ? NO_SLOT : slot}
            onValueChange={(next) => {
              setSlot(next === NO_SLOT ? '' : next); edited(); 
            }}
            options={[{ value: NO_SLOT, label: 'None' }, ...form.credentialSlots.map((candidate) => ({ value: candidate.name, label: candidate.name }))]}
          />
        </Field>
      )}
      {tested?.ok === true ? <Notice tone="success">The test passed.</Notice> : null}
      {tested?.ok === false ? <Notice tone="error">{general === undefined ? 'The test failed.' : issueWords(general)}</Notice> : null}
      {refused === undefined ? null : <Notice tone="error" live="alert">{refused}</Notice>}
    </Sheet>
  );
}

type CardProps = {
  readonly client: DatasourcesClient;
  readonly shown: Shown;
  readonly credentials: CredentialsStore;
};

function ConnectionCard({ client, shown: { target, title, fixed, connected }, credentials }: CardProps) {
  const [form, setForm] = useState<Form | undefined>(undefined);
  const [list, setList] = useState<{ readonly datasources: readonly Datasource[]; readonly droppedValues: number } | undefined>(undefined);
  const [failed, setFailed] = useState<string | undefined>(undefined);
  const [editing, setEditing] = useState<Datasource | undefined>(undefined);
  const [binding, setBinding] = useState<BindMode | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const snapshot = useSyncExternalStore(credentials.subscribe, credentials.getSnapshot);
  const { plugin, connection } = target;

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
    try {
      setList(await client.list({ plugin, connection }));
      setFailed(undefined);
    } catch (error) {
      setList(undefined);
      setFailed(sentenceOf(error));
    }
  }, [client, plugin, connection]);

  // One after the other: the host runs one call of a connection at a time.
  useEffect(() => {
    run(async () => {
      let answered: Form;
      try {
        answered = await client.settings({ plugin, connection });
      } catch {
        // A connection that answers no form has no datasources to show.
        return;
      }

      setForm(answered);
      await relist();
    });
  }, [client, plugin, connection, relist, run]);

  if (form === undefined) {
    return null;
  }

  const bind = (datasource: Datasource): void => {
    const of = fixed ? datasource.id : connection;
    const slot = datasource.credentialSlot;
    const current = boundTo(snapshot.rows, plugin, of, slot)?.row;
    const slotTitle = snapshot.declared(plugin)?.slots.find((candidate) => candidate.name === slot)?.title ?? slot;
    setBinding({ kind: 'change', plugin, meta: datasource.name, use: { connection: of, slot, slotTitle, name: datasource.name, connected: !fixed && connected }, current });
  };

  const remove = (datasource: Datasource): void => {
    run(async () => {
      setFailed(undefined);
      let refused: string | undefined;
      try {
        await client.remove(target, datasource.id);
      } catch (error) {
        refused = sentenceOf(error);
      }

      await relist();
      if (refused !== undefined) {
        setFailed(refused);
      }
    });
  };

  const working = busy ? 'Working' : undefined;
  const add = (): void => {
    setEditing(NEW);
  };

  const closeEditor = (): void => {
    setEditing(undefined);
  };

  const closeBinding = (): void => {
    setBinding(undefined);
  };

  return (
    <section aria-label={title}>
      <SectionCard title={title} actions={<Button variant="ghost" size="compact" disabledReason={working} onClick={add}>Add data source</Button>}>
        {failed === undefined ? null : <Notice tone="error" live="alert">{failed}</Notice>}
        {list === undefined || list.droppedValues === 0 ? null : <Notice tone="warning">{`${String(list.droppedValues)} values were left out for reading as secrets.`}</Notice>}
        {list?.datasources.length === 0 ? <Text tone="muted">No data source is saved.</Text> : null}
        {list?.datasources.map((datasource) => (
          <div key={datasource.id} className={styles.row}>
            <span className={styles.name}>{datasource.name}</span>
            {datasource.credentialSlot === '' ? null : <Button variant="ghost" size="compact" disabledReason={working} onClick={() => {
              bind(datasource); 
            }}>{`Credential for ${datasource.name}`}</Button>}
            <Button variant="ghost" size="compact" disabledReason={working} onClick={() => {
              setEditing(datasource); 
            }}>{`Edit ${datasource.name}`}</Button>
            <Button variant="ghost" size="compact" tone="danger" disabledReason={working} onClick={() => {
              remove(datasource); 
            }}>{`Delete ${datasource.name}`}</Button>
          </div>
        ))}
      </SectionCard>
      {editing === undefined ? null : <Editor client={client} target={target} form={form} saved={editing} busy={busy} run={run} relist={relist} onClose={closeEditor} />}
      {binding === undefined ? null : <BindSheet mode={binding} rows={snapshot.rows} connectionsOf={snapshot.connectionsOf} store={credentials} onClose={closeBinding} />}
    </section>
  );
}

function DataSourcesView({ deps, connections }: { readonly deps: DataSourcesPageDeps; readonly connections: HostPageProps['connections'] }) {
  const source = connections?.store ?? NO_CONNECTIONS;
  const { connections: listed } = useSyncExternalStore(source.subscribe, source.getSnapshot);
  const [credentials] = useState(() => createCredentialsStore({ client: deps.credentials, connections: source }));
  const [providers, setProviders] = useState<readonly Provider[] | 'failed' | undefined>(undefined);
  const [asked, setAsked] = useState(0);
  useEffect(() => {
    let live = true;
    deps.client.providers().then(
      (answer) => {
        if (live) {
          setProviders(answer);
        }
      },
      () => {
        if (live) {
          setProviders('failed');
        }
      },
    );
    return () => {
      live = false;
    };
  }, [deps.client, asked]);

  const shown: Shown[] = providers === undefined || providers === 'failed' ? [] : providers.flatMap((provider): Shown[] => (provider.connections.length > 0
    ? provider.connections.map((fixed) => ({ target: { plugin: provider.pluginId, connection: fixed.connection }, title: `${provider.name} \u00b7 ${fixed.name}`, fixed: true, connected: false }))
    : listed.filter((connection) => connection.plugin === provider.pluginId).map((connection) => ({ target: { plugin: provider.pluginId, connection: connection.key }, title: `${provider.name} \u00b7 ${connection.name}`, fixed: false, connected: connection.state === 'connected' }))));

  let body;
  if (providers === undefined) {
    body = <LoadingBody label="Loading data sources" columns={1} />;
  } else if (providers === 'failed') {
    body = <ErrorBody title="Couldn't read data sources" onRetry={() => {
      setProviders(undefined); setAsked((turn) => turn + 1); 
    }} />;
  } else if (shown.length === 0) {
    body = <EmptyState icon="database" title="No data sources to set up" hint="No connection of a plugin takes one." />;
  } else {
    body = (
      <Stack gap={24}>
        {shown.map((each) => <ConnectionCard key={`${each.target.plugin}\n${each.target.connection}`} client={deps.client} shown={each} credentials={credentials} />)}
      </Stack>
    );
  }

  return (
    <ViewFrame label="Data sources" header={<PageHeader title="Data sources" subtitle="Where signals are read from" tile={{ icon: 'database' }} />}>
      <div className={styles.page}>{body}</div>
    </ViewFrame>
  );
}

/** The Data sources page over `deps`: the host page the window registers (`registerHostPage`). Its palette command, "Data sources", comes from the registry. */
export function createDataSourcesPage(deps: DataSourcesPageDeps): HostPageDefinition {
  return {
    id: DATA_SOURCES_PAGE,
    title: 'Data sources',
    icon: 'database',
    layout: 'frame',
    Page: ({ connections }) => <DataSourcesView deps={deps} connections={connections} />,
  };
}
