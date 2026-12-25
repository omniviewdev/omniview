import { Button, Checkbox, ConfirmDialog, Notice, SectionCard, Select, Stack, Text, TextInput } from '@omniviewdev/kit';
import { useState } from 'react';
import type { HostConnection } from '../../../plugins/host/connections';
import { keyOf, nameOf } from '../model';
import type { Routes, Snapshot } from '../reader';
import type { Binding, Claim, Target } from '../types';
import styles from './UsedBy.module.css';

// The connections that can read a source, which of them do, and where each of them reads each signal from. A binding tells the source's plugin of a connection's resources, so the host asks a person before it adds one; removing one takes reach
// away at once, with the values saved with it, so the page asks. Nothing is shown as bound or chosen until the list says so.

const AUTOMATIC = 'automatic';
const REMOVAL = 'It stops at once and ends open watches that read through it. Values saved with it are discarded and cannot be entered again here.';
const claimsOf = (signal: Routes['signals'][number]): readonly Claim[] => [signal, ...signal.alternatives];
const claimKey = (plugin: string, connection: string, datasource: string): string => JSON.stringify([plugin, connection, datasource]);

export type UsedByActions = {
  readonly bind: (about: Target, values?: ReadonlyArray<{ readonly name: string; readonly value: string }>) => void;
  readonly unbind: (about: Target, binding: Binding) => void;
  readonly prefer: (about: Target, signal: string, source: Target | null, datasource: string) => void;
};

type Props = {
  readonly snapshot: Snapshot;
  /** The connection the source is kept on, and the source's id: empty for a plugin that takes no datasource, which is read as a whole. */
  readonly provider: Target;
  readonly datasource: string;
  readonly connections: readonly HostConnection[];
  readonly busy: boolean;
  readonly refused?: string | undefined;
  readonly actions: UsedByActions;
};

/** The names of a source as a person reads them: a saved one's, else its plugin's. */
export function sourceWords(snapshot: Snapshot, plugin: string, connection: string, datasource: string): string {
  const kept = snapshot.kept.get(keyOf({ plugin, connection }));
  const named = kept?.sources.find((each) => each.datasource.id === datasource)?.datasource.name;
  const provider = nameOf(snapshot.providers.find((each) => each.pluginId === plugin)?.name ?? plugin);
  return datasource === '' ? provider : nameOf(named ?? datasource);
}

/** The connections that can read what a provider keeps: every connection of a plugin that serves signals, but the provider's own. */
export const readersOf = (snapshot: Snapshot, connections: readonly HostConnection[], provider: Target): readonly HostConnection[] =>
  connections.filter((each) => each.plugin !== provider.plugin && snapshot.providers.some((serving) => serving.pluginId === each.plugin));

export const bindingOf = (routes: Routes | undefined, provider: Target, datasource: string): Binding | undefined =>
  routes?.bindings.find((each) => each.provider.pluginId === provider.plugin && each.provider.connection === provider.connection && (each.datasource === datasource || each.datasource === ''));

export function UsedBy({ snapshot, provider, datasource, connections, busy, refused, actions }: Props) {
  const [removing, setRemoving] = useState<{ readonly about: HostConnection; readonly binding: Binding } | undefined>(undefined);
  const [typed, setTyped] = useState<ReadonlyMap<string, string>>(() => new Map());
  const readers = readersOf(snapshot, connections, provider);
  const working = busy ? 'Working' : undefined;
  const used = readers.filter((about) => bindingOf(snapshot.routes.get(keyOf({ plugin: about.plugin, connection: about.key })), provider, datasource) !== undefined).length;

  return (
    <SectionCard title="Used by" count={used}>
      <Stack gap={8} pad={12}>
        {refused === undefined ? null : <Notice tone="error" live="alert">{refused}</Notice>}
        {readers.length === 0 ? <Text tone="muted">No connection can read it.</Text> : null}
        {readers.map((about) => {
          const target = { plugin: about.plugin, connection: about.key };
          const routes = snapshot.routes.get(keyOf(target));
          const binding = bindingOf(routes, provider, datasource);
          const name = nameOf(about.name);
          // The claims of this source on the connection's signals, and every signal that has a choice to make or one that is saved.
          const mine = routes?.signals.flatMap((signal) => claimsOf(signal).filter((claim) => claim.provider.pluginId === provider.plugin && claim.provider.connectionId === provider.connection && claim.source.datasourceUid === datasource)) ?? [];
          const inputs = binding === undefined ? [] : [...new Set(mine.flatMap((claim) => claim.inputs ?? []))];
          const choices = (routes?.signals ?? []).flatMap((signal) => {
            const claims = new Map(claimsOf(signal).map((claim) => [claimKey(claim.provider.pluginId, claim.provider.connectionId, claim.source.datasourceUid), claim]));
            const preference = routes?.preferences.find((each) => each.signal === signal.id);
            return claims.size < 2 && preference === undefined ? [] : [{ signal, claims, preference }];
          });
          const wanted = inputs.map((input) => ({ name: input, value: typed.get(`${about.key}\n${input}`) ?? binding?.values.find((value) => value.name === input)?.value ?? '' }));
          const changed = wanted.some((value) => value.value !== (binding?.values.find((each) => each.name === value.name)?.value ?? ''));
          return (
            <div key={keyOf(target)} className={styles.row} role="group" aria-label={name}>
              <span className={styles.name}>
                <Checkbox label={name} checked={binding !== undefined} disabledReason={working ?? (routes === undefined ? 'The bindings are not read.' : undefined)} onCheckedChange={(on) => {
                  if (on) {
                    actions.bind(target);
                  } else if (binding !== undefined) {
                    setRemoving({ about, binding });
                  }
                }} />
                {binding?.datasource === '' && datasource !== '' ? <Text variant="caption" tone="muted">Every source of this plugin</Text> : null}
              </span>
              <span className={styles.more}>
                {inputs.map((input) => (
                  <TextInput key={input} label={`${nameOf(input)} in the source, for ${name}`} placeholder={nameOf(input)} value={wanted.find((value) => value.name === input)?.value ?? ''} onValueChange={(value) => {
                    setTyped((before) => new Map(before).set(`${about.key}\n${input}`, value));
                  }} mono />
                ))}
                {changed ? <Button size="compact" disabledReason={working} onClick={() => {
                  actions.bind(target, wanted.filter((value) => value.value !== ''));
                }}>Save values</Button> : null}
                {choices.map(({ signal, claims, preference }) => {
                  const saved = preference === undefined ? undefined : claimKey(preference.source.pluginId, preference.source.connection, preference.datasource);
                  const words = (plugin: string, connection: string, uid: string) => sourceWords(snapshot, plugin, connection, uid);
                  return (
                    <label key={signal.id} className={styles.choice}>
                      <Text variant="caption" tone="muted">{nameOf(signal.display) || nameOf(signal.id)}</Text>
                      <Select
                        label={`${nameOf(signal.display) || nameOf(signal.id)} of ${name} from`}
                        value={saved ?? AUTOMATIC}
                        onValueChange={(next) => {
                          const claim = claims.get(next);
                          if (next === AUTOMATIC) {
                            actions.prefer(target, signal.id, null, '');
                          } else if (claim !== undefined) {
                            actions.prefer(target, signal.id, { plugin: claim.provider.pluginId, connection: claim.provider.connectionId }, claim.source.datasourceUid);
                          }
                        }}
                        options={[
                          { value: AUTOMATIC, label: 'Automatic' },
                          ...[...claims].map(([value, claim]) => ({ value, label: words(claim.provider.pluginId, claim.provider.connectionId, claim.source.datasourceUid) })),
                          // A saved source that claims nothing now is still the one that is saved.
                          ...(preference === undefined || saved === undefined || claims.has(saved) ? [] : [{ value: saved, label: words(preference.source.pluginId, preference.source.connection, preference.datasource) }]),
                        ]}
                      />
                    </label>
                  );
                })}
                {routes?.unread === undefined ? null : <Text variant="caption" tone="muted">{routes.unread}</Text>}
              </span>
            </div>
          );
        })}
      </Stack>
      {removing === undefined ? null : (
        <ConfirmDialog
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
            actions.unbind({ plugin: removing.about.plugin, connection: removing.about.key }, removing.binding);
          }}
        />
      )}
    </SectionCard>
  );
}
