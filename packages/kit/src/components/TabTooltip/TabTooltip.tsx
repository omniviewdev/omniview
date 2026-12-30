import type { ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { Avatar } from '../Avatar';
import { BrandMark } from '../BrandMark/BrandMark';
import { Icon, isIconName } from '../Icon';
import { KeyValue, type KeyValueRow } from '../KeyValue';
import type { KindTileTone } from '../KindTile';
import { Status, type StatusRefinement, type StatusRole } from '../Status';
import { Text } from '../Text';
import styles from './TabTooltip.module.css';

/** The plugin a tab belongs to: what it is called and the icon it is drawn with. */
export type TabTooltipPlugin = {
  /** Drawn beside the icon. Empty: the plugin's line is not drawn. */
  readonly name: string;
  /** A glyph of the registry. A name the registry does not have, and none, draw the generic package glyph. */
  readonly icon?: string | undefined;
  /** The hue the glyph is drawn in. Default: the icon colour. */
  readonly tone?: KindTileTone | undefined;
  /** The id of the brand the plugin is the product of (`BRAND_MARK_IDS`): its mark is drawn in place of the glyph. An id the kit has no mark for is no brand. */
  readonly brand?: string | undefined;
};

/**
 * The connection a tab is read in: the name a person knows it by, and its key in the window's visual store.
 * @deprecated Use `IdentityRef`, which `connectionIdentity` of `@omniviewdev/runtime/ui/v2` makes.
 */
export type TabTooltipConnection = {
  /** Empty: the connection's row is not drawn (the window knows no name for it, and a key is never drawn). */
  readonly name: string;
  /** The key of the connection's visual (`conn:…`): the window's store says what it is drawn as. Absent: the generic server glyph. */
  readonly visual?: string | undefined;
};

const isIdentity = (connection: IdentityRef | TabTooltipConnection): connection is IdentityRef =>
  connection.visual !== undefined;

/** One state of the tab, drawn as its role's glyph and its word, so a state is never colour alone. */
export type TabTooltipStatus = {
  readonly role: StatusRole;
  readonly label: string;
  readonly refinement?: StatusRefinement | undefined;
};

export type TabTooltipProps = {
  /** The tab's own name, drawn first and in the title type. */
  readonly title: string;
  /** What draws before the title: the tab's own glyph, which is the host's to say (a resource's visual, a tool's glyph with a badge). 16 px. */
  readonly glyph?: ReactNode;
  /** What the tab is about, in a line of its own under the head: a session's resource, as a link or as text. */
  readonly subject?: ReactNode;
  readonly plugin?: TabTooltipPlugin | undefined;
  /** The connection the tab is read in. With an empty name its row is not drawn (the window knows no name for it, and a key is never drawn). */
  readonly connection?: IdentityRef | TabTooltipConnection | undefined;
  /** Facts after the connection and before the path, as the list of facts takes them. */
  readonly rows?: readonly KeyValueRow[] | undefined;
  /** Where the tab sits, root first: the page's path, drawn as a breadcrumb in one row. */
  readonly path?: readonly string[] | undefined;
  /** The states of the tab, in one row after the path. */
  readonly status?: readonly TabTooltipStatus[] | undefined;
  /** The name of the row of `status`. Default: Status. */
  readonly statusLabel?: string | undefined;
  /** A sentence under the facts: why a session ended, in its owner's words. */
  readonly note?: string | undefined;
  /** What the card does, under all of it: buttons. */
  readonly children?: ReactNode;
} & DataAttributes;

/** The rows the facts list holds, in their fixed order: the connection, the caller's own, the path, the states. */
function rowsOf({
  connection,
  rows,
  path,
  status,
  statusLabel = 'Status',
}: TabTooltipProps): readonly KeyValueRow[] {
  const all: KeyValueRow[] = [];
  if (connection !== undefined && connection.name !== '') {
    all.push({
      id: 'connection',
      label: 'Connection',
      value: (
        <span className={styles.connection}>
          {isIdentity(connection) ? (
            <Avatar identity={connection} size={16} />
          ) : (
            <Icon name="server" />
          )}
          {connection.name}
        </span>
      ),
    });
  }

  all.push(...(rows ?? []));
  if (path !== undefined && path.length > 0) {
    all.push({
      id: 'path',
      label: 'Path',
      value: (
        <ol className={styles.path}>
          {path.map((crumb, at) => (
            // A path may name one place twice (a list and a page of one name): the crumbs' order is their identity.
            <li key={`${String(at)}:${crumb}`}>{crumb}</li>
          ))}
        </ol>
      ),
    });
  }

  if (status !== undefined && status.length > 0) {
    all.push({
      id: 'status',
      label: statusLabel,
      value: (
        <span className={styles.status}>
          {status.map((state) => (
            <Status
              key={`${state.role}:${state.label}`}
              role={state.role}
              refinement={state.refinement}
            >
              {state.label}
            </Status>
          ))}
        </span>
      ),
    });
  }

  return all;
}

/**
 * The body of the card a tab opens on hover and on keyboard focus: its glyph and name, what it is about, the plugin it belongs to (its icon and name), then a list of facts in the order connection, the caller's own, path
 * (a breadcrumb in one row) and states (each its role's glyph and word), a sentence, and the card's buttons. Give it to the window's `HoverCardHost` as the `content` of a card. It draws what it is given and works nothing out: which
 * plugin, which connection and which path are the host's to say, and a member left out leaves its row out. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Overlays
 * @icon bookmark
 */
export function TabTooltip({
  title,
  glyph,
  subject,
  plugin,
  connection,
  rows,
  path,
  status,
  statusLabel,
  note,
  children,
  ...rest
}: TabTooltipProps) {
  const facts = rowsOf({ title, connection, rows, path, status, statusLabel });
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="tab-tooltip">
      <div className={styles.head} data-ov-part="head">
        {glyph === undefined || glyph === null ? null : (
          <span className={styles.glyph}>{glyph}</span>
        )}
        <Text variant="title">{title}</Text>
      </div>
      {subject === undefined || subject === null ? null : (
        <div className={styles.line}>{subject}</div>
      )}
      {plugin === undefined || plugin.name === '' ? null : (
        <div className={styles.line} data-ov-part="plugin">
          <BrandMark
            brand={plugin.brand}
            icon={plugin.icon !== undefined && isIconName(plugin.icon) ? plugin.icon : 'package'}
            tone={plugin.tone}
            size={20}
          />
          <span className={styles.name}>{plugin.name}</span>
        </div>
      )}
      <KeyValue rows={facts} labelWidth={96} />
      {note === undefined || note === '' ? null : (
        <Text variant="caption" as="p">
          {note}
        </Text>
      )}
      {children === undefined || children === null ? null : (
        <div className={styles.actions}>{children}</div>
      )}
    </div>
  );
}
