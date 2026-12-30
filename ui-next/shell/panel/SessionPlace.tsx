import { Avatar, Icon, tip } from '@omniviewdev/kit';
import { useCallback, useSyncExternalStore } from 'react';
import type { Session } from '../core/panel';
import type { TabContext } from '../core/tabs';
import { connectionGroup } from '../core/tabs/context';
import { normaliseIdentity } from '../core/tabs/subject';
import { Plate } from '../Plate';
import { useTabs } from '../tabs/context';
import type { Environment } from '../organization/types';
import { useOptionalPanel } from './context';
import { pageContextOf } from './hooks';
import styles from './SessionPlace.module.css';

const nothing = () => () => undefined;

/** The connection of the page beside a session, where it is another than the session's: a person who reads the page may take the session for one of it. Nothing for a page of no connection and a session of none. */
export function useOtherPage(context: TabContext | undefined): string | undefined {
  const tabs = useTabs();
  return useSyncExternalStore(tabs.subscribe, () => {
    const page = pageContextOf(tabs);
    const here = page === undefined ? undefined : connectionGroup(page);
    const mine = context === undefined ? undefined : connectionGroup(context);
    return here === undefined || mine === undefined || here === mine
      ? undefined
      : page?.connection?.name;
  });
}

export function useEnvironment(context: TabContext | undefined): Environment | undefined {
  const source = useOptionalPanel()?.environments;
  const plugin = context?.plugin?.id;
  const key = context?.connection?.id;
  const known = source !== undefined && plugin !== undefined && key !== undefined;
  const subscribe = useCallback(
    (listener: () => void) => (known ? source.follow(plugin, key, listener) : nothing()),
    [known, source, plugin, key],
  );
  return useSyncExternalStore(subscribe, () => (known ? source.of(plugin, key) : undefined));
}

/**
 * Whose session it is, at the start of its row: the tile and the name of the connection with the word of its environment, and under it what the session is of. Where the page beside it is of another connection, that is said after them, in a place that is
 * always there, so that nothing moves and nothing gives way to it.
 */
export function SessionPlace({
  session,
  other,
  home,
  unsaid = false,
  tile = false,
}: {
  /** There is no room for its name: its picture stands for it. */
  readonly tile?: boolean | undefined;
  /** There is no room for what the page shows: the tip says it. */
  readonly unsaid?: boolean | undefined;
  readonly session: Pick<Session, 'title' | 'scope' | 'context'>;
  /** What `useOtherPage` said, which the row takes its ground from too. */
  readonly other: string | undefined;
  /** Where a session of no connection is, in words: a shell of this computer. */
  readonly home?: string | undefined;
}) {
  const { context, title, scope } = session;
  const environment = useEnvironment(context);
  const connection = context?.connection;
  const identity = connection && normaliseIdentity(connection);
  const name = connection === undefined || connection.name === '' ? home : connection.name;
  const object = scope === '' || scope === name ? title : `${title} · ${scope}`;
  return (
    <div
      className={styles.place}
      data-shell-part="sessionPlace"
      data-page-unsaid={unsaid ? '' : undefined}
      data-place-tile={tile ? '' : undefined}
      {...(tile || (unsaid && other !== undefined)
        ? tip([name ?? title, ...(other === undefined ? [] : [`Page shows ${other}`])].join('\n'))
        : {})}
    >
      {identity !== undefined ? (
        <Avatar identity={identity} size={24} />
      ) : home === undefined ? null : (
        <span className={styles.home}>
          <Icon name="square-terminal" size={16} />
        </span>
      )}
      <span className={styles.words}>
        <span className={styles.name} data-name={name ?? title}>
          <span className={styles.text} data-ov-clip="">
            <b>{name ?? title}</b>
          </span>
          <Plate environment={environment} />
        </span>
        {name === undefined ? null : (
          <span className={styles.object} data-ov-clip="">
            {object}
          </span>
        )}
      </span>
      <span
        className={styles.other}
        data-shell-part="otherPage"
        {...(other === undefined ? {} : tip(`Page shows ${other}`))}
      >
        {other === undefined ? null : (
          <>
            <Icon name="triangle-alert" size={16} />
            <span className={styles.otherWords}>
              <span>{'Page shows '}</span>
              <span className={styles.text}>{other}</span>
            </span>
          </>
        )}
      </span>
    </div>
  );
}
