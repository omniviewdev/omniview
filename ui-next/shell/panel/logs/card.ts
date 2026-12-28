import type { LogFeedSource } from '@omniviewdev/kit';
import type { Session } from '../../core/panel';
import { normaliseRoute } from '../../core/tabs';
import type { PanelCard } from '../host';
import type { LogSummary } from './feed';
import type { LogSessionRecord } from './LogStreams';
import { sinceChoice } from './reads';
import { countText } from './sources';
import { stateWords } from './state';
import { LOGS_TOOL } from './tool';

// What the hover card of a Logs session says (ch16 SCD1; the mock's `cardFor`): the kind, the resource it belongs to as a link, the facts between the resource and the state, and the state in the words
// of a log. The host owns it. What the plugin said when it opened the session (its resource) is in the registry's record; what the feed says now (its sources, that the reader paused it) is read
// when the card is made, so a card is as old as the hover that opened it. The shell completes the description (`../card.ts`): `Open <resource>` is its first button, and the reason of a failure is the
// session's own cause, so this brings no buttons and no reason. Pure.

/** How many sources the card names before it says how many more there are. */
const SOURCES_SHOWN = 3;

/** The sources of a feed as the card words them, by the names the log's rows say (the label the feed gave, else the id): the one, or the first few and how many more. Nothing when the feed lists none. */
function sourcesFact(
  sources: readonly LogFeedSource[] | undefined,
): readonly [label: string, text: string] | undefined {
  if (sources === undefined || sources.length === 0) {
    return undefined;
  }

  const names = sources
    .slice(0, SOURCES_SHOWN)
    .map((source) =>
      source.label === undefined || source.label === '' ? source.id : source.label,
    );
  const more = sources.length - names.length;
  return [
    sources.length === 1 ? 'Source' : 'Sources',
    `${names.join(', ')}${more > 0 ? ` and ${String(more)} more` : ''}`,
  ];
}

/**
 * What a feed that streams a set of sources says of it: how many stream out of the ones the selection takes, as the summary button counts them (out of the catalog when the feed does not say how many are selected; how many stream
 * when it knows neither), and how many failed, after a middle dot (LOGS-MS 4.4: "20 of 340 streaming · 2 failed"). Nothing for a feed that counts one source or none: it is named.
 */
export function summaryFact(
  summary: LogSummary | undefined,
): readonly [label: string, text: string] | undefined {
  const matching = summary?.selected ?? summary?.total;
  if (summary === undefined || (matching === undefined ? summary.streaming <= 1 : matching <= 1)) {
    return undefined;
  }

  const streaming =
    matching === undefined
      ? `${countText(summary.streaming)} streaming`
      : `${countText(summary.streaming)} of ${countText(matching)} streaming`;
  const failed = summary.failed ?? 0;
  return ['Sources', failed > 0 ? `${streaming} · ${countText(failed)} failed` : streaming];
}

/**
 * The description of the card of `session`, for the registry's `record` of it. A session with no record (one restored from the last run, or whose plugin came back: its stream is gone) has the
 * kind, the glyph and the words of an ended log, and the shell fills in the resource from the session's own route and title.
 */
export function logCardOf(session: Session, record: LogSessionRecord | undefined): PanelCard {
  const { snapshot, resource, since, previous, options } = record ?? {
    snapshot: undefined,
    resource: undefined,
    since: undefined,
    previous: false,
    options: undefined,
  };
  const facts: Array<readonly [label: string, text: string]> = [];
  const sources = summaryFact(snapshot?.summary) ?? sourcesFact(snapshot?.sources);
  if (sources !== undefined) {
    facts.push(sources);
  }

  // How the log is read, in the plugin's own words for the options (the host has none of its own for them): the range the reader chose, and the previous reading when it is on.
  if (since !== undefined && options?.since !== undefined) {
    facts.push([options.since.label, sinceChoice(since.id).label]);
  }

  if (previous && options?.previous !== undefined) {
    facts.push([options.previous.label, 'Yes']);
  }

  // The reader's pause outlives the end of a feed ("whatever `state` says"), and means nothing once it is over.
  if (snapshot?.paused === true && (session.state === 'starting' || session.state === 'running')) {
    facts.push(['Paused', 'Yes']);
  }

  return {
    kind: 'Logs',
    icon: LOGS_TOOL.icon,
    resource:
      resource === undefined
        ? undefined
        : {
            label: resource.label,
            kind: resource.kind,
            icon: resource.icon,
            route: resource.route === undefined ? undefined : normaliseRoute(resource.route),
          },
    facts,
    state: { label: stateWords(session.state, snapshot?.cause) },
  };
}

/**
 * The host's card completed, member by member, by the plugin's (`panel.sessions.logs.card`): what the plugin gives wins, and a member it leaves out stays the host's. The plugin handle writes the members a
 * plugin did not give as own keys holding `undefined`, which a spread would copy over the host's, so they are dropped first. The sources the feed counts (`sources`, from `summaryFact`) come after the facts the
 * plugin gives, unless it gives a fact of that label: the plugin knows its own words for them.
 */
export function completeLogCard(
  host: PanelCard,
  given: PanelCard | undefined,
  sources?: readonly [label: string, text: string],
): PanelCard {
  if (given === undefined) {
    return host;
  }

  const supplied: Partial<PanelCard> = Object.fromEntries(
    Object.entries(given).filter(([, value]) => value !== undefined),
  );
  const card = { ...host, ...supplied };
  if (
    sources === undefined ||
    supplied.facts === undefined ||
    supplied.facts.some(([label]) => label === sources[0])
  ) {
    return card;
  }

  return { ...card, facts: [...supplied.facts, sources] };
}
