import { Button, ConfirmDialog, Field, Notice, SectionCard, Select, Stack, Text } from '@omniviewdev/kit';
import { useCallback, useEffect, useRef, useState } from 'react';
import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../../plugins/host/connections';
import { BOUNDS, plain } from '../credentials-page/core/text';
import styles from './DataSourcesPage.module.css';
import type { Binding, CatalogSignal, Claim, Datasource, DatasourcesClient, Preference, Provider, Target } from './types';
import { sentenceOf } from './words';

// The saved routes of a connection: the providers' connections that are bound to it, so that they can answer for its resources, and which source serves a signal that more than one can. A binding tells the other plugin of the connection's resources, so the host asks a
// person before it adds one; it is added from a press and from nowhere else. Removing one takes reach away at once, and with it values that cannot be entered here again, so the page asks. Nothing is shown as bound or chosen until the list says so, and a route that
// is bound is not offered again: binding it anew would save it without its values.

/** A connection of a provider, by what a person reads. */
export type NamedTarget = { readonly target: Target; readonly title: string };

const AUTOMATIC = 'automatic';
const EVERY = 'every';
const EVERY_WORDS = 'Every data source, also ones added later';
const NO_SIGNALS = 'This connection\'s plugin serves no signals, so nothing can be bound to it.';
const REMOVAL = 'It stops at once and ends open watches that read through it. Values saved with it are discarded and cannot be entered again here.';
const keyOf = (plugin: string, connection: string, datasource = ''): string => JSON.stringify([plugin, connection, datasource]);
const nameOf = (text: string): string => plain(text, BOUNDS.label);

type Names = ReadonlyMap<string, ReadonlyMap<string, string>>;
type Held = { readonly bindings: readonly Binding[]; readonly preferences: readonly Preference[]; readonly signals: readonly CatalogSignal[]; readonly unread: string | undefined };
/** The data sources of the chosen source (null: it has none to name), or why they were not read. `of` is the source and the try they were asked for. */
type Listed = { readonly of: string; readonly datasources?: readonly Datasource[] | null; readonly unread?: string };
/** The data sources the connection's card holds. */
type ListOf = (target: Target) => readonly Datasource[] | undefined;

type RoutesProps = {
  readonly client: DatasourcesClient;
  readonly about: Target;
  /** The connections of providers that can be bound. */
  readonly providers: readonly NamedTarget[];
  readonly serving: readonly Provider[];
  readonly titleOf: (plugin: string, connection: string) => string;
  readonly listOf: ListOf;
  /** Moves when the person asks for everything again. */
  readonly turn: number;
};

const claimsOf = (signal: CatalogSignal): readonly Claim[] => [signal, ...signal.alternatives];
const claimKey = ({ provider, source }: Claim): string => keyOf(provider.pluginId, provider.connectionId, source.datasourceUid);

function Routes({ client, about, providers, serving, titleOf, listOf, turn }: RoutesProps) {
  const [held, setHeld] = useState<Held | undefined>(undefined);
  const [failed, setFailed] = useState<string | undefined>(undefined);
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [chosen, setChosen] = useState('');
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [listed, setListed] = useState<Listed | undefined>(undefined);
  const [names, setNames] = useState<Names>(() => new Map());
  const [attempt, setAttempt] = useState(0);
  const [removing, setRemoving] = useState<{ readonly binding: Binding; readonly title: string } | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  // Moves each time the calls that were asked for are done, however they were batched with what they changed.
  const [settled, setSettled] = useState(0);
  const pending = useRef(0);
  const chain = useRef(Promise.resolve());
  const own = useRef<HTMLDivElement>(null);
  // What had the focus when a change was asked for.
  const refocus = useRef<Element | null>(null);
  const { plugin, connection } = about;

  // One after the other, and none is dropped: a Refresh that comes while a change runs is read after it.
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
          setSettled((before) => before + 1);
        }
      });
  }, []);

  const relist = useCallback(async (): Promise<void> => {
    const of = { plugin, connection };
    try {
      const bindings = await client.bindings(of);
      const preferences = await client.preferences(of);
      // What is bound and chosen is shown whether or not the catalogue answers.
      let unread: string | undefined;
      const signals = await client.signals(of).catch((error: unknown) => {
        unread = sentenceOf(error);
        return [];
      });
      setHeld({ bindings, preferences, signals, unread });
      setFailed(undefined);
    } catch (error) {
      setHeld(undefined);
      setFailed(sentenceOf(error));
    }
  }, [client, plugin, connection]);

  useEffect(() => {
    queue(relist);
  }, [queue, relist, turn]);

  // The names fill in after what they name is shown; a data source whose name is not known is said by its id.
  useEffect(() => {
    if (held === undefined) {
      return undefined;
    }

    let live = true;
    const read = async (key: string, of: Target): Promise<void> => {
      const answer = await client.list(of).catch(() => undefined);
      if (live && answer !== undefined) {
        setNames((before) => new Map(before).set(key, new Map(answer.datasources.map((each) => [each.id, each.name]))));
      }
    };

    const named = [
      ...held.bindings.map((binding) => ({ plugin: binding.provider.pluginId, connection: binding.provider.connection })),
      ...held.preferences.map((preference) => ({ plugin: preference.source.pluginId, connection: preference.source.connection })),
      ...held.signals.flatMap((signal) => claimsOf(signal).flatMap((claim) => (claim.source.datasourceUid === '' ? [] : [{ plugin: claim.provider.pluginId, connection: claim.provider.connectionId }]))),
    ];
    for (const [key, target] of new Map(named.map((each) => [keyOf(each.plugin, each.connection), each]))) {
      if (listOf(target) === undefined) {
        void read(key, target);
      }
    }

    return () => {
      live = false;
    };
    // Asked once for what was read, not again as the cards read theirs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, held]);

  const provider = providers.find((candidate) => keyOf(candidate.target.plugin, candidate.target.connection) === chosen);
  const target = provider?.target;
  const targetPlugin = target?.plugin;
  const targetConnection = target?.connection;
  const carded = target === undefined ? undefined : listOf(target);
  const uncarded = carded === undefined;
  const asked = `${chosen}\n${String(attempt)}\n${String(turn)}`;
  useEffect(() => {
    if (targetPlugin === undefined || targetConnection === undefined || !uncarded) {
      return undefined;
    }

    // An answer for a source that is no longer chosen is dropped.
    let live = true;
    client.list({ plugin: targetPlugin, connection: targetConnection }).then(
      (answer) => {
        if (live) {
          setListed({ of: asked, datasources: answer.datasources });
        }
      },
      (error: unknown) => {
        if (live) {
          // A source with no data source settings has none to name: it is bound as a whole.
          setListed(parseAppError(error).code === 'UNSUPPORTED' ? { of: asked, datasources: null } : { of: asked, unread: sentenceOf(error) });
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, targetPlugin, targetConnection, uncarded, asked]);

  useEffect(() => {
    const from = refocus.current;
    if (from !== null) {
      refocus.current = null;
      // Where what was pressed is gone, the first choice of the section has the focus.
      const to = from instanceof HTMLElement && from.isConnected && own.current?.contains(from) === true ? from : own.current?.querySelector('select');
      to?.focus();
    }
  }, [settled]);

  /** Makes a change, and then shows what the lists say of it, whatever the host answered. */
  const change = (call: () => Promise<void>): void => {
    refocus.current = document.activeElement;
    queue(async () => {
      setRefused(undefined);
      let why: string | undefined;
      try {
        await call();
      } catch (error) {
        why = sentenceOf(error);
      }

      await relist();
      setRefused(why);
    });
  };

  const current = carded !== undefined ? { datasources: carded, unread: undefined } : listed?.of === asked ? listed : undefined;
  const boundRoutes = new Set(held?.bindings.map((binding) => keyOf(binding.provider.pluginId, binding.provider.connection, binding.datasource)));
  const options = target === undefined || current?.datasources === undefined
    ? []
    : [{ id: '', name: EVERY_WORDS }, ...(current.datasources ?? []).map((each) => ({ id: each.id, name: nameOf(each.name) }))]
      .filter((each) => !boundRoutes.has(keyOf(target.plugin, target.connection, each.id)))
      .map((each) => ({ value: each.id === '' ? EVERY : each.id, label: each.name }));
  // Where there is a list to choose from, nothing is chosen for the person; a choice that is gone from it is forgotten.
  const whole = current?.datasources === null;
  const datasource = options.find((option) => option.value === (whole ? EVERY : picked))?.value;
  if (picked !== undefined && options.length > 0 && !options.some((option) => option.value === picked)) {
    setPicked(undefined);
  }

  const bind = (): void => {
    if (target !== undefined && datasource !== undefined) {
      change(async () => client.addBinding(about, target, datasource === EVERY ? '' : datasource));
    }
  };

  const sourceWords = (of: string, at: string, uid: string): string => {
    const title = titleOf(of, at);
    const name = listOf({ plugin: of, connection: at })?.find((each) => each.id === uid)?.name ?? names.get(keyOf(of, at))?.get(uid);
    return uid === '' ? title : `${title}, ${nameOf(name ?? uid)}`;
  };

  const told = target === undefined ? 'the other plugin' : nameOf(serving.find((each) => each.pluginId === target.plugin)?.name ?? target.plugin);
  let blocked: string | undefined;
  if (busy) {
    blocked = 'Working';
  } else if (held === undefined) {
    blocked = 'The bindings are not read.';
  } else if (target === undefined) {
    blocked = 'Choose a source.';
  } else if (current === undefined) {
    blocked = 'Reading the data sources.';
  } else if (current.unread !== undefined) {
    blocked = 'The data sources were not read.';
  } else if (datasource === undefined) {
    blocked = options.length === 0 ? 'Everything of this source is bound.' : 'Choose a data source.';
  }

  // Every signal that has a choice to make, and every saved choice, whatever the catalogue answers.
  const choices = held === undefined ? [] : [...new Set([...held.signals.map((signal) => signal.id), ...held.preferences.map((preference) => preference.signal)])].flatMap((id) => {
    const signal = held.signals.find((each) => each.id === id);
    const claims = new Map((signal === undefined ? [] : claimsOf(signal)).map((claim) => [claimKey(claim), claim]));
    const preference = held.preferences.find((each) => each.signal === id);
    return claims.size < 2 && preference === undefined ? [] : [{ id, label: nameOf(signal?.display ?? '') || nameOf(id), claims, preference }];
  });

  return (
    <div ref={own}>
      <Stack gap={12}>
        <Text tone="muted">You need this only when another plugin should answer for this connection.</Text>
        {held === undefined && failed === undefined ? <Text tone="muted">Reading…</Text> : null}
        {failed === undefined ? null : <Notice tone="error" live="alert">{failed}</Notice>}
        {held?.bindings.length === 0 ? <Text tone="muted">Nothing is bound to this connection.</Text> : null}
        {held?.bindings.map((binding) => {
          const title = sourceWords(binding.provider.pluginId, binding.provider.connection, binding.datasource);
          return (
            <div key={keyOf(binding.provider.pluginId, binding.provider.connection, binding.datasource)} className={styles.route}>
              <span className={styles.name}>{[title, ...binding.values.map((value) => `${nameOf(value.name)}=${nameOf(value.value)}`)].join(' · ')}</span>
              <Button variant="ghost" size="compact" tone="danger" disabledReason={busy ? 'Working' : undefined} onClick={() => {
                setRemoving({ binding, title });
              }}>{`Remove ${title}`}</Button>
            </div>
          );
        })}
        <fieldset className={styles.fields} disabled={busy}>
          <Field label="Bind to">
            <Select
              value={chosen}
              onValueChange={(next) => {
                setChosen(next);
                setPicked(undefined);
              }}
              options={providers.filter(({ target: each }) => each.plugin !== plugin || each.connection !== connection).map(({ target: each, title }) => ({ value: keyOf(each.plugin, each.connection), label: title }))}
              placeholder="Choose a source"
            />
          </Field>
          {whole || options.length === 0 ? null : (
            <Field label="Data source">
              <Select value={datasource ?? ''} onValueChange={setPicked} options={options} placeholder="Choose a data source" />
            </Field>
          )}
        </fieldset>
        {current?.unread === undefined ? null : (
          <Stack gap={8}>
            <Notice tone="error" live="alert">{current.unread}</Notice>
            <Button onClick={() => {
              setAttempt((before) => before + 1);
            }}>Try again</Button>
          </Stack>
        )}
        <Text tone="muted">{`A binding tells ${told} the names, kinds and scopes of this connection's resources.`}</Text>
        <Button disabledReason={blocked} onClick={bind}>Bind</Button>
        {refused === undefined ? null : <Notice tone="error" live="alert">{refused}</Notice>}
        {held?.unread === undefined ? null : <Notice tone="error" live="alert">{held.unread}</Notice>}
        {choices.length === 0 ? null : (
          <>
            <h3 className={styles.heading}>Read signals from</h3>
            <Text tone="muted">Automatic lets Omniview choose. A choice applies from the next read.</Text>
            <fieldset className={styles.fields} disabled={busy}>
              {choices.map(({ id, label, claims, preference }) => {
                const saved = preference === undefined ? undefined : keyOf(preference.source.pluginId, preference.source.connection, preference.datasource);
                return (
                  <Field key={id} label={label}>
                    <Select
                      value={saved ?? AUTOMATIC}
                      onValueChange={(next) => {
                        const claim = claims.get(next);
                        if (next === AUTOMATIC) {
                          change(async () => client.setPreference(about, id, null, ''));
                        } else if (claim !== undefined) {
                          change(async () => client.setPreference(about, id, { plugin: claim.provider.pluginId, connection: claim.provider.connectionId }, claim.source.datasourceUid));
                        }
                      }}
                      options={[
                        { value: AUTOMATIC, label: 'Automatic' },
                        ...[...claims].map(([value, claim]) => ({ value, label: sourceWords(claim.provider.pluginId, claim.provider.connectionId, claim.source.datasourceUid) })),
                        // A saved source that claims nothing now is still the one that is saved.
                        ...(preference === undefined || saved === undefined || claims.has(saved) ? [] : [{ value: saved, label: sourceWords(preference.source.pluginId, preference.source.connection, preference.datasource) }]),
                      ]}
                    />
                  </Field>
                );
              })}
            </fieldset>
          </>
        )}
      </Stack>
      {removing === undefined ? null : (
        <ConfirmDialog
          title="Remove this binding?"
          icon="unplug"
          tier="plain"
          message={`${removing.title}. ${REMOVAL}`}
          confirmLabel="Remove"
          tone="danger"
          onCancel={() => {
            setRemoving(undefined);
          }}
          onConfirm={() => {
            const { provider: from, datasource: at } = removing.binding;
            setRemoving(undefined);
            change(async () => client.removeBinding(about, { plugin: from.pluginId, connection: from.connection }, at));
          }}
        />
      )}
    </div>
  );
}

type SectionProps = {
  readonly client: DatasourcesClient;
  readonly serving: readonly Provider[];
  readonly connections: readonly HostConnection[];
  readonly providers: readonly NamedTarget[];
  readonly listOf: ListOf;
  readonly turn: number;
};

/** The routes of the connection a person chooses among those of the window. */
export function RoutesSection({ client, serving, connections, providers, listOf, turn }: SectionProps) {
  const [chosen, setChosen] = useState('');
  const about = connections.find((candidate) => keyOf(candidate.plugin, candidate.key) === chosen);
  const titleOf = (plugin: string, connection: string): string => {
    const provided = providers.find(({ target }) => target.plugin === plugin && target.connection === connection);
    return provided?.title ?? nameOf(connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection)?.name ?? plugin);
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
              options={connections.map((candidate) => ({ value: keyOf(candidate.plugin, candidate.key), label: `${nameOf(candidate.name)} \u00b7 ${nameOf(serving.find((provider) => provider.pluginId === candidate.plugin)?.name ?? candidate.plugin)}` }))}
              placeholder="Choose a connection"
            />
          </Field>
          {about !== undefined && !serves ? <Text tone="muted">{NO_SIGNALS}</Text> : null}
          {about !== undefined && serves ? <Routes key={chosen} client={client} about={{ plugin: about.plugin, connection: about.key }} providers={providers} serving={serving} titleOf={titleOf} listOf={listOf} turn={turn} /> : null}
        </Stack>
      </SectionCard>
    </section>
  );
}
