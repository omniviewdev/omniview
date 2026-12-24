import { Fragment } from 'react';
import type { ActionConfirmProps } from './ConsentPage';
import type { DependentCounts, LinkedEvidence, LinkedResource, NativeDetails } from './NativeArguments';

export const CONSENT_TITLE = 'Allow action request?';
export const CONSENT_MESSAGE = 'Approval applies only to this request. Canceling or closing the window denies it.';
export const CONSENT_ALLOW = 'Allow';

const stageCopy = {
  group: {
    label: 'Connection and resolution',
    description: 'Allows the agent to start the connection and resolve the request. It does not approve an exact action.',
  },
  exact: {
    label: 'Exact action',
    description: 'Allows the requested action on the target shown below.',
  },
  'action-batch': {
    label: 'Exact action batch',
    description: 'Allows the requested action with these parameters on every listed target.',
  },
  'resource-delete': {
    label: 'Resource deletion',
    description: 'Allows deletion of every listed target with provider defaults. Review the available warnings before approving.',
  },
  command: {
    label: 'Extension command',
    description: 'Allows the named command to run in the context shown below.',
  },
  settings: {
    label: 'Host settings change',
    description: 'Allows the specified change to host settings.',
  },
  'plugin-install': {
    label: 'Plugin installation from a file',
    description: 'Allows this package to be installed and its code to run.',
  },
  credential: {
    label: 'Copy bearer credential to clipboard',
    description: 'Anyone with the copied credential can use the relay as allowed by its policy.',
  },
} as const;
const REQUEST_DETAILS = 'Request details (may include provider text)';
// A run of no-break spaces shows too: it sets text apart as the page's own layout would. One alone is how a number holds to its unit.
const HIDDEN_OR_MARKER = /[⟦\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]|[\u00a0\u2007\u202f]{2,}/gu;

export function visibleText(value: string, preserveLineFeeds = false): string {
  // Escape the marker itself, so literal text cannot look like an escaped
  // character. Line feeds in a JSON block already have a visible line break.
  return value.replace(HIDDEN_OR_MARKER, found => {
    if (preserveLineFeeds && found === '\n') {
      return found;
    }

    return Array.from(found, character => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`).join('');
  });
}

export type Cut = { readonly text: string; readonly hidden: number };

/** The first `limit` UTF-16 units of `value`, never half of a surrogate pair, and how many it leaves out. */
export function cut(value: string, limit: number): Cut {
  if (value.length <= limit) {
    return { text: value, hidden: 0 };
  }

  const end = value.charCodeAt(limit - 1) >= 0xd800 && value.charCodeAt(limit - 1) <= 0xdbff ? limit - 1 : limit;
  return { text: value.slice(0, end), hidden: value.length - end };
}

/**
 * What the graph counted of what depends on a target, in the host's own words. The graph's absence of a count is never put as a count of none, and a count of none that the graph could not
 * fully read is never put as "nothing depends on this". The number is of dependency links: the graph can reach one resource in two ways, so the words never say how many resources there are.
 * Nothing of a plugin is in these words: the resource types it names are drawn apart, by `DependentTypes`.
 */
export function dependentsSummary({ total, partial = false }: DependentCounts): string {
  if (total === undefined) {
    return 'The graph gave no count of what depends on this, so nothing can be said about it.';
  }

  const incomplete = partial ? ' The graph does not cover everything that could depend on this.' : '';
  if (total.n === 0 && total.atLeast !== true) {
    return `The graph counted no dependency links to this.${incomplete}`;
  }

  const number = `${total.atLeast === true ? 'at least ' : ''}${String(total.n)}`;
  return `The graph counted ${number} dependency ${total.n === 1 && total.atLeast !== true ? 'link' : 'links'} to this.${incomplete}`;
}

/** What a count is, said once: advisory, from the moment the review was made. The host does not read it again before it asks. */
export const DEPENDENTS_ADVISORY = 'Counted when this was asked and not checked again. A resource may be counted more than once.';

/** What a change list the host computed itself says: from the stored object and the edited copy, with no answer from the plugin's server. */
export const CHANGES_UNCHECKED = 'The server has not checked this change.';

/**
 * What the counts of several targets say together, for the part of the page that is read before the details. Each target is in the tallies it earns, and a target can be in two:
 * - confirmed with links: the graph counted at least one dependency link to it, whatever else it did not read. A positive count that was read in part or to a bound is here.
 * - confirmed none: the graph counted none, read all of what could hold one, and was stopped by no bound. Only an exact and complete zero is here.
 * - incomplete: the graph gave no count, or counted in part or to a bound. A positive count that was read in part is here as well as above; a zero that was read in part is only here.
 * Nothing that is incomplete is ever added up as none. With any incomplete target the number of targets with links is a least number, and the words say so; when no target could be counted at all, the
 * words say that and give no number.
 */
export function dependentsRollup(all: ReadonlyArray<DependentCounts | undefined>): string | undefined {
  if (all.every(counts => counts === undefined)) {
    return undefined;
  }

  let confirmedWithLinks = 0;
  let incomplete = 0;
  let assessed = 0;
  for (const counts of all) {
    if (counts?.total === undefined) {
      incomplete++;
      continue;
    }

    assessed++;
    if (counts.total.n > 0) {
      confirmedWithLinks++;
    }

    if (counts.partial === true || counts.total.atLeast === true) {
      incomplete++;
    }
  }

  if (assessed === 0) {
    return 'No targets could be assessed.';
  }

  if (incomplete === 0) {
    return `${String(confirmedWithLinks)} of ${String(all.length)} targets have dependency links.`;
  }

  // Not "at least 0": a number that stands for nothing is not a lower bound a person can use.
  const open = `${String(incomplete)} not counted in full`;
  return confirmedWithLinks === 0
    ? `No target is confirmed to have dependency links; ${open}.`
    : `At least ${String(confirmedWithLinks)} of ${String(all.length)} targets have dependency links; ${open}.`;
}

/** The counts by resource type. The type names are a plugin's, so each is drawn as data and never inside a sentence. `labelled` is false where a quotation around the list already has the name. */
export function DependentTypes({ counts: { byType = [], omittedTypes = 0 }, labelled = true }: { readonly counts: DependentCounts; readonly labelled?: boolean }) {
  if (byType.length === 0 && omittedTypes === 0) {
    return null;
  }

  return (
    <ul aria-label={labelled ? 'Dependents by type' : undefined}>
      {byType.map(({ type, n, atLeast }) => (
        <li key={type}><bdi>{visibleText(type)}</bdi>: {atLeast === true ? 'at least ' : ''}{n}</li>
      ))}
      {omittedTypes > 0 && <li>{`+${String(omittedTypes)} more not shown`}</li>}
    </ul>
  );
}

function Dependents({ counts }: { readonly counts: DependentCounts }) {
  return (
    <>
      <p>{dependentsSummary(counts)}</p>
      <DependentTypes counts={counts} />
      {counts.total !== undefined && <p>{DEPENDENTS_ADVISORY}</p>}
    </>
  );
}

/** What was read of the resources that keys link to a target, in the host's own words. Nothing that was not read is ever put as nothing linked. */
export function linkedSummary({ items = [], omitted = 0, partial = false, reason }: LinkedEvidence): string {
  if (reason !== undefined) {
    return 'The graph could not check what links to this, so nothing can be said about it.';
  }

  const linked = items.length + omitted;
  if (linked === 0) {
    return 'Not every linked resource was read, so nothing can be said about what links to this.';
  }

  return `${partial ? 'At least ' : ''}${String(linked)} ${linked === 1 ? 'resource is' : 'resources are'} linked to this.`;
}

/**
 * What the evidence of several targets says together, for the part of the page that is read before the details. A target with none was read whole and has no link. Nothing that was not read in full is ever added up as none, and where no
 * target carries the member there is nothing to say.
 */
export function linkedRollup(all: ReadonlyArray<LinkedEvidence | undefined>): string | undefined {
  if (all.every(evidence => evidence === undefined)) {
    return undefined;
  }

  const linked = all.filter(evidence => (evidence?.items?.length ?? 0) + (evidence?.omitted ?? 0) > 0).length;
  const unread = all.filter(evidence => evidence?.reason !== undefined).length;
  const open = all.filter(evidence => evidence?.reason !== undefined || evidence?.partial === true).length;
  if (unread === all.length) {
    return 'No target could be checked for linked resources.';
  }

  if (open === 0) {
    return `${String(linked)} of ${String(all.length)} targets have linked resources.`;
  }

  const rest = `${String(open)} not checked`;
  return linked === 0 ? `No target is confirmed to have linked resources; ${rest}.` : `${String(linked)} of ${String(all.length)} targets have linked resources; ${rest}.`;
}

/**
 * A link in words, seen from the target: what stands before the other resource's name and after it. Only the host's `same_resource` says that two are one; every other link that reads both ways, and one with no direction, says that they are
 * linked and no more.
 */
function wordsOf({ direction, relationship }: LinkedResource): readonly [string, string] {
  if (direction === 'from') {
    return ['', ' points to this'];
  }

  if (direction === 'to') {
    return ['This points to ', ''];
  }

  return [direction === 'same' && relationship === 'same_resource' ? 'Also known as ' : 'Linked to ', ''];
}

/** Each word a plugin chose is a value under the host's own label, so that no text of one can pass for another. */
function Values({ pairs }: { readonly pairs: ReadonlyArray<readonly [string, string | undefined]> }) {
  return (
    <dl data-linked-values="">
      {pairs.map(([label, value]) => value !== undefined && (
        <div key={label}>
          <dt>{label}</dt>
          <dd><bdi>{visibleText(value)}</bdi></dd>
        </div>
      ))}
    </dl>
  );
}

function LinkedName({ name, limit }: { readonly name: string; readonly limit: number }) {
  const { text, hidden } = cut(name, limit);
  return (
    <>
      <bdi>{visibleText(text)}</bdi>
      {hidden > 0 && <span data-cut="">{`…${String(hidden)} more characters`}</span>}
    </>
  );
}

type LinkedListProps = {
  readonly evidence: LinkedEvidence;
  /** False where a quotation around the list already has the name. */
  readonly labelled?: boolean;
  /** Where a long name is cut. The details draw it whole. */
  readonly nameLimit?: number;
};

/** The linked resources themselves. Every word of one but the sentence of its direction and its labels is a plugin's, so each is drawn as data. */
export function LinkedList({ evidence: { items = [], omitted = 0 }, labelled = true, nameLimit = Number.POSITIVE_INFINITY }: LinkedListProps) {
  if (items.length === 0 && omitted === 0) {
    return null;
  }

  return (
    <ul aria-label={labelled ? 'Linked resource list' : undefined}>
      {items.map((item, index) => {
        const { relationship, plugin, type, connection, name, hidden } = item;
        const [before, after] = wordsOf(item);
        return (
          <li key={index}>
            <div>{before}{hidden === true ? 'a resource you cannot read' : name !== undefined && <LinkedName name={name} limit={nameLimit} />}{after}</div>
            <Values pairs={[['Type', type], ['Plugin', plugin], ['Connection', connection], ['Relationship', relationship]]} />
          </li>
        );
      })}
      {omitted > 0 && <li>{`+${String(omitted)} more not shown`}</li>}
    </ul>
  );
}

function Linked({ evidence }: { readonly evidence: LinkedEvidence }) {
  return (
    <>
      <p>{linkedSummary(evidence)}</p>
      <LinkedList evidence={evidence} />
    </>
  );
}

function Prose({ title, message }: { readonly title: string; readonly message: string }) {
  return (
    <>
      {title && <p><bdi>{visibleText(title)}</bdi></p>}
      {message && <p><bdi>{visibleText(message)}</bdi></p>}
    </>
  );
}

type Batch = Extract<NativeDetails, { readonly kind: 'batch' }>;
type BatchTarget = Batch['targets'][number];

function DeletionIdentity({ address }: Pick<BatchTarget['reference'], 'address'>) {
  return (
    <dl>
      <dt>Resource ID</dt>
      <dd><bdi>{visibleText(address.id)}</bdi></dd>
      <dt>Resource type</dt>
      <dd><bdi>{visibleText(address.type)}</bdi></dd>
      {address.scope.length === 0 ? <>
        <dt>Scope</dt>
        <dd>No scope dimensions</dd>
      </> : address.scope.map(({ dimension, value }) => (
        <Fragment key={dimension}>
          <dt>Scope: <bdi>{visibleText(dimension)}</bdi></dt>
          <dd>{value === '' ? <em>Empty value</em> : <bdi>{visibleText(value)}</bdi>}</dd>
        </Fragment>
      ))}
    </dl>
  );
}

function DeletionEvidence({ evidence }: Pick<BatchTarget, 'evidence'>) {
  // What the graph counted is not what the plugin gave: a target whose plugin gave no evidence says so, whether or not the graph counted.
  const { dependentCounts, linkedEvidence, ...given } = evidence ?? {};
  const graph = <>
    {dependentCounts !== undefined && <>
      <dt>Counted by the graph</dt>
      <dd><Dependents counts={dependentCounts} /></dd>
    </>}
    {linkedEvidence !== undefined && <>
      <dt>Linked resources</dt>
      <dd><Linked evidence={linkedEvidence} /></dd>
    </>}
  </>;
  if (Object.keys(given).length === 0) {
    return (
      <>
        <p>Deletion evidence unavailable.</p>
        {(dependentCounts !== undefined || linkedEvidence !== undefined) && <dl>{graph}</dl>}
      </>
    );
  }

  return (
    <dl>
      {graph}
      {given.propagation !== undefined && <>
        <dt>Propagation</dt>
        <dd><bdi>{visibleText(given.propagation)}</bdi></dd>
      </>}
      {given.finalizers !== undefined && <>
        <dt>Finalizers</dt>
        <dd>{given.finalizers.length === 0 ? 'None reported' : (
          <ul>{given.finalizers.map((finalizer, index) => (
            <li key={index}><bdi>{visibleText(finalizer)}</bdi></li>
          ))}</ul>
        )}</dd>
      </>}
      {given.dependents !== undefined && <>
        <dt>Dependents</dt>
        <dd>{given.dependents.length === 0 ? 'None reported' : (
          <ul>{given.dependents.map((reference, index) => (
            <li key={index}>
              <pre dir="ltr" data-ov-selectable="">{visibleText(JSON.stringify(reference, null, 2), true)}</pre>
            </li>
          ))}</ul>
        )}</dd>
      </>}
      {given.warnings !== undefined && given.warnings.length !== 0 && <>
        <dt>Warnings</dt>
        <dd><ul>{given.warnings.map((warning, index) => (
          <li key={index}><bdi>{visibleText(warning)}</bdi></li>
        ))}</ul></dd>
      </>}
    </dl>
  );
}

function AffectedTargets({ targets, deleting }: Pick<Batch, 'targets'> & { readonly deleting: boolean }) {
  return (
    <>
      <h2>Affected targets ({targets.length})</h2>
      {deleting && <p>Warnings may include provider text. This preview may not include every dependent or finalizer.</p>}
      <ol aria-label="Affected targets">
        {targets.map(({ reference, expectedRevision, evidence, dependentCounts, linkedEvidence }, index) => (
          <li key={index}>
            {deleting && <DeletionIdentity address={reference.address} />}
            <pre dir="ltr" data-ov-selectable="">{visibleText(JSON.stringify(reference.address, null, 2), true)}</pre>
            <dl>
              <dt>Incarnation</dt>
              <dd><bdi>{reference.incarnation === undefined ? 'Not pinned' : visibleText(reference.incarnation)}</bdi></dd>
              {deleting && <>
                <dt>Expected revision</dt>
                <dd><bdi>{expectedRevision === undefined ? 'Not pinned' : visibleText(expectedRevision)}</bdi></dd>
              </>}
            </dl>
            {deleting && <DeletionEvidence evidence={evidence} />}
            {dependentCounts !== undefined && <dl>
              <dt>Counted by the graph</dt>
              <dd><Dependents counts={dependentCounts} /></dd>
            </dl>}
            {linkedEvidence !== undefined && <dl>
              <dt>Linked resources</dt>
              <dd><Linked evidence={linkedEvidence} /></dd>
            </dl>}
          </li>
        ))}
      </ol>
    </>
  );
}

export function ConsentDetails({ request }: Pick<ActionConfirmProps, 'request'>) {
  const isAgent = request.kind === 'agent';
  const stage = stageCopy[request.stage];
  // Effect classification does not attest who authored the display text.
  const hasHostProse = request.stage === 'settings' || request.stage === 'credential' || request.stage === 'resource-delete' || request.stage === 'plugin-install';
  const hasProse = request.title !== '' || request.message !== '';
  const hasDisplayNames = request.pluginName !== '' || request.connectionName !== '';
  const details = request.stage === 'action-batch' || request.stage === 'resource-delete' || request.stage === 'command'
    ? request.details : undefined;
  return (
    <>
      <dl>
        <dt>Approval stage</dt>
        <dd><strong>{stage.label}</strong><br />{stage.description}</dd>
        <dt>Action ID</dt>
        <dd><bdi>{visibleText(request.target.Action) || 'Not resolved'}</bdi></dd>
        {details?.kind === 'command' && <>
          <dt>Extension point</dt>
          <dd><bdi>{visibleText(details.point)}</bdi></dd>
          <dt>Declared command label</dt>
          <dd><bdi>{visibleText(details.label)}</bdi></dd>
          <dt>Provider-declared confirmation verb</dt>
          <dd><bdi>{visibleText(details.verb)}</bdi></dd>
          {details.targetLabel !== undefined && <>
            <dt>Context label</dt>
            <dd><bdi>{visibleText(details.targetLabel)}</bdi></dd>
          </>}
        </>}
        <dt>Request ID</dt>
        <dd><bdi>{visibleText(request.id)}</bdi></dd>
        {request.borrowed !== undefined && <>
          <dt>Plugin that acts</dt>
          <dd><bdi>{visibleText(request.borrowed.asks)}</bdi> <code><bdi>{visibleText(request.borrowed.asksID)}</bdi></code></dd>
          <dt>Owner of the connection</dt>
          <dd><bdi>{visibleText(request.borrowed.owner)}</bdi> <code><bdi>{visibleText(request.borrowed.ownerID)}</bdi></code></dd>
        </>}
        {request.borrowed?.object !== undefined && <>
          <dt>Object</dt>
          <dd>
            <bdi>{visibleText(request.borrowed.object.kind)}</bdi> <code><bdi>{visibleText(request.borrowed.object.id)}</bdi></code>
            {request.borrowed.object.scope?.map(entry => <Fragment key={entry}>, <code><bdi>{visibleText(entry)}</bdi></code></Fragment>)}
          </dd>
          <dt>Taken by Omniview from the object</dt>
          <dd>{request.borrowed.given?.filter(parameter => parameter.filled).map(({ name }, index) => <Fragment key={name}>{index > 0 && ', '}<code><bdi>{visibleText(name)}</bdi></code></Fragment>)}</dd>
        </>}
        <dt>Actor</dt>
        <dd>{isAgent ? 'External agent' : 'You (IDE window, including its plugins)'}</dd>
        <dt>Session</dt>
        <dd><bdi>{visibleText(request.sessionID)}</bdi></dd>
        <dt>Effect</dt>
        <dd>
          {request.providerDeclared ? 'Provider-declared hint (unverified): ' : 'Host classification: '}
          <bdi>{visibleText(request.effect)}</bdi>
        </dd>
        {isAgent && <>
          <dt>Credential</dt>
          <dd><bdi>{visibleText(request.credentialID)}</bdi> (authenticates access, not a person or client name)</dd>
        </>}
        {request.mcpName && request.mcpName !== request.target.Action && <>
          <dt>Tool ID</dt>
          <dd><bdi>{visibleText(request.mcpName)}</bdi></dd>
        </>}
        {(!details && (request.incarnation || (request.stage === 'exact' && request.target.Object))) && <>
          <dt>Incarnation</dt>
          <dd><bdi>{visibleText(request.incarnation) || 'Not pinned'}</bdi></dd>
        </>}
        {request.dependentCounts !== undefined && <>
          <dt>Counted by the graph</dt>
          <dd><Dependents counts={request.dependentCounts} /></dd>
        </>}
        {request.linkedEvidence !== undefined && <>
          <dt>Linked resources</dt>
          <dd><Linked evidence={request.linkedEvidence} /></dd>
        </>}
        {request.subject && <>
          <dt>Subject</dt>
          <dd><bdi>{visibleText(request.subject.name)}</bdi></dd>
          {request.subject.kind && <>
            <dt>Subject type</dt>
            <dd><bdi>{visibleText(request.subject.kind)}</bdi></dd>
          </>}
          {request.subject.meta && <>
            <dt>Subject connection</dt>
            <dd><bdi>{visibleText(request.subject.meta)}</bdi></dd>
          </>}
        </>}
        {request.origin && <>
          <dt>Origin</dt>
          <dd>{request.origin.kind === 'rollback' ? 'Rollback' : 'Fix'}</dd>
          <dt>Check</dt>
          <dd><bdi>{visibleText(request.origin.checkID)}</bdi></dd>
          {request.origin.checkVersion && <>
            <dt>Check version</dt>
            <dd><bdi>{visibleText(request.origin.checkVersion)}</bdi></dd>
          </>}
          <dt>Finding</dt>
          <dd><bdi>{visibleText(request.origin.findingID)}</bdi></dd>
          <dt>Fix</dt>
          <dd><bdi>{visibleText(request.origin.fixID)}</bdi></dd>
          {request.origin.ofRun && <>
            <dt>Rolls back run</dt>
            <dd><bdi>{visibleText(request.origin.ofRun)}</bdi></dd>
          </>}
          {request.origin.evidenceHash && <>
            <dt>Offer</dt>
            <dd><bdi>{visibleText(request.origin.evidenceHash)}</bdi></dd>
          </>}
        </>}
      </dl>
      <h2>{details ? 'Access route and action' : 'Target'}</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Target">{visibleText(JSON.stringify(request.target, null, 2), true)}</pre>
      {details?.kind === 'batch' && <AffectedTargets targets={details.targets} deleting={request.stage === 'resource-delete'} />}
      <h2>Parameters</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Parameters">{visibleText(details?.inputJSON ?? request.argumentsJSON, true)}</pre>
      <p>⟦U+…⟧ shows a character by its code point.</p>
      {hasHostProse && hasProse && (
        <section aria-label="Host details">
          <h2>Host details</h2>
          <Prose title={request.title} message={request.message} />
        </section>
      )}
      {((!hasHostProse && hasProse) || hasDisplayNames) && (
        <section aria-label={REQUEST_DETAILS}>
          <h2>{REQUEST_DETAILS}</h2>
          {!hasHostProse && <Prose title={request.title} message={request.message} />}
          {hasDisplayNames && <dl>
            {request.pluginName && <>
              <dt>Provider name</dt>
              <dd><bdi>{visibleText(request.pluginName)}</bdi></dd>
            </>}
            {request.connectionName && <>
              <dt>Connection name</dt>
              <dd><bdi>{visibleText(request.connectionName)}</bdi></dd>
            </>}
          </dl>}
        </section>
      )}
    </>
  );
}
