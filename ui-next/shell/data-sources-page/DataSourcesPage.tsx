import { Button, EmptyState, ErrorBody, Field, FormActions, LoadingBody, Notice, PageHeader, SectionCard, SegmentedControl, Select, Sheet, Stack, Text, TextInput, ViewFrame } from '@omniviewdev/kit';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { BindSheet, type BindMode } from '../credentials-page/BindSheet';
import { boundTo, credentialsFor } from '../credentials-page/core/bindings';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type { CredentialsClient } from '../credentials-page/core/types';
import { createCredentialsStore, type ConnectionSource, type CredentialsStore } from '../credentials-page/store';
import { useMaybeNotices } from '../notices/context';
import styles from './DataSourcesPage.module.css';
import { oneAtATime } from './oneAtATime';
import { RoutesSection } from './Routes';
import type { Datasource, DatasourcesClient, Form, Provider, SettingField, Target, TestResult } from './types';
import { sentenceOf, verdictOf } from './words';

// The Data sources page of the host: for every connection of a plugin that serves signals and answers a form, the datasources saved for it, and the form to add, test, change and delete one. It is a host page and knows no plugin: what a datasource
// takes, what it is called and what it may be bound to are what the plugin's form says. No setting is a secret; a credential is bound to a slot of a SAVED datasource with the sheet of the Credentials page, and never passes through this one.
//
// The host asks a person before it saves, deletes or tests. Nothing is shown as saved until the list says so. A connection runs one call at a time. What the page read it keeps only while it is drawn.
//
// Under the datasources, the saved routes of a connection (`Routes.tsx`).
//
// What a person is told is what the page knows: which credential each datasource has, read again after every save and delete (a plugin may forget one without an event), where a credential goes before it is bound, and what a test did and did not prove.

export const DATA_SOURCES_PAGE = 'data-sources';
export const DATA_SOURCES_ROUTE = { plugin: HOST_PLUGIN, contribution: DATA_SOURCES_PAGE } as const;

export type DataSourcesPageDeps = {
  readonly client: DatasourcesClient;
  readonly credentials: CredentialsClient;
  /** Opens the Credentials page in the window, for a slot that no credential fits. */
  readonly openCredentials?: ((tabs: TabsStore) => void) | undefined;
};

type TabsStore = HostPageProps['tabs'];
const NO_CONNECTIONS_STATE = { loaded: true, failed: false, connections: [] } as const;
const NO_CONNECTIONS: ConnectionSource = { subscribe: () => () => undefined, getSnapshot: () => NO_CONNECTIONS_STATE, refresh: async () => undefined };
const NO_SLOT = 'none';
const NEW: Datasource = { id: '', name: '', credentialSlot: '', settings: [] };
const NOTHING: ReadonlySet<string> = new Set();
const ISSUES: Readonly<Record<string, string>> = {
  required: 'It is required.',
  invalid: 'It is not valid.',
  unreachable: 'It could not be reached.',
  unauthorized: 'The credential was refused.',
  failed: 'The test failed.',
};
const UNPROVEN = 'The address answered. The credential is tested after you save and bind it.';
const nameOf = (text: string): string => plain(text, BOUNDS.label);

/** A connection the page shows. `fixed`: the host fixes it for the plugin, and a credential is then bound to each datasource; else to the connection. */
type Shown = { readonly target: Target; readonly title: string; readonly connectionName: string; readonly fixed: boolean; readonly connected: boolean };

/** The fields that are empty and not marked required, which a plugin may need for some kinds all the same: what a refusal of the whole is explained with. */
function neededPerhaps(form: Form, values: ReadonlyMap<string, string>): string {
  const empty = form.fields.filter((field) => !field.required && field.type !== 'boolean' && field.help !== '' && (values.get(field.name) ?? '') === '');
  return empty.length === 0 ? '' : ` Some fields are needed only for some kinds: ${empty.map((field) => `${nameOf(field.display)} (${plain(field.help, BOUNDS.sentence)})`).join(' ')}`;
}

/** Where a datasource's addresses send, by their origins, with plain HTTP said in words. */
function destinations(form: Form, datasource: Datasource): readonly string[] {
  return datasource.settings.flatMap(({ name, value }) => {
    if (!form.fields.some((field) => field.name === name && field.type === 'url') || !URL.canParse(value)) {
      return [];
    }

    const url = new URL(value);
    return [`Sent to ${plain(url.origin, BOUNDS.label)}${url.protocol === 'http:' ? ' over plain HTTP: it is not encrypted on the way.' : '.'}`];
  });
}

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
  /** The ids that are listed now, and what follows a save: the list and the credentials are read again. */
  readonly listed: readonly Datasource[];
  readonly saving: () => void;
  readonly reread: () => Promise<readonly Datasource[] | undefined>;
  readonly slotTitle: (slot: string) => string;
  /** Whether the saved datasource of an id has a credential bound to its slot. */
  readonly hasCredential: (id: string, slot: string) => boolean;
  readonly onClose: () => void;
};

function Editor({ client, target, form, saved, busy, run, listed, saving, reread, slotTitle, hasCredential, onClose }: EditorProps) {
  const [id, setId] = useState(saved.id);
  const [name, setName] = useState(saved.name);
  // The only slot there is needs no choosing.
  const [slot, setSlot] = useState(saved.id === '' && form.credentialSlots.length === 1 ? (form.credentialSlots[0]?.name ?? '') : saved.credentialSlot);
  const [values, setValues] = useState<ReadonlyMap<string, string>>(() => new Map(saved.settings.map((setting) => [setting.name, setting.value])));
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [tested, setTested] = useState<{ readonly result: TestResult; readonly unsaved: boolean } | undefined>(undefined);
  const [changed, setChanged] = useState(false);
  const edited = (): void => {
    setChanged(true);
    setTested(undefined);
  };

  const typed = (): Datasource => ({
    id,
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
      setTested(undefined);
      const known = new Set(listed.map((datasource) => datasource.id));
      saving();
      try {
        await client.save(target, typed());
      } catch (error) {
        setRefused(`${sentenceOf(error)}${parseAppError(error).code === 'INVALID_REQUEST' ? neededPerhaps(form, values) : ''}`);
        // Whether it was saved may not be known: the list says, and one that was made is gone on with, so that no second one is.
        const after = await reread();
        const made = id === '' ? after?.find((datasource) => !known.has(datasource.id) && datasource.name === name) : undefined;
        if (made !== undefined) {
          setId(made.id);
        }

        return;
      }

      await reread();
      onClose();
    });
  };

  const test = (): void => {
    run(async () => {
      setRefused(undefined);
      setTested(undefined);
      // A saved datasource that is as it was is tested by its id, with its credential; values that are not saved are tested with none.
      const unsaved = id === '' || changed;
      const asked = unsaved ? { ...typed(), id: '', credentialSlot: '' } : { ...NEW, id };
      try {
        setTested({ result: await client.test(target, asked), unsaved });
      } catch (error) {
        setRefused(sentenceOf(error));
      }
    });
  };

  /** What an issue says: a credential that was not sent was not refused. */
  const wordsOf = (code: string): string => {
    if (code === 'unauthorized' && tested?.unsaved === true) {
      return 'The credential is tested after you save.';
    }

    if (code === 'unauthorized' && !hasCredential(id, slot)) {
      return 'No credential is bound.';
    }

    return (Object.hasOwn(ISSUES, code) ? ISSUES[code] : ISSUES.failed) ?? 'The test failed.';
  };

  const issuesOf = (field: string): string | undefined => tested?.result.issues.find((issue) => issue.field === field)?.code;
  const general = issuesOf('');
  const verdict = tested === undefined ? undefined : verdictOf(form, tested.result);
  const missing = name === '' ? 'Give it a name.' : form.fields.some((field) => field.required && field.type !== 'boolean' && (values.get(field.name) ?? '') === '') ? 'Fill the required fields.' : undefined;
  const working = busy ? 'Working' : undefined;

  return (
    <Sheet
      title={id === '' ? 'Add data source' : 'Edit data source'}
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
      <fieldset className={styles.fields} disabled={busy}>
        <Field label="Name" required>
          <TextInput label="Name" value={name} onValueChange={(next) => {
            setName(next); edited();
          }} />
        </Field>
        {form.fields.map((field) => {
          const issue = issuesOf(field.name);
          return (
            <Field key={field.name} label={field.display} required={field.required} help={field.help || undefined} message={issue === undefined || verdict !== undefined ? undefined : { kind: 'error', text: wordsOf(issue) }}>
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
              options={[{ value: NO_SLOT, label: 'None' }, ...form.credentialSlots.map((candidate) => ({ value: candidate.name, label: slotTitle(candidate.name) }))]}
            />
          </Field>
        )}
      </fieldset>
      {tested?.result.ok === true ? <Notice tone="success" live="status">{verdict ?? (tested.unsaved && form.credentialSlots.length > 0 ? UNPROVEN : 'The test passed.')}</Notice> : null}
      {tested?.result.ok === false ? <Notice tone="error" live="status">{verdict ?? (general === undefined ? 'The test failed.' : `${wordsOf(general)}${general === 'invalid' ? neededPerhaps(form, values) : ''}`)}</Notice> : null}
      {refused === undefined ? null : <Notice tone="error" live="alert">{refused}</Notice>}
    </Sheet>
  );
}

type CardProps = {
  readonly client: DatasourcesClient;
  readonly shown: Shown;
  readonly credentials: CredentialsStore;
  /** Moves when the person asks for everything again. */
  readonly turn: number;
  /** Says whether the connection turned out to take no datasource. */
  readonly onHidden: (hidden: boolean) => void;
  /** Says what the connection's list holds, or that it was not read: the rest of the page asks it no second time. */
  readonly onListed: (target: Target, datasources: readonly Datasource[] | undefined) => void;
  readonly openCredentials: (() => void) | undefined;
};

type Listed = { readonly datasources: readonly Datasource[]; readonly droppedValues: number };
type FormState = { readonly kind: 'loading' } | { readonly kind: 'hidden' } | { readonly kind: 'failed'; readonly sentence: string } | { readonly kind: 'ready'; readonly form: Form };

function ConnectionCard({ client, shown: { target, title, connectionName, fixed, connected }, credentials, turn, onHidden, onListed, openCredentials }: CardProps) {
  const [state, setState] = useState<FormState>({ kind: 'loading' });
  const [list, setList] = useState<Listed | undefined>(undefined);
  const [unread, setUnread] = useState<string | undefined>(undefined);
  const [failed, setFailed] = useState<string | undefined>(undefined);
  const [editing, setEditing] = useState<Datasource | undefined>(undefined);
  const [binding, setBinding] = useState<{ readonly mode: BindMode; readonly datasource: Datasource } | undefined>(undefined);
  // The datasources that had a credential before the last change.
  const [had, setHad] = useState(NOTHING);
  const [busy, setBusy] = useState(false);
  const pending = useRef(0);
  const chain = useRef(Promise.resolve());
  const section = useRef<HTMLElement>(null);
  const snapshot = useSyncExternalStore(credentials.subscribe, credentials.getSnapshot);
  const { plugin, connection } = target;

  // One after the other: the host runs one call of a connection at a time.
  const queue = useCallback((call: () => Promise<void>): void => {
    pending.current += 1;
    chain.current = chain.current
      .then(async () => {
        setBusy(true);
        await call();
      })
      .finally(() => {
        pending.current -= 1;
        if (pending.current === 0) {
          setBusy(false);
        }
      });
  }, []);
  /** A person's call, which is not made while one runs. */
  const run = useCallback((call: () => Promise<void>): void => {
    if (pending.current === 0) {
      queue(call);
    }
  }, [queue]);
  const relist = useCallback(async (): Promise<readonly Datasource[] | undefined> => {
    try {
      const next = await client.list({ plugin, connection });
      setList(next);
      setUnread(undefined);
      onListed({ plugin, connection }, next.datasources);
      return next.datasources;
    } catch (error) {
      setList(undefined);
      setUnread(sentenceOf(error));
      onListed({ plugin, connection }, undefined);
      return undefined;
    }
  }, [client, plugin, connection, onListed]);
  const load = useCallback(async (): Promise<void> => {
    let form: Form;
    try {
      form = await client.settings({ plugin, connection });
    } catch (error) {
      // Only a plugin that serves no datasources has none to show: every other failure may pass. A form that was answered before stays, with what a person typed in it.
      if (parseAppError(error).code === 'UNSUPPORTED') {
        setState({ kind: 'hidden' });
        return;
      }

      const sentence = sentenceOf(error);
      setState((before) => (before.kind === 'ready' ? before : { kind: 'failed', sentence }));
      setUnread(sentence);
      return;
    }

    setState({ kind: 'ready', form });
    await relist();
  }, [client, plugin, connection, relist]);

  // Asked again when the connection starts or stops, and when the person asks for everything again.
  useEffect(() => {
    queue(load);
  }, [queue, load, connected, turn]);
  const hidden = state.kind === 'hidden';
  useEffect(() => {
    onHidden(hidden);
  }, [hidden, onHidden]);

  if (state.kind === 'hidden') {
    return null;
  }

  if (state.kind !== 'ready') {
    return (
      <section aria-label={title}>
        <SectionCard title={title} pad>
          {state.kind === 'loading' ? <LoadingBody label="Loading data sources" columns={1} /> : (
            <Stack gap={8}>
              <Notice tone="error" live="alert">{state.sentence}</Notice>
              <Button disabledReason={busy ? 'Working' : undefined} onClick={() => {
                queue(load);
              }}>Try again</Button>
            </Stack>
          )}
        </SectionCard>
      </section>
    );
  }

  const { form } = state;
  const declared = snapshot.declared(plugin);
  const boundFor = (id: string): string => (fixed ? id : connection);
  const heldBy = (id: string, slot: string) => boundTo(snapshot.rows, plugin, boundFor(id), slot)?.row;
  const slotTitle = (slot: string): string => {
    const title = declared?.slots.find((candidate) => candidate.name === slot)?.title;
    return title === undefined || title === '' ? slot : title;
  };

  const saving = (): void => {
    setHad(new Set((list?.datasources ?? []).filter((datasource) => heldBy(datasource.id, datasource.credentialSlot) !== undefined).map((datasource) => datasource.id)));
  };

  const reread = async (): Promise<readonly Datasource[] | undefined> => {
    // A plugin may have forgotten a credential with the change, and says so to nobody.
    credentials.retry(plugin);
    return relist();
  };

  const bind = (datasource: Datasource): void => {
    const of = boundFor(datasource.id);
    const slot = datasource.credentialSlot;
    const name = nameOf(datasource.name);
    setBinding({
      datasource,
      mode: { kind: 'change', plugin, meta: name, use: { connection: of, slot, slotTitle: slotTitle(slot), name: fixed ? name : connectionName, connected: !fixed && connected }, current: heldBy(datasource.id, slot) },
    });
  };

  const remove = (datasource: Datasource): void => {
    run(async () => {
      setFailed(undefined);
      saving();
      try {
        await client.remove(target, datasource.id);
      } catch (error) {
        setFailed(sentenceOf(error));
      }

      await reread();
      // The button that was pressed is gone with its row.
      section.current?.querySelector('button')?.focus();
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

  let note;
  if (binding !== undefined) {
    const slot = binding.datasource.credentialSlot;
    const pins = form.credentialSlots.find((candidate) => candidate.name === slot)?.origins ?? [];
    const takes = declared?.slots.find((candidate) => candidate.name === slot);
    const none = takes !== undefined && credentialsFor(snapshot.rows, plugin, takes).length === 0;
    const sent = destinations(form, binding.datasource);
    note = (
      <Stack gap={8}>
        {sent.map((line) => <Text key={line}>{line}</Text>)}
        {sent.length === 0 && pins.length === 0 ? <Text>Where it is sent cannot be read from these settings.</Text> : null}
        {pins.length === 0 ? null : <Text>{`It goes only to ${pins.map((pin) => plain(pin, BOUNDS.label)).join(', ')}.`}</Text>}
        {fixed ? null : <Text>{`Every data source on ${connectionName} that uses this slot gets the credential.`}</Text>}
        {none && openCredentials !== undefined ? <Button onClick={openCredentials}>Open Credentials</Button> : null}
      </Stack>
    );
  }

  return (
    <section aria-label={title} ref={section}>
      <SectionCard title={title} actions={<Button variant="ghost" size="compact" disabledReason={working} onClick={add}>Add data source</Button>}>
        {failed === undefined && unread === undefined && (list === undefined || (list.droppedValues === 0 && list.datasources.length > 0)) ? null : (
          <Stack pad={12} gap={8}>
            {failed === undefined ? null : <Notice tone="error" live="alert">{failed}</Notice>}
            {unread === undefined ? null : (
              <Stack gap={8} align="start">
                <Notice tone="error" live="alert">{unread}</Notice>
                <Button disabledReason={working} onClick={() => {
                  run(async () => {
                    await relist();
                  });
                }}>Try again</Button>
              </Stack>
            )}
            {list === undefined || list.droppedValues === 0 ? null : <Notice tone="warning">{`${String(list.droppedValues)} values were left out for reading as secrets.`}</Notice>}
            {list?.datasources.length === 0 ? <Text tone="muted">No data source is saved.</Text> : null}
          </Stack>
        )}
        {list?.datasources.map((datasource) => {
          const name = nameOf(datasource.name);
          const slot = datasource.credentialSlot;
          const held = slot === '' ? undefined : heldBy(datasource.id, slot);
          // Said once the plugin's credentials and bindings were read without a problem: before that, nobody knows.
          const known = slot !== '' && declared !== undefined && !snapshot.statusFailed && !snapshot.problems.some((problem) => problem.plugin === plugin);
          return (
            <div key={datasource.id} className={styles.row}>
              <span className={styles.name}>{name}</span>
              {known ? <Text tone="muted">{held === undefined ? 'No credential' : `Credential: ${held.label}`}</Text> : null}
              {known && held === undefined && had.has(datasource.id) ? <Text tone="muted">Bind the credential again.</Text> : null}
              {slot === '' ? null : <Button variant="ghost" size="compact" disabledReason={working} onClick={() => {
                bind(datasource);
              }}>{`Credential for ${name}`}</Button>}
              <Button variant="ghost" size="compact" disabledReason={working} onClick={() => {
                setEditing(datasource);
              }}>{`Edit ${name}`}</Button>
              <Button variant="ghost" size="compact" tone="danger" disabledReason={working} onClick={() => {
                remove(datasource);
              }}>{`Delete ${name}`}</Button>
            </div>
          );
        })}
      </SectionCard>
      {editing === undefined ? null : (
        <Editor
          client={client} target={target} form={form} saved={editing} busy={busy} run={run} listed={list?.datasources ?? []} saving={saving} reread={reread} slotTitle={slotTitle}
          hasCredential={(id, slot) => slot !== '' && heldBy(id, slot) !== undefined} onClose={closeEditor}
        />
      )}
      {binding === undefined ? null : <BindSheet mode={binding.mode} rows={snapshot.rows} connectionsOf={snapshot.connectionsOf} store={credentials} onClose={closeBinding} note={note} builtIn={fixed} />}
    </section>
  );
}

const keyOf = (target: Target): string => `${target.plugin}\n${target.connection}`;

function DataSourcesView({ deps, connections, tabs }: { readonly deps: DataSourcesPageDeps; readonly connections: HostPageProps['connections']; readonly tabs: TabsStore }) {
  const [client] = useState(() => oneAtATime(deps.client));
  const [lists, setLists] = useState<ReadonlyMap<string, readonly Datasource[]>>(() => new Map());
  const onListed = useCallback((target: Target, datasources: readonly Datasource[] | undefined): void => {
    setLists((before) => {
      const next = new Map(before);
      if (datasources === undefined) {
        next.delete(keyOf(target));
      } else {
        next.set(keyOf(target), datasources);
      }

      return next;
    });
  }, []);
  const listOf = (target: Target): readonly Datasource[] | undefined => lists.get(keyOf(target));
  const source = connections?.store ?? NO_CONNECTIONS;
  const { connections: listed } = useSyncExternalStore(source.subscribe, source.getSnapshot);
  const notices = useMaybeNotices();
  const [credentials] = useState(() => createCredentialsStore({
    client: deps.credentials,
    connections: source,
    announce: (outcome) => {
      notices?.store.notify({ severity: outcome.severity, title: outcome.title, detail: outcome.line, initiator: 'user' });
    },
  }));
  const [providers, setProviders] = useState<readonly Provider[] | 'failed' | undefined>(undefined);
  const [turn, setTurn] = useState(0);
  const [hidden, setHidden] = useState(NOTHING);
  const [idle, setIdle] = useState<readonly string[]>([]);
  useEffect(() => {
    let live = true;
    // What does not run only words the empty page: a list that cannot be read leaves the plain words.
    const asked = deps.client.notRunning().catch((error: unknown) => {
      console.warn('[data-sources] the plugins that do not run could not be read', error);
      return [];
    });
    Promise.all([deps.client.providers(), asked]).then(
      ([answer, names]) => {
        if (live) {
          setIdle(names.map(nameOf));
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
  }, [deps.client, turn]);

  const shown: Shown[] = providers === undefined || providers === 'failed' ? [] : providers.flatMap((provider): Shown[] => {
    const of = (connection: string, name: string, fixed: boolean, connected: boolean): Shown => ({ target: { plugin: provider.pluginId, connection }, title: `${nameOf(provider.name)} \u00b7 ${nameOf(name)}`, connectionName: nameOf(name), fixed, connected });
    return provider.connections.length > 0
      ? provider.connections.map((fixed) => of(fixed.connection, fixed.name, true, false))
      : listed.filter((connection) => connection.plugin === provider.pluginId).map((connection) => of(connection.key, connection.name, false, connection.state === 'connected'));
  });

  // One function for each card, stable while the cards are the same ones.
  const [reporters] = useState(() => new Map<string, (hidden: boolean) => void>());
  const reporterOf = (key: string): (hidden: boolean) => void => {
    let report = reporters.get(key);
    if (report === undefined) {
      report = (is) => {
        setHidden((before) => {
          if (before.has(key) === is) {
            return before;
          }

          const next = new Set(before);
          if (is) {
            next.add(key);
          } else {
            next.delete(key);
          }

          return next;
        });
      };

      reporters.set(key, report);
    }

    return report;
  };

  const { openCredentials } = deps;
  const refresh = (): void => {
    setTurn((before) => before + 1);
    void credentials.refresh();
  };

  // Off, failed or still starting: the words hold of each.
  const one = idle.length === 1;
  const none = idle.length === 0
    ? <EmptyState icon="cable" title="No data sources to set up" hint="No connection of a plugin takes one." />
    : <EmptyState icon="cable" title={`${idle.join(' and ')} ${one ? 'is' : 'are'} not running`} hint={`${one ? 'Its' : 'Their'} data sources can be set up once ${one ? 'it runs' : 'they run'}. See the Plugins page.`} />;
  let body;
  if (providers === undefined) {
    body = <LoadingBody label="Loading data sources" columns={1} />;
  } else if (providers === 'failed') {
    body = <ErrorBody title="Couldn't read data sources" onRetry={() => {
      setProviders(undefined);
      refresh();
    }} />;
  } else if (shown.length === 0 && listed.length === 0) {
    body = none;
  } else {
    body = (
      <Stack gap={12}>
        {shown.map((each) => (
          <ConnectionCard
            key={keyOf(each.target)} client={client} shown={each} credentials={credentials} turn={turn} onHidden={reporterOf(keyOf(each.target))} onListed={onListed}
            openCredentials={openCredentials === undefined ? undefined : () => {
              openCredentials(tabs);
            }}
          />
        ))}
        {shown.every((each) => hidden.has(keyOf(each.target))) && listed.length === 0 ? none : null}
        {listed.length === 0 ? null : <RoutesSection turn={turn} client={client} listOf={listOf} serving={providers} connections={listed} providers={shown} />}
      </Stack>
    );
  }

  return (
    <ViewFrame label="Data sources" header={<PageHeader title="Data sources" tile={{ icon: 'cable' }} commands={{ utility: { id: 'refresh', label: 'Refresh', onSelect: refresh } }} />}>
      {body}
    </ViewFrame>
  );
}

/** The Data sources page over `deps`: the host page the window registers (`registerHostPage`). Its palette command, "Data sources", comes from the registry. */
export function createDataSourcesPage(deps: DataSourcesPageDeps): HostPageDefinition {
  return {
    id: DATA_SOURCES_PAGE,
    title: 'Data sources',
    icon: 'cable',
    layout: 'frame',
    Page: ({ connections, tabs }) => <DataSourcesView deps={deps} connections={connections} tabs={tabs} />,
  };
}
