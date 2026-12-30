import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Chip, Sheet, SheetMarkProvider, type SheetProps } from '@omniviewdev/kit';
import { createContext, use, useCallback, useSyncExternalStore } from 'react';
import { drawnText } from '../../consent/words';
import { shownOf } from '../doubt';
import { Plate, PlateInWords } from '../Plate';
import type { TabContext } from '../core/tabs';
import type { EnvironmentSource } from './contracts';
import styles from './environment.module.css';
import type { Environment } from './types';

/** What the environments of the connections are, for the panel and every question of the window. None: the host keeps nothing of them. */
export const EnvironmentsContext = createContext<EnvironmentSource | undefined>(undefined);

/** Which connection: the plugin whose it is, and its key. */
export type ConnectionKey = { readonly plugin: string; readonly key: string };
export type NamedKey = ConnectionKey & { readonly name: string };

/** The connection of a context, as the environments are asked by. */
export const keyOf = (context: TabContext | undefined): ConnectionKey | undefined =>
  context?.plugin === undefined || context.connection === undefined
    ? undefined
    : { plugin: context.plugin.id, key: context.connection.id };

const nothing = () => () => undefined;

export function useEnvironment(of: ConnectionKey | undefined): Environment | undefined {
  const source = use(EnvironmentsContext);
  const plugin = of?.plugin;
  const key = of?.key;
  const known = source !== undefined && plugin !== undefined && key !== undefined;
  const subscribe = useCallback(
    (listener: () => void) => (known ? source.follow(plugin, key, listener) : nothing()),
    [known, source, plugin, key],
  );
  return useSyncExternalStore(subscribe, () => (known ? source.of(plugin, key) : undefined));
}

/** The environment for a place that only shows the connection: nothing until the first answer. */
export const useShownEnvironment = (of: ConnectionKey | undefined): Environment | undefined =>
  shownOf(useEnvironment(of));

/** The word of the environment of a connection, for beside its name where it is only shown. */
export function ConnectionPlate({ of }: { readonly of: ConnectionKey | undefined }) {
  return <Plate environment={useShownEnvironment(of)} />;
}

/** The same in a question, with why the word may not hold in words. */
export function ConnectionInWords({ of }: { readonly of: ConnectionKey | undefined }) {
  return <PlateInWords environment={useEnvironment(of)} />;
}

/** A sheet of the host that changes something of a connection: it says the environment in its title row. */
export function ConnectionSheet({
  of,
  ...sheet
}: SheetProps & { readonly of: ConnectionKey | undefined }) {
  return (
    <SheetMarkProvider mark={<ConnectionInWords of={of} />}>
      <Sheet {...sheet} />
    </SheetMarkProvider>
  );
}

/** A connection where a question says nothing of it but which one it is: its tile and name, and the word of its environment. */
export function ConnectionLine({ of }: { readonly of: NamedKey }) {
  return (
    <span className={styles.line}>
      <Chip size="small" tone="neutral" cut="middle" identity={connectionIdentity(of)}>
        {drawnText(of.name)}
      </Chip>
      <ConnectionInWords of={of} />
    </span>
  );
}
