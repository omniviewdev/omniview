import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  Checkbox,
  Disclosure,
  Notice,
  SearchField,
  SectionCard,
  Select,
  Stack,
  Text,
  TextInput,
} from '@omniviewdev/kit';
import { useState } from 'react';
import type { HostConnection } from '../../connections/types';
import { keyOf, nameOf, toldOf, typeOf } from '../model';
import type { Routes, Snapshot } from '../reader';
import { bindingKey, savedName, type PageState } from '../state';
import type { Binding, Claim, Target } from '../types';
import styles from './UsedBy.module.css';
import { sharedWords } from '../words';
import { Question } from '../../Question';

// The connections that can read a source, which of them do, and where each of them reads each signal from. A binding tells the source's plugin of a connection's resources, so the host asks a person before it adds one; removing one takes reach
// away at once, with the values saved with it, so the page asks. Nothing is shown as bound or chosen until the list says so.

/** From this many connections on, one is found by its name. */
const SEARCH_FROM = 12;
const AUTOMATIC = 'automatic';
/** The signals of a connection are read from different sources, each by its own choice. */
const EACH = 'each';
const REMOVAL =
  'It stops at once and ends open watches that read through it. Values saved with it are discarded and cannot be entered again here.';
const claimsOf = (signal: Routes['signals'][number]): readonly Claim[] => [
  signal,
  ...signal.alternatives,
];
const claimKey = (plugin: string, connection: string, datasource: string): string =>
  JSON.stringify([plugin, connection, datasource]);

export type UsedByActions = {
  readonly bind: (
    about: Target,
    values?: ReadonlyArray<{ readonly name: string; readonly value: string }>,
  ) => void;
  /** Keeps a typed name, with what is `saved` now. */
  readonly name: (about: Target, input: string, value: string, saved: string) => void;
  readonly unbind: (about: Target, binding: Binding) => void;
  /** Chooses where signals are read from, one after another; `source` null removes a choice. */
  readonly prefer: (about: Target, chosen: readonly Chosen[]) => void;
};

export type Chosen = {
  readonly signal: string;
  readonly source: Target | null;
  readonly datasource: string;
};

type Props = {
  readonly snapshot: Snapshot;
  /** The connection the source is kept on, and the source's id: empty for a plugin that takes no datasource, which is read as a whole. */
  readonly provider: Target;
  readonly datasource: string;
  readonly connections: readonly HostConnection[];
  readonly busy: boolean;
  readonly refused?: string | undefined;
  /** What is typed and not saved, kept by the window. */
  readonly names: PageState['names'];
  readonly actions: UsedByActions;
};

/** The names of a source as a person reads them: a saved one's, else its plugin's. */
export function sourceWords(
  snapshot: Snapshot,
  plugin: string,
  connection: string,
  datasource: string,
): string {
  const kept = snapshot.kept.get(keyOf({ plugin, connection }));
  const named = kept?.sources.find((each) => each.datasource.id === datasource)?.datasource.name;
  const provider = nameOf(
    snapshot.providers.find((each) => each.pluginId === plugin)?.name ?? plugin,
  );
  return datasource === '' ? provider : nameOf(named ?? datasource);
}

/** The connections that can read what a provider keeps: every connection of a plugin that serves signals, but the provider's own. */
export const readersOf = (
  snapshot: Snapshot,
  connections: readonly HostConnection[],
  provider: Target,
): readonly HostConnection[] =>
  connections.filter(
    (each) =>
      each.plugin !== provider.plugin &&
      snapshot.providers.some((serving) => serving.pluginId === each.plugin),
  );

export const bindingOf = (
  routes: Routes | undefined,
  provider: Target,
  datasource: string,
): Binding | undefined =>
  routes?.bindings.find(
    (each) =>
      each.provider.pluginId === provider.plugin &&
      each.provider.connection === provider.connection &&
      (each.datasource === datasource || each.datasource === ''),
  );

type Choice = {
  readonly signal: Routes['signals'][number];
  readonly claims: ReadonlyMap<string, Claim>;
  readonly preference: Routes['preferences'][number] | undefined;
};

const savedKey = (preference: Choice['preference']): string | undefined =>
  preference === undefined
    ? undefined
    : claimKey(preference.source.pluginId, preference.source.connection, preference.datasource);

/** Where one connection reads from: one choice for every signal that has one, and each signal's own behind "More". */
function ReadsFrom({
  snapshot,
  name,
  choices,
  onChoose,
}: {
  readonly snapshot: Snapshot;
  readonly name: string;
  readonly choices: readonly Choice[];
  readonly onChoose: (chosen: readonly Chosen[]) => void;
}) {
  if (choices.length === 0) {
    return null;
  }

  // Every source that can be chosen for some signal, and every one that is saved, though it claims nothing now.
  const sources = new Map(
    choices.flatMap(({ claims, preference }) => {
      const saved = savedKey(preference);
      const offered = [...claims].map(
        ([key, claim]) =>
          [
            key,
            sourceWords(
              snapshot,
              claim.provider.pluginId,
              claim.provider.connectionId,
              claim.source.datasourceUid,
            ),
          ] as const,
      );
      return preference === undefined || saved === undefined || claims.has(saved)
        ? offered
        : [
            ...offered,
            [
              saved,
              sourceWords(
                snapshot,
                preference.source.pluginId,
                preference.source.connection,
                preference.datasource,
              ),
            ] as const,
          ];
    }),
  );
  const options = [...sources].map(([value, label]) => ({ value, label }));
  const values = new Set(choices.map(({ preference }) => savedKey(preference) ?? AUTOMATIC));
  const from = values.size === 1 ? [...values][0] : EACH;
  const chosenFor = ({ signal, claims, preference }: Choice, next: string): readonly Chosen[] => {
    const claim = claims.get(next);
    if (next === savedKey(preference)) {
      return [];
    }

    // A signal that the source cannot give is left to Omniview.
    if (claim === undefined) {
      return preference === undefined ? [] : [{ signal: signal.id, source: null, datasource: '' }];
    }

    return [
      {
        signal: signal.id,
        source: { plugin: claim.provider.pluginId, connection: claim.provider.connectionId },
        datasource: claim.source.datasourceUid,
      },
    ];
  };

  return (
    <>
      <label className={styles.choice}>
        <Text variant="caption" tone="muted">
          Reads from
        </Text>
        <Select
          label={`${name} reads from`}
          value={from}
          onValueChange={(next) => {
            onChoose(choices.flatMap((choice) => chosenFor(choice, next)));
          }}
          options={[
            { value: AUTOMATIC, label: 'Automatic' },
            ...options,
            ...(from === EACH ? [{ value: EACH, label: 'Chosen for each signal' }] : []),
          ]}
        />
      </label>
      <Disclosure title="More" level={4}>
        {choices.map((choice) => {
          const { signal, claims, preference } = choice;
          const saved = savedKey(preference);
          // A signal that another plugin defines says whose it is: its own words could pass for the connection's plugin's.
          const lender =
            signal.by === undefined
              ? ''
              : ` from ${nameOf(snapshot.providers.find((each) => each.pluginId === signal.by)?.name ?? signal.by)}`;
          const words = `${nameOf(signal.display) || nameOf(signal.id)}${lender}`;
          return (
            <label key={signal.id} className={styles.choice}>
              <Text variant="caption" tone="muted">
                {words}
              </Text>
              <Select
                label={`${words} of ${name} from`}
                value={saved ?? AUTOMATIC}
                onValueChange={(next) => {
                  onChoose(chosenFor(choice, next));
                }}
                options={[
                  { value: AUTOMATIC, label: 'Automatic' },
                  ...options.filter((option) => claims.has(option.value) || option.value === saved),
                ]}
              />
            </label>
          );
        })}
      </Disclosure>
    </>
  );
}

export function UsedBy({
  snapshot,
  provider,
  datasource,
  connections,
  busy,
  refused,
  names,
  actions,
}: Props) {
  const [removing, setRemoving] = useState<
    { readonly about: HostConnection; readonly binding: Binding } | undefined
  >(undefined);
  const readers = readersOf(snapshot, connections, provider);
  const source = snapshot.kept
    .get(keyOf(provider))
    ?.sources.find((each) => each.datasource.id === datasource);
  const working = busy ? 'Working' : undefined;
  const reads = (about: HostConnection): boolean =>
    bindingOf(
      snapshot.routes.get(keyOf({ plugin: about.plugin, connection: about.key })),
      provider,
      datasource,
    ) !== undefined;
  const bound = readers.filter(reads);
  const used = bound.length;
  // Those that use the source come first, as it stood when that was first known: a tick moves no row from under the pointer.
  const [first, setFirst] = useState<ReadonlySet<HostConnection['key']> | undefined>(undefined);
  if (
    first === undefined &&
    readers.length > 0 &&
    readers.every((about) =>
      snapshot.routes.has(keyOf({ plugin: about.plugin, connection: about.key })),
    )
  ) {
    setFirst(new Set(bound.map((about) => keyOf({ plugin: about.plugin, connection: about.key }))));
  }

  const [search, setSearch] = useState('');
  const needle = readers.length < SEARCH_FROM ? '' : search.trim().toLocaleLowerCase();
  const rank = (about: HostConnection): number =>
    first?.has(keyOf({ plugin: about.plugin, connection: about.key })) === true ? 0 : 1;
  const shown = readers
    .filter((about) => needle === '' || nameOf(about.name).toLocaleLowerCase().includes(needle))
    .sort((a, b) => rank(a) - rank(b));

  return (
    <SectionCard title="Used by" count={used}>
      <Stack gap={8} pad={12}>
        {refused === undefined ? null : (
          <Notice tone="error" live="alert">
            {refused}
          </Notice>
        )}
        {readers.length === 0 ? (
          <Text tone="muted">No connection can read it.</Text>
        ) : (
          <Text as="p" variant="caption" tone="muted">
            {sharedWords(
              source === undefined
                ? sourceWords(snapshot, provider.plugin, provider.connection, '')
                : toldOf({ keeper: source.keeper, type: typeOf(source.form, source.datasource) }),
              'a ticked connection',
            )}
          </Text>
        )}
        {readers.length < SEARCH_FROM ? null : (
          <SearchField
            label="Search connections"
            value={search}
            count={
              needle === '' ? undefined : `${String(shown.length)} of ${String(readers.length)}`
            }
            onValueChange={setSearch}
          />
        )}
        {needle !== '' && shown.length === 0 ? (
          <Text tone="muted">{`No connection matches \u201c${nameOf(search.trim())}\u201d.`}</Text>
        ) : null}
        {shown.map((about) => {
          const target = { plugin: about.plugin, connection: about.key };
          const routes = snapshot.routes.get(keyOf(target));
          const binding = bindingOf(routes, provider, datasource);
          const name = nameOf(about.name);
          // The claims of this source on the connection's signals, and every signal that has a choice to make or one that is saved.
          const mine =
            routes?.signals.flatMap((signal) =>
              claimsOf(signal).filter(
                (claim) =>
                  claim.provider.pluginId === provider.plugin &&
                  claim.provider.connectionId === provider.connection &&
                  claim.source.datasourceUid === datasource,
              ),
            ) ?? [];
          const inputs =
            binding === undefined ? [] : [...new Set(mine.flatMap((claim) => claim.inputs ?? []))];
          const choices = (routes?.signals ?? []).flatMap((signal) => {
            const claims = new Map(
              claimsOf(signal).map((claim) => [
                claimKey(
                  claim.provider.pluginId,
                  claim.provider.connectionId,
                  claim.source.datasourceUid,
                ),
                claim,
              ]),
            );
            const preference = routes?.preferences.find((each) => each.signal === signal.id);
            return claims.size < 2 && preference === undefined
              ? []
              : [{ signal, claims, preference }];
          });
          const typed = names.get(bindingKey(provider, datasource, target));
          const wanted = inputs.map((input) => ({
            name: input,
            value: typed?.get(input)?.value ?? savedName(binding, input),
          }));
          const changed = wanted.some((each) => each.value !== savedName(binding, each.name));
          return (
            <div key={keyOf(target)} className={styles.row} role="group" aria-label={name}>
              <span className={styles.name}>
                <Checkbox
                  label={name}
                  identity={connectionIdentity({ plugin: about.plugin, key: about.key, name })}
                  checked={binding !== undefined}
                  disabledReason={
                    working ?? (routes === undefined ? 'The bindings are not read.' : undefined)
                  }
                  onCheckedChange={(on) => {
                    if (on) {
                      actions.bind(target);
                    } else if (binding !== undefined) {
                      setRemoving({ about, binding });
                    }
                  }}
                />
                {binding?.datasource === '' && datasource !== '' ? (
                  <Text variant="caption" tone="muted">
                    Every source of this plugin
                  </Text>
                ) : null}
              </span>
              <span className={styles.more}>
                {inputs.map((input) => {
                  const saved = savedName(binding, input);
                  const own = typed?.get(input);
                  return (
                    <label key={input} className={styles.choice}>
                      <Text
                        variant="caption"
                        tone="muted"
                      >{`Name of this ${nameOf(input)} in the source`}</Text>
                      <TextInput
                        label={`Name of this ${nameOf(input)} in the source, for ${name}`}
                        value={own?.value ?? saved}
                        onValueChange={(value) => {
                          actions.name(target, input, value, saved);
                        }}
                        mono
                      />
                      {own === undefined || own.over === saved ? null : (
                        <Text variant="caption" tone="muted">
                          {saved === ''
                            ? 'No name is saved now. Save values saves this one.'
                            : `\u201c${nameOf(saved)}\u201d is saved now. Save values replaces it.`}
                        </Text>
                      )}
                    </label>
                  );
                })}
                {changed ? (
                  <Button
                    size="compact"
                    disabledReason={working}
                    onClick={() => {
                      actions.bind(
                        target,
                        wanted.filter((value) => value.value !== ''),
                      );
                    }}
                  >
                    Save values
                  </Button>
                ) : null}
                <ReadsFrom
                  snapshot={snapshot}
                  name={name}
                  choices={choices}
                  onChoose={(chosen) => {
                    actions.prefer(target, chosen);
                  }}
                />
                {routes?.unread === undefined ? null : (
                  <Text variant="caption" tone="muted">
                    {routes.unread}
                  </Text>
                )}
              </span>
            </div>
          );
        })}
      </Stack>
      {removing === undefined ? null : (
        <Question
          of={removing.about}
          title="Remove this binding?"
          icon="unplug"
          tier="plain"
          message={`${nameOf(removing.about.name)}. ${REMOVAL}`}
          confirmLabel="Remove"
          tone="danger"
          onCancel={() => {
            setRemoving(undefined);
          }}
          onConfirm={() => {
            setRemoving(undefined);
            actions.unbind(
              { plugin: removing.about.plugin, connection: removing.about.key },
              removing.binding,
            );
          }}
        />
      )}
    </SectionCard>
  );
}
