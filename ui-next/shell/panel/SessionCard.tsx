import {
  Button,
  KindTile,
  Link,
  LinkProvider,
  Status,
  TabTooltip,
  Text,
  isIconName,
  type LinkHandler,
} from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import type { Route, SessionId } from '../core/panel';
import { SessionGlyph, SubjectGlyph } from '../SubjectGlyph';
import { cardOf, type CardAction } from './card';
import styles from './Card.module.css';
import { usePanel } from './context';
import { PRESS } from './linkPress';
import { usePluginOff, useSession, useToolItem } from './hooks';
import type { PanelCard } from './host';

const FALLBACK_GLYPH = 'box';

/** A plain click: what the card's own button asks of the tab model (smart open). */

/**
 * The resource's name: a real link when it has a route (it opens the resource's page through the tab model, like every link), else text. While its link cannot open (the session's plugin is off, A21) it is
 * text too: a link that does nothing is not drawn as one, and the card's reason and the Open button's say why.
 */
function Resource({
  label,
  route,
  disabled,
}: {
  readonly label: string;
  readonly route: Route | undefined;
  readonly disabled: boolean;
}) {
  const { linkOf } = usePanel();
  const link = useMemo(() => (route === undefined ? undefined : linkOf(route)), [linkOf, route]);
  const handler = useMemo<LinkHandler | undefined>(
    () =>
      link === undefined
        ? undefined
        : {
            hrefOf: () => link.href,
            onOpen: (_target, activation) => {
              link.open(activation);
            },
          },
    [link],
  );
  if (route === undefined || handler === undefined || disabled) {
    return <Text>{label}</Text>;
  }

  return (
    <LinkProvider handler={handler}>
      <Link to={{ page: route.contribution }}>{label}</Link>
    </LinkProvider>
  );
}

/** One button of the card. The button that opens the resource asks the host to open it; the others are the plugin's. */
function Action({
  action,
  route,
}: {
  readonly action: CardAction;
  readonly route: Route | undefined;
}) {
  const { linkOf } = usePanel();
  return (
    <Button
      icon={action.icon !== undefined && isIconName(action.icon) ? action.icon : undefined}
      disabledReason={action.disabledReason}
      onClick={() => {
        if (action.opens && route !== undefined) {
          linkOf(route).open(PRESS);
        } else {
          action.onSelect();
        }
      }}
    >
      {action.label}
    </Button>
  );
}

/**
 * What the card of a session draws: the plugin's description, completed by the host (`cardOf`, ./card.ts), in the kit's `TabTooltip` that the tabs of the strip open too. Where the session belongs (`Session.context`, the host's registration) is
 * the card's own rows: the plugin it is of, with its icon, and the connection by its name, before the plugin's facts; a fact of the plugin's under the label of a row the host holds is that row's, so the connection is never said twice.
 * A description that throws is the host's own card.
 */
export function SessionCard({ id }: { readonly id: SessionId }) {
  const { cardOf: describe } = usePanel();
  const session = useSession(id);
  const tool = useToolItem(session?.tool ?? '');
  const off = usePluginOff(id);
  // When the card opened: a card is made when it opens (the hover card keys it), so the age it words is as of that moment.
  const [now] = useState(() => Date.now());
  if (session === undefined || tool === undefined) {
    return null;
  }

  let given: PanelCard | undefined;
  try {
    given = describe(session);
  } catch (error) {
    // A plugin's description that throws is the plugin's defect: the card falls back to the host's own, and the failure is in the console, not on the page (the plugin's words never reach it).
    console.warn('[panel] a session card failed to describe itself', error);
  }

  const card = cardOf(session, tool, given, now, off);
  const { plugin, connection } = session.context ?? {};
  const named = connection !== undefined && connection.name !== '';
  const facts = [
    ...card.facts
      .filter(([label]) => !(named && label.trim().toLowerCase() === 'connection'))
      .map(([label, value]) => ({ label, value })),
    {
      label: 'State',
      value: (
        <>
          <Status role={card.state.role}>{card.state.label}</Status>
          {card.state.since === '' ? null : (
            <span className={styles.since}>{` · since ${card.state.since}`}</span>
          )}
        </>
      ),
    },
  ];
  // The resource's own glyph: the one its card names, else the tool's. A session that is about a resource draws the resource as the store knows it; the glyph is what draws until it does.
  const resourceIcon =
    card.resource?.icon !== undefined && isIconName(card.resource.icon)
      ? card.resource.icon
      : isIconName(tool.icon)
        ? tool.icon
        : FALLBACK_GLYPH;
  return (
    <TabTooltip
      data-shell-part="sessionCard"
      title={card.kind}
      glyph={
        <SessionGlyph
          icon={isIconName(card.icon) ? card.icon : FALLBACK_GLYPH}
          subject={session.subject}
        />
      }
      subject={
        card.resource === undefined ? undefined : (
          <>
            {session.subject === undefined ? (
              <KindTile icon={resourceIcon} />
            ) : (
              <SubjectGlyph icon={resourceIcon} subject={session.subject} size={20} />
            )}
            <span className={styles.resourceName}>
              <Resource
                label={card.resource.label}
                route={card.resource.route}
                disabled={card.resource.disabledReason !== undefined}
              />
            </span>
          </>
        )
      }
      plugin={
        plugin === undefined
          ? undefined
          : {
              name: plugin.name,
              icon: plugin.icon?.glyph,
              tone: plugin.icon?.tone,
              brand: plugin.icon?.brand,
            }
      }
      connection={
        connection?.visual === undefined
          ? undefined
          : { name: connection.name, visual: connection.visual }
      }
      rows={facts}
      note={card.state.reason}
    >
      {card.actions.length === 0
        ? null
        : card.actions.map((action) => (
            <Action key={action.label} action={action} route={card.resource?.route} />
          ))}
    </TabTooltip>
  );
}
