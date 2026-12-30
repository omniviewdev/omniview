import {
  Avatar,
  Button,
  Icon,
  KindTile,
  ListRows,
  menuTrigger,
  MiddleEllipsis,
  Text,
  useMenu,
  type ListRow,
} from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState } from 'react';
import { groupBy, tileOf } from './items';
import styles from './ResourceVisualsPage.module.css';
import type { VisualMatch, VisualPreview } from './rules';

// What the entry matches in the live store, and how each match would look with the draft. A match opens in a tab, as every link to a resource does.

const RESOURCE = 'res:';

/** A match with the place it is in, read from its key. */
type Placed = {
  readonly match: VisualMatch;
  readonly address: ReturnType<typeof addressOfKey>;
  readonly connection: string;
  readonly scope: string;
};

const place = (match: VisualMatch): Placed => {
  const address = match.key.startsWith(RESOURCE)
    ? addressOfKey(match.key.slice(RESOURCE.length))
    : undefined;
  return {
    match,
    address,
    connection:
      match.plugin === undefined || match.connection === undefined
        ? ''
        : `${match.plugin}\n${match.connection}`,
    scope: address?.scope.map(({ value }) => value).join(' / ') ?? '',
  };
};

const sameLook = (a: VisualMatch['now'], b: VisualMatch['now']): boolean =>
  a?.icon === b?.icon && a?.src === b?.src && a?.tone === b?.tone && a?.letters === b?.letters;

/** A match as it is drawn everywhere: a connection by its tile. */
function Look({
  match: { key, name, plugin, connection },
  look,
}: {
  readonly match: VisualMatch;
  readonly look: VisualMatch['now'];
}) {
  const identity =
    plugin === undefined || connection === undefined
      ? undefined
      : connectionIdentity({ plugin, key: connection, name });
  return identity?.visual === key ? (
    <Avatar identity={identity} size={20} preview={tileOf(look)} />
  ) : (
    <KindTile icon="box" size={24} visual={tileOf(look)} />
  );
}

function rowOf({ match, address }: Placed, drafted: boolean): ListRow {
  const { now, next, plugin, connection } = match;
  const changes = drafted && !sameLook(now, next);
  return {
    id: match.key,
    title: <MiddleEllipsis>{match.name}</MiddleEllipsis>,
    icon: (
      <span className={styles.looks}>
        <Look match={match} look={now} />
        {changes ? (
          <>
            <Icon name="arrow-right" size={12} />
            <Look match={match} look={next} />
          </>
        ) : null}
      </span>
    ),
    meta: match.kind,
    to:
      address === undefined || plugin === undefined || connection === undefined
        ? undefined
        : { resource: { plugin, connection, reference: { address } } },
  };
}

const ALL = '';

export function Matches({
  answer,
  drafted,
  nameOf,
}: {
  /** The engine's answer, its words where it could not say, or undefined while it is asked. */
  readonly answer: VisualPreview | string | undefined;
  readonly drafted: boolean;
  /** What a person calls a connection. */
  readonly nameOf: (plugin: string, connection: string) => string;
}) {
  const [only, setOnly] = useState(ALL);
  const found = typeof answer === 'object' ? answer : undefined;
  const placed = useMemo(() => (found?.items ?? []).map(place), [found]);
  const called = (id: string): string => {
    const [plugin = '', connection = ''] = id.split('\n');
    return nameOf(plugin, connection);
  };
  const connections = [...new Set(placed.map((each) => each.connection))].filter((id) => id !== '');
  const chosen = connections.includes(only) ? only : ALL;
  const menu = useMenu([
    {
      kind: 'radio',
      id: 'connection',
      value: chosen,
      options: [
        { id: ALL, label: 'All connections' },
        ...connections.map((id) => ({ id, label: called(id) })),
      ],
      onChange: setOnly,
    },
  ]);
  const listed = placed.filter((each) => chosen === ALL || each.connection === chosen);
  const groups = [
    ...groupBy(listed, ({ connection, scope }) => `${connection}\n\n${scope}`).values(),
  ].toSorted(
    ([a], [b]) =>
      called(a.connection).localeCompare(called(b.connection)) || a.scope.localeCompare(b.scope),
  );
  const count =
    found === undefined
      ? undefined
      : !found.read
        ? '\u2014'
        : chosen !== ALL || found.items.length < found.matches
          ? `${String(listed.length)} of ${found.matches.toLocaleString('en-US')}`
          : String(found.matches);
  return (
    <section className={styles.matches} aria-label="Matches">
      <div className={styles.matchesHead}>
        <Text as="h3" variant="title">
          Matches
        </Text>
        <span className={styles.count}>{count}</span>
        <span className={styles.space} />
        {connections.length === 0 ? null : (
          <Button variant="ghost" size="row" chevron aria-haspopup="menu" {...menuTrigger(menu)}>
            {chosen === ALL ? 'All connections' : called(chosen)}
          </Button>
        )}
      </div>
      <div
        className={styles.matchesBody}
        data-ov-scrolls="pane"
        data-ov-scroll-region=""
        role="region"
        aria-label="Matching resources"
        tabIndex={0}
      >
        {typeof answer === 'string' ? <Text tone="muted">{answer}</Text> : null}
        {found?.issues.map((issue) => (
          <Text key={`${String(issue.index)} ${issue.message}`} tone="muted">
            {issue.message}
          </Text>
        ))}
        {found?.matches === 0 && found.read && found.issues.length === 0 ? (
          <Text tone="muted">No matches</Text>
        ) : null}
        {groups.map((group) => {
          const { connection, scope } = group[0];
          const [plugin = '', key = ''] = connection.split('\n');
          const name = connection === '' ? '' : called(connection);
          const where = [name, scope].filter((word) => word !== '');
          return (
            <div key={`${connection}\n\n${scope}`}>
              {where.length === 0 ? null : (
                <div className={styles.where}>
                  {name === '' ? null : (
                    <Avatar identity={connectionIdentity({ plugin, key, name })} size={16} />
                  )}
                  {where.map((word) => (
                    <span key={word} data-ov-clip="">
                      {word}
                    </span>
                  ))}
                </div>
              )}
              <ListRows
                label={where.length === 0 ? 'Matches' : where.join(', ')}
                rows={group
                  .toSorted((a, b) => a.match.name.localeCompare(b.match.name))
                  .map((each) => rowOf(each, drafted))}
              />
            </div>
          );
        })}
      </div>
    </section>
  );
}
