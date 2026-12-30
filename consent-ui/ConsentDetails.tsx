import { Fragment, useEffect, useState, type ReactNode } from 'react';
import type { ActionConfirmProps, EndedOperation, Planned, TitlePart } from './ConsentPage';
import type {
  DependentCounts,
  LinkedEvidence,
  LinkedResource,
  NativeDetails,
} from './NativeArguments';

export const CONSENT_TITLE = 'Allow action request?';
export const CONSENT_ALLOW = 'Allow';
export const KEEP_RUNNING = 'Keep running';
export const KEEP_EDITING = 'Keep editing';

const stageCopy: Readonly<
  Record<ActionConfirmProps['request']['stage'], { readonly label: string; readonly note?: string }>
> = {
  group: { label: 'Connection and resolution', note: 'Does not approve an exact action' },
  exact: { label: 'Exact action' },
  'action-batch': { label: 'Exact action batch', note: 'Same parameters for every target' },
  'action-plan': {
    label: 'Changes to chosen objects',
    note: 'Written by Omniview, each object once',
  },
  'resource-delete': { label: 'Resource deletion', note: 'Provider defaults' },
  command: { label: 'Extension command' },
  'end-operations': { label: 'Running activity' },
  settings: { label: 'Host settings change' },
  'plugin-install': { label: 'Plugin installation from a file', note: 'Its code will run' },
  credential: {
    label: 'Copy bearer credential to clipboard',
    note: 'Anyone with it can use the relay as its policy allows',
  },
};
const REQUEST_DETAILS = 'Request details (may include provider text)';
// A run of no-break spaces shows too: it sets text apart as the page's own layout would. One alone is how a number holds to its unit.
const HIDDEN_OR_MARKER =
  /[⟦\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\u2800]|[\u00a0\u2007\u202f]{2,}/gu;

export function visibleText(value: string, preserveLineFeeds = false): string {
  // Escape the marker itself, so literal text cannot look like an escaped
  // character. Line feeds in a JSON block already have a visible line break.
  return value.replace(HIDDEN_OR_MARKER, (found) => {
    if (preserveLineFeeds && found === '\n') {
      return found;
    }

    return Array.from(
      found,
      (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`,
    ).join('');
  });
}

/** How long ago that was. */
function agoText(at: string): string {
  const minutes = Math.floor((Date.now() - Date.parse(at)) / 60_000);
  if (minutes < 60) {
    return minutes < 1 ? 'just now' : `${String(minutes)} min ago`;
  }

  const hours = Math.floor(minutes / 60);
  return hours < 48 ? `${String(hours)} h ago` : `${String(Math.floor(hours / 24))} days ago`;
}

/** What a question says of a change that the person stopped a few minutes ago. */
export function stoppedText(stoppedAt: string): string {
  return `You stopped this ${agoText(stoppedAt)} · May still run`;
}

const NOT_CHECKED = 'Not checked which one';

/** What the row of the types that a grant lets a borrowed action reach is called. It bounds the lent connection only, which is said with it: what the action does by another route is not in it. */
export const reachLabel = (effect: string) => (effect === 'read' ? 'May read' : 'May change');

/** Which object an agent's change is for, where the name alone does not say it: another one may have the name by now. */
export function whichText({
  kind,
  stage,
  target,
  incarnation,
  createdAt,
}: ActionConfirmProps['request']): string | undefined {
  if (createdAt !== undefined) {
    return `Created ${agoText(createdAt)}`;
  }

  return kind === 'agent' &&
    stage === 'exact' &&
    target.Object !== '' &&
    target.Action !== 'create' &&
    incarnation === ''
    ? NOT_CHECKED
    : undefined;
}

/** How long ago an agent asked, once that is more than the time that any other question has. */
export function useAskedText({
  kind,
  requestedAt,
}: ActionConfirmProps['request']): string | undefined {
  const [now, setNow] = useState(Date.now);
  const isTimed = kind === 'agent' && requestedAt !== undefined;
  useEffect(() => {
    if (!isTimed) {
      return undefined;
    }

    const timer = setInterval(() => {
      setNow(Date.now());
    }, 10_000);
    return () => {
      clearInterval(timer);
    };
  }, [isTimed]);
  const minutes = isTimed ? Math.floor((now - Date.parse(requestedAt)) / 60_000) : 0;
  return minutes < 2 ? undefined : `${String(minutes)} min ago`;
}

/** A title, of text that is escaped. `unseen` is a class that draws nothing: a screen reader then hears the marks around each value. Each value in it is an element of its own, in the code face: no sign in it ends it, and its direction moves no word around it. */
export function Titled({
  title,
  parts,
  unseen,
}: {
  readonly title: string;
  readonly parts: readonly TitlePart[] | undefined;
  readonly unseen?: string;
}) {
  return (
    <bdi>
      {parts === undefined
        ? title
        : parts.map(({ text, value }, index) =>
            value === true ? (
              <Fragment key={index}>
                {unseen !== undefined && <span className={unseen}>“</span>}
                <code>
                  <bdi>{text}</bdi>
                </code>
                {unseen !== undefined && <span className={unseen}>”</span>}
              </Fragment>
            ) : (
              text
            ),
          )}
    </bdi>
  );
}

/** A text of the host's, in which what it quotes between first strong isolates (U+2068, U+2069) is a text of its own direction. A mark that closes nothing is marked, as any hidden character is. */
export function isolatedText(
  value: string,
  preserveLineFeeds = false,
  draw: (text: string) => ReactNode = (text) => text,
): ReactNode {
  return value
    .split(/\u2068([^\u2068\u2069]*)\u2069/)
    .map((part, index) =>
      index % 2 === 0 ? (
        <Fragment key={index}>{draw(visibleText(part, preserveLineFeeds))}</Fragment>
      ) : (
        <bdi key={index}>{draw(visibleText(part, preserveLineFeeds))}</bdi>
      ),
    );
}

/** A text that may wrap after its dots, so that an address breaks between the parts of its host and not inside one. */
export function breakableAfterDots(text: string): ReactNode {
  return text.split(/(?<=\.)(?=[^\s.])/).map((part, index) => (
    <Fragment key={index}>
      {index > 0 && <wbr />}
      {part}
    </Fragment>
  ));
}

export type Cut = { readonly text: string; readonly hidden: number };

/** The first `limit` UTF-16 units of `value`, never half of a surrogate pair, and how many it leaves out. */
export function cut(value: string, limit: number): Cut {
  if (value.length <= limit) {
    return { text: value, hidden: 0 };
  }

  const end =
    value.charCodeAt(limit - 1) >= 0xd800 && value.charCodeAt(limit - 1) <= 0xdbff
      ? limit - 1
      : limit;
  return { text: value.slice(0, end), hidden: value.length - end };
}

/** A fact in as few words as it takes. `isUnknown` marks one that is not known: it is never drawn as none, as zero or left out. */
export type Fact = { readonly text: string; readonly isUnknown: boolean };

const known = (text: string): Fact => ({ text, isUnknown: false });
const unknown = (text = 'Unknown'): Fact => ({ text, isUnknown: true });

/**
 * How many resources the graph counted as depending on a target. No count, and a none that was not read in full, are unknown and never none; a number that was read in part or to a bound is a least number.
 * Nothing of a plugin is in these words: the resource types are drawn apart.
 */
export function dependentsFact({ total, partial = false }: DependentCounts): Fact {
  const isOpen = partial || total?.atLeast === true;
  if (total === undefined || (total.n === 0 && isOpen)) {
    return unknown();
  }

  return known(total.n === 0 ? 'None' : `${isOpen ? 'At least ' : ''}${String(total.n)}`);
}

/** How many resources keys link to a target, under the same rule. */
export function linkedFact({
  items = [],
  omitted = 0,
  partial = false,
  reason,
}: LinkedEvidence): Fact {
  const linked = items.length + omitted;
  return reason !== undefined || linked === 0
    ? unknown()
    : known(`${partial ? 'At least ' : ''}${String(linked)}`);
}

/** The same fact for the details, with what the number counts and why it is not known. */
export function dependentsSummary(counts: DependentCounts): string {
  const { total, partial } = counts;
  if (total === undefined) {
    return 'Unknown: no count from the graph';
  }

  if (total.n === 0) {
    return dependentsFact(counts).isUnknown
      ? 'Unknown: none found, not everything was read'
      : 'None';
  }

  return `${dependentsFact(counts).text} ${total.n === 1 ? 'dependent' : 'dependents'}${partial === true ? '; not everything was read' : ''}`;
}

/** What a count is, said once in the details: advisory, from the moment the review was made. */
export const DEPENDENTS_ADVISORY = 'Counted when asked.';

/**
 * What the facts of several targets say together. `withLinks` targets have at least one link, whatever else was not read; `open` were not read in full, and a target can be in both.
 * Nothing that is open is ever added up as none: with any open target the number is a least number, and where none is known to have a link the fact is unknown.
 */
function rollup(withLinks: number, open: number, all: number): Fact {
  const targets = `of ${String(all)} targets`;
  if (open === 0) {
    return known(withLinks === 0 ? 'None' : `${String(withLinks)} ${targets}`);
  }

  if (withLinks === 0) {
    return unknown(open === all ? undefined : `Unknown on ${String(open)} ${targets}`);
  }

  return known(`At least ${String(withLinks)} ${targets} · ${String(open)} incomplete`);
}

/** The counts of several targets, said together. Undefined where no target carries one. */
export function dependentsRollup(
  all: ReadonlyArray<DependentCounts | undefined>,
): Fact | undefined {
  if (all.every((counts) => counts === undefined)) {
    return undefined;
  }

  const withLinks = all.filter((counts) => (counts?.total?.n ?? 0) > 0).length;
  const open = all.filter(
    (counts) =>
      counts?.total === undefined || counts.partial === true || counts.total.atLeast === true,
  ).length;
  return rollup(withLinks, open, all.length);
}

/** The counts by resource type. The type names are a plugin's, so each is drawn as data and never inside a sentence. */
function DependentTypes({
  counts: { byType = [], omittedTypes = 0 },
}: {
  readonly counts: DependentCounts;
}) {
  if (byType.length === 0 && omittedTypes === 0) {
    return null;
  }

  return (
    <ul aria-label="Dependents by type">
      {byType.map(({ type, n, atLeast }) => (
        <li key={type}>
          <bdi>{visibleText(type)}</bdi>: {atLeast === true ? 'at least ' : ''}
          {n}
        </li>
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

/** The same fact for the details, with why it is not known. */
export function linkedSummary(evidence: LinkedEvidence): string {
  if (evidence.reason !== undefined) {
    return 'Unknown: not checked';
  }

  const { text, isUnknown } = linkedFact(evidence);
  return isUnknown ? 'Unknown: not everything was read' : `${text} linked`;
}

/** The evidence of several targets, said together. A target with none was read whole and has no link. Undefined where no target carries the member. */
export function linkedRollup(all: ReadonlyArray<LinkedEvidence | undefined>): Fact | undefined {
  if (all.every((evidence) => evidence === undefined)) {
    return undefined;
  }

  const withLinks = all.filter(
    (evidence) => (evidence?.items?.length ?? 0) + (evidence?.omitted ?? 0) > 0,
  ).length;
  const open = all.filter(
    (evidence) => evidence?.reason !== undefined || evidence?.partial === true,
  ).length;
  return rollup(withLinks, open, all.length);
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

  return [
    direction === 'same' && relationship === 'same_resource' ? 'Also known as ' : 'Linked to ',
    '',
  ];
}

/** Each word a plugin chose is a value under the host's own label, so that no text of one can pass for another. */
function Values({
  pairs,
}: {
  readonly pairs: ReadonlyArray<readonly [string, string | undefined]>;
}) {
  return (
    <dl data-linked-values="">
      {pairs.map(
        ([label, value]) =>
          value !== undefined && (
            <div key={label}>
              <dt>{label}</dt>
              <dd>
                <bdi>{visibleText(value)}</bdi>
              </dd>
            </div>
          ),
      )}
    </dl>
  );
}

/** The linked resources themselves. Every word of one but the sentence of its direction and its labels is a plugin's, so each is drawn as data. */
function LinkedList({
  evidence: { items = [], omitted = 0 },
}: {
  readonly evidence: LinkedEvidence;
}) {
  if (items.length === 0 && omitted === 0) {
    return null;
  }

  return (
    <ul aria-label="Linked resource list">
      {items.map((item, index) => {
        const { relationship, plugin, type, connection, name, hidden } = item;
        const [before, after] = wordsOf(item);
        return (
          <li key={index}>
            <div>
              {before}
              {hidden === true
                ? 'a resource you cannot read'
                : name !== undefined && <bdi>{visibleText(name)}</bdi>}
              {after}
            </div>
            <Values
              pairs={[
                ['Type', type],
                ['Plugin', plugin],
                ['Connection', connection],
                ['Relationship', relationship],
              ]}
            />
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

/** `isHosts` says that the message is the host's own, whose line feeds are its lines; in anyone else's a line feed is a character to be seen. */
function Prose({
  request: { title, titleParts, message: said, detail },
  isHosts,
}: {
  readonly request: Pick<
    ActionConfirmProps['request'],
    'title' | 'titleParts' | 'message' | 'detail'
  >;
  readonly isHosts: boolean;
}) {
  // Where the window draws rows, the whole of the question in lines stands here in their place.
  const message = detail ?? said;
  return (
    <>
      {title && (
        <p>
          {isHosts && !titleParts ? (
            <bdi>{isolatedText(title)}</bdi>
          ) : (
            <Titled
              title={visibleText(title)}
              parts={titleParts?.map((part) => ({ ...part, text: visibleText(part.text) }))}
            />
          )}
        </p>
      )}
      {message && (
        <p>
          <bdi>{isHosts ? isolatedText(message, true) : visibleText(message)}</bdi>
        </p>
      )}
    </>
  );
}

type Batch = Extract<NativeDetails, { readonly kind: 'batch' }>;
type BatchTarget = Batch['targets'][number];

function DeletionIdentity({ address }: Pick<BatchTarget['reference'], 'address'>) {
  return (
    <dl>
      <dt>Resource ID</dt>
      <dd>
        <bdi>{visibleText(address.id)}</bdi>
      </dd>
      <dt>Resource type</dt>
      <dd>
        <bdi>{visibleText(address.type)}</bdi>
      </dd>
      {address.scope.length === 0 ? (
        <>
          <dt>Scope</dt>
          <dd>No scope dimensions</dd>
        </>
      ) : (
        address.scope.map(({ dimension, value }) => (
          <Fragment key={dimension}>
            <dt>
              Scope: <bdi>{visibleText(dimension)}</bdi>
            </dt>
            <dd>{value === '' ? <em>Empty value</em> : <bdi>{visibleText(value)}</bdi>}</dd>
          </Fragment>
        ))
      )}
    </dl>
  );
}

function DeletionEvidence({ evidence }: Pick<BatchTarget, 'evidence'>) {
  // What the graph counted is not what the plugin gave: a target whose plugin gave no evidence says so, whether or not the graph counted.
  const { dependentCounts, linkedEvidence, ...given } = evidence ?? {};
  const graph = (
    <>
      {dependentCounts !== undefined && (
        <>
          <dt>Counted by the graph</dt>
          <dd>
            <Dependents counts={dependentCounts} />
          </dd>
        </>
      )}
      {linkedEvidence !== undefined && (
        <>
          <dt>Linked resources</dt>
          <dd>
            <Linked evidence={linkedEvidence} />
          </dd>
        </>
      )}
    </>
  );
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
      {given.propagation !== undefined && (
        <>
          <dt>Propagation</dt>
          <dd>
            <bdi>{visibleText(given.propagation)}</bdi>
          </dd>
        </>
      )}
      {given.finalizers !== undefined && (
        <>
          <dt>Finalizers</dt>
          <dd>
            {given.finalizers.length === 0 ? (
              'None reported'
            ) : (
              <ul>
                {given.finalizers.map((finalizer, index) => (
                  <li key={index}>
                    <bdi>{visibleText(finalizer)}</bdi>
                  </li>
                ))}
              </ul>
            )}
          </dd>
        </>
      )}
      {given.dependents !== undefined && (
        <>
          <dt>Dependents</dt>
          <dd>
            {given.dependents.length === 0 ? (
              'None reported'
            ) : (
              <ul>
                {given.dependents.map((reference, index) => (
                  <li key={index}>
                    <pre dir="ltr" data-ov-selectable="">
                      {visibleText(JSON.stringify(reference, null, 2), true)}
                    </pre>
                  </li>
                ))}
              </ul>
            )}
          </dd>
        </>
      )}
      {given.warnings !== undefined && given.warnings.length !== 0 && (
        <>
          <dt>Warnings</dt>
          <dd>
            <ul>
              {given.warnings.map((warning, index) => (
                <li key={index}>
                  <bdi>{visibleText(warning)}</bdi>
                </li>
              ))}
            </ul>
          </dd>
        </>
      )}
    </dl>
  );
}

function AffectedTargets({
  targets,
  deleting,
}: Pick<Batch, 'targets'> & { readonly deleting: boolean }) {
  return (
    <>
      <h2>Affected targets ({targets.length})</h2>
      {deleting && <p>Provider preview, may be incomplete</p>}
      <ol aria-label="Affected targets">
        {targets.map(({ reference, evidence, dependentCounts, linkedEvidence }, index) => (
          <li key={index}>
            {deleting && <DeletionIdentity address={reference.address} />}
            <pre dir="ltr" data-ov-selectable="">
              {visibleText(JSON.stringify(reference.address, null, 2), true)}
            </pre>
            <dl>
              <dt>Incarnation</dt>
              <dd>
                <bdi>
                  {reference.incarnation === undefined
                    ? 'Not pinned'
                    : visibleText(reference.incarnation)}
                </bdi>
              </dd>
            </dl>
            {deleting && <DeletionEvidence evidence={evidence} />}
            {dependentCounts !== undefined && (
              <dl>
                <dt>Counted by the graph</dt>
                <dd>
                  <Dependents counts={dependentCounts} />
                </dd>
              </dl>
            )}
            {linkedEvidence !== undefined && (
              <dl>
                <dt>Linked resources</dt>
                <dd>
                  <Linked evidence={linkedEvidence} />
                </dd>
              </dl>
            )}
          </li>
        ))}
      </ol>
    </>
  );
}

// The parameters above are what was sent. Where the action takes more than that, by a default or by its own choice, every parameter is listed, each by its exact name and in full.
function RunsWith({
  parameters,
}: {
  readonly parameters: ActionConfirmProps['request']['parameters'];
}) {
  if (
    parameters?.some((parameter) => parameter.default === true || parameter.unset === true) !== true
  ) {
    return null;
  }

  return (
    <section aria-label="Parameters the action runs with">
      <h2>Parameters the action runs with</h2>
      <dl>
        {parameters.map(({ name, value, default: stated, unset }) => (
          <Fragment key={name}>
            <dt>
              <code>
                <bdi>{visibleText(name)}</bdi>
              </code>
              {stated === true && ' (default)'}
              {unset === true && ' (not set)'}
            </dt>
            <dd dir="ltr" data-ov-selectable="">
              {unset === true ? '—' : <bdi>{visibleText(value)}</bdi>}
            </dd>
          </Fragment>
        ))}
      </dl>
    </section>
  );
}

const objectOf = ({
  kind,
  id,
  scope = [],
}: {
  readonly kind: string;
  readonly id: string;
  readonly scope?: readonly string[];
}) => (
  <>
    <bdi>{visibleText(kind)}</bdi>{' '}
    <code>
      <bdi>{visibleText(id)}</bdi>
    </code>
    {scope.map((entry) => (
      <Fragment key={entry}>
        ,{' '}
        <code>
          <bdi>{visibleText(entry)}</bdi>
        </code>
      </Fragment>
    ))}
  </>
);

/** A side of a change that the host has and does not show is empty. */
// A value is whole and wraps: what the yes is to, and what it takes the place of, so that no two that differ read alike.
const valueOf = (value: string | undefined) =>
  value === undefined || value === '' ? (
    <em>not shown</em>
  ) : (
    <code>
      <bdi>{visibleText(value)}</bdi>
    </code>
  );

/** Every object that a plan writes, with every line of what changes there, what is left, and what the plugin warns of. Nothing of it is cut or folded away. */
export function PlannedChanges({
  planned: { targets, left = [], dangers = [], stops, warnings = [], ownAccess, again, ofHost },
  plugin,
}: {
  readonly planned: Planned;
  readonly plugin: string;
}) {
  // Said before the list, where a removal far down in it would go unseen.
  const removing = targets.map(
    (target) => target.changes?.filter(({ op }) => op === 'remove').length ?? 0,
  );
  const removed = removing.reduce((sum, count) => sum + count, 0);
  const losing = removing.filter((count) => count > 0).length;
  const changed = targets.reduce((sum, target) => sum + (target.changes?.length ?? 0), 0);
  return (
    <section aria-label="What changes">
      {again === true && (
        <p>
          <strong>
            The plan changed while you were asked. Nothing was written from the one before. This is
            the new one.
          </strong>
        </p>
      )}
      {dangers.length > 0 && (
        <ul aria-label="Dangers">
          {dangers.map((line) => (
            <li key={line}>
              <strong>
                <bdi>{visibleText(line)}</bdi>
              </strong>
            </li>
          ))}
        </ul>
      )}
      <p>
        {targets.length === 1 ? '1 object' : `${String(targets.length)} objects`}
        {changed === 1 ? ', 1 change' : `, ${String(changed)} changes`}
        {targets.length > 1 &&
          (stops === true
            ? ', in this order. If one is not written, the rest are not tried.'
            : ofHost === true
              ? '. Each is tried, also where another is not written. If the connection is lost, the rest are not tried.'
              : '. Each is tried, also where another is not written.')}
      </p>
      {removed > 0 && (
        <p>
          <strong>{`Removes ${removed === 1 ? '1 value' : `${String(removed)} values`} on ${losing === 1 ? '1 object' : `${String(losing)} objects`}`}</strong>
        </p>
      )}
      <ol aria-label="Objects">
        {targets.map((target, at) => (
          <li key={at}>
            {objectOf(target)}
            {!target.chosen && (
              <>
                {' '}
                · <strong>Also changes: you did not choose it</strong>
              </>
            )}
            {/* What the object's own action is run with, whole: a fix of several findings differs from one object to the next. */}
            {target.parameters === undefined || target.parameters.length === 0 ? null : (
              <ul aria-label="Parameters">
                {target.parameters.map(({ name, label = name, value, unset }) => (
                  <li key={name}>
                    <code>
                      <bdi>{visibleText(label)}</bdi>
                    </code>
                    {': '}
                    {unset === true ? (
                      <em>none</em>
                    ) : (
                      <code>
                        <bdi>{visibleText(value)}</bdi>
                      </code>
                    )}
                  </li>
                ))}
              </ul>
            )}
            {target.notes?.map((note, index) => (
              <div key={index}>
                <bdi>{visibleText(note)}</bdi>
              </div>
            ))}
            {target.changes === undefined || target.changes.length === 0 ? (
              <div>Already so</div>
            ) : (
              <ul>
                {target.changes.map(({ path, name, before, after, op }) => (
                  <li key={path}>
                    <code>
                      <bdi>{visibleText(name ?? path)}</bdi>
                    </code>
                    {': '}
                    {op === 'add' ? <em>nothing</em> : valueOf(before)}
                    {' → '}
                    {op === 'remove' ? <strong>removed</strong> : valueOf(after)}
                  </li>
                ))}
              </ul>
            )}
          </li>
        ))}
      </ol>
      {left.length > 0 && (
        <>
          <p>Not changed</p>
          <ul aria-label="Not changed">
            {left.map((object, at) => (
              <li key={at}>
                {objectOf(object)}
                {' · '}
                {ofHost === true ? (
                  <bdi>{visibleText(object.reason ?? '')}</bdi>
                ) : object.reason === undefined ? (
                  'The plugin said nothing of it'
                ) : (
                  <>
                    The plugin says: <bdi>{visibleText(object.reason)}</bdi>
                  </>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
      {ownAccess === true && (
        <p>
          <bdi>{visibleText(plugin)}</bdi> also has access of its own, which this list does not
          cover.
        </p>
      )}
      {warnings.length > 0 && (
        <>
          <p>The plugin warns</p>
          <ul aria-label="The plugin warns">
            {warnings.map((line, at) => (
              <li key={at}>
                <bdi>{visibleText(line)}</bdi>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** `plan` is false where the page draws the plan itself, outside these details. */
export function ConsentDetails({
  request,
  plan = true,
}: Pick<ActionConfirmProps, 'request'> & { readonly plan?: boolean }) {
  const isAgent = request.kind === 'agent';
  const which = whichText(request);
  const asked = useAskedText(request);
  const stage = stageCopy[request.stage];
  // Effect classification does not attest who authored the display text.
  const hasHostProse =
    request.stage === 'settings' ||
    request.stage === 'credential' ||
    request.stage === 'resource-delete' ||
    request.stage === 'plugin-install';
  const hasProse = request.title !== '' || request.message !== '';
  // What changed since a deletion was asked names what a plugin named, so its line feeds are not the host's.
  const isHostLines = !request.providerDeclared && request.stage !== 'resource-delete';
  const hasDisplayNames = request.pluginName !== '' || request.connectionName !== '';
  const details =
    request.stage === 'action-batch' ||
    request.stage === 'resource-delete' ||
    request.stage === 'command'
      ? request.details
      : undefined;
  return (
    <>
      {plan && request.stage === 'action-plan' && (
        <PlannedChanges
          planned={request.planned}
          plugin={[request.borrowed?.asks, request.borrowed?.asksID].find(Boolean) ?? ''}
        />
      )}
      <dl>
        {request.stoppedAt !== undefined && (
          <>
            <dt>Stopped</dt>
            <dd>
              <strong>{stoppedText(request.stoppedAt)}</strong>
            </dd>
          </>
        )}
        {which !== undefined && (
          <>
            <dt>Object</dt>
            <dd>{which}</dd>
          </>
        )}
        {asked !== undefined && (
          <>
            <dt>Asked</dt>
            <dd>{asked}</dd>
          </>
        )}
        <dt>Approval stage</dt>
        <dd>
          <strong>{stage.label}</strong>
          {stage.note !== undefined && (
            <>
              <br />
              {stage.note}
            </>
          )}
        </dd>
        <dt>Action ID</dt>
        <dd>
          <bdi>{visibleText(request.target.Action) || 'Not resolved'}</bdi>
        </dd>
        {details?.kind === 'command' && (
          <>
            <dt>Extension point</dt>
            <dd>
              <bdi>{visibleText(details.point)}</bdi>
            </dd>
            <dt>Declared command label</dt>
            <dd>
              <bdi>{visibleText(details.label)}</bdi>
            </dd>
            <dt>Provider-declared confirmation verb</dt>
            <dd>
              <bdi>{visibleText(details.verb)}</bdi>
            </dd>
            {details.targetLabel !== undefined && (
              <>
                <dt>Context label</dt>
                <dd>
                  <bdi>{visibleText(details.targetLabel)}</bdi>
                </dd>
              </>
            )}
          </>
        )}
        <dt>Request ID</dt>
        <dd>
          <bdi>{visibleText(request.id)}</bdi>
        </dd>
        {request.borrowed !== undefined && (
          <>
            <dt>Plugin that acts</dt>
            <dd>
              <bdi>{visibleText(request.borrowed.asks)}</bdi>{' '}
              <code>
                <bdi>{visibleText(request.borrowed.asksID)}</bdi>
              </code>
            </dd>
            <dt>Owner of the connection</dt>
            <dd>
              <bdi>{visibleText(request.borrowed.owner)}</bdi>{' '}
              <code>
                <bdi>{visibleText(request.borrowed.ownerID)}</bdi>
              </code>
            </dd>
            {request.borrowed.reach !== undefined && request.borrowed.reach.length > 0 && (
              <>
                <dt>{reachLabel(request.effect)} on this connection</dt>
                <dd>
                  <ul aria-label={`${reachLabel(request.effect)} on this connection, all`}>
                    {request.borrowed.reach.map((name, index) => (
                      <li key={index}>
                        <bdi>{visibleText(name)}</bdi>
                      </li>
                    ))}
                  </ul>
                </dd>
              </>
            )}
            {request.stage !== 'action-plan' && (
              <>
                <dt>{request.effect === 'read' ? 'Objects read' : 'Objects changed'}</dt>
                <dd>Unknown: Omniview checks neither which nor how many</dd>
              </>
            )}
          </>
        )}
        <dt>Actor</dt>
        <dd>{isAgent ? 'External agent' : 'You (IDE window, including its plugins)'}</dd>
        <dt>Session</dt>
        <dd>
          <bdi>{visibleText(request.sessionID)}</bdi>
        </dd>
        <dt>Effect</dt>
        <dd>
          {request.providerDeclared
            ? 'Provider-declared hint (unverified): '
            : 'Host classification: '}
          <bdi>{visibleText(request.effect)}</bdi>
        </dd>
        {isAgent && (
          <>
            <dt>Access credential</dt>
            <dd>
              <bdi>{visibleText(request.credentialID)}</bdi>
            </dd>
          </>
        )}
        {request.mcpName && request.mcpName !== request.target.Action && (
          <>
            <dt>Tool ID</dt>
            <dd>
              <bdi>{visibleText(request.mcpName)}</bdi>
            </dd>
          </>
        )}
        {!details &&
          (request.incarnation ||
            (!isAgent && request.stage === 'exact' && request.target.Object)) && (
            <>
              <dt>Incarnation</dt>
              <dd>
                <bdi>{visibleText(request.incarnation) || 'Not pinned'}</bdi>
              </dd>
            </>
          )}
        {request.dependentCounts !== undefined && (
          <>
            <dt>Counted by the graph</dt>
            <dd>
              <Dependents counts={request.dependentCounts} />
            </dd>
          </>
        )}
        {request.linkedEvidence !== undefined && (
          <>
            <dt>Linked resources</dt>
            <dd>
              <Linked evidence={request.linkedEvidence} />
            </dd>
          </>
        )}
        {request.subject && (
          <>
            <dt>Subject</dt>
            <dd>
              <bdi>{visibleText(request.subject.name)}</bdi>
            </dd>
            {request.subject.kind && (
              <>
                <dt>Subject type</dt>
                <dd>
                  <bdi>{visibleText(request.subject.kind)}</bdi>
                </dd>
              </>
            )}
            {request.subject.meta && (
              <>
                <dt>Subject connection</dt>
                <dd>
                  <bdi>{visibleText(request.subject.meta)}</bdi>
                </dd>
              </>
            )}
            {request.subject.scope?.map(({ dimension, value }) => (
              <Fragment key={dimension}>
                <dt>
                  Scope: <bdi>{visibleText(dimension)}</bdi>
                </dt>
                <dd>{value === '' ? <em>Empty value</em> : <bdi>{visibleText(value)}</bdi>}</dd>
              </Fragment>
            ))}
          </>
        )}
        {request.target.Connection && (
          <>
            <dt>Connection ID</dt>
            <dd>
              <bdi>{visibleText(request.target.Connection)}</bdi>
            </dd>
          </>
        )}
        {request.origin && (
          <>
            <dt>Origin</dt>
            <dd>{request.origin.kind === 'rollback' ? 'Rollback' : 'Fix'}</dd>
            <dt>Check</dt>
            <dd>
              <bdi>{visibleText(request.origin.checkID)}</bdi>
            </dd>
            {request.origin.checkVersion && (
              <>
                <dt>Check version</dt>
                <dd>
                  <bdi>{visibleText(request.origin.checkVersion)}</bdi>
                </dd>
              </>
            )}
            <dt>Finding</dt>
            <dd>
              <bdi>{visibleText(request.origin.findingID)}</bdi>
            </dd>
            <dt>Fix</dt>
            <dd>
              <bdi>{visibleText(request.origin.fixID)}</bdi>
            </dd>
            {request.origin.ofRun && (
              <>
                <dt>Rolls back run</dt>
                <dd>
                  <bdi>{visibleText(request.origin.ofRun)}</bdi>
                </dd>
              </>
            )}
            {request.origin.evidenceHash && (
              <>
                <dt>Offer</dt>
                <dd>
                  <bdi>{visibleText(request.origin.evidenceHash)}</bdi>
                </dd>
              </>
            )}
          </>
        )}
      </dl>
      <h2>{details ? 'Access route and action' : 'Target'}</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Target">
        {visibleText(JSON.stringify(request.target, null, 2), true)}
      </pre>
      {details?.kind === 'batch' && (
        <AffectedTargets targets={details.targets} deleting={request.stage === 'resource-delete'} />
      )}
      <h2>Parameters</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Parameters">
        {visibleText(details?.inputJSON ?? request.argumentsJSON, true)}
      </pre>
      <RunsWith parameters={request.parameters ?? request.borrowed?.given} />
      <p>⟦U+…⟧ shows a character by its code point.</p>
      {hasHostProse && hasProse && (
        <section aria-label="Host details">
          <h2>Host details</h2>
          <Prose request={request} isHosts={isHostLines} />
        </section>
      )}
      {((!hasHostProse && hasProse) || hasDisplayNames) && (
        <section aria-label={REQUEST_DETAILS}>
          <h2>{REQUEST_DETAILS}</h2>
          {!hasHostProse && <Prose request={request} isHosts={isHostLines} />}
          {hasDisplayNames && (
            <dl>
              {request.pluginName && (
                <>
                  <dt>Provider name</dt>
                  <dd>
                    <bdi>{visibleText(request.pluginName)}</bdi>
                  </dd>
                </>
              )}
              {request.connectionName && (
                <>
                  <dt>Connection name</dt>
                  <dd>
                    <bdi>{visibleText(request.connectionName)}</bdi>
                  </dd>
                </>
              )}
            </dl>
          )}
        </section>
      )}
    </>
  );
}

/** Whose operation it is: the plugin, as the host's records name it, and the connection. */
export const sourceOf = ({ plugin, where = '' }: EndedOperation): string =>
  [plugin, where]
    .filter((part) => part !== '')
    .map((part) => visibleText(part))
    .join(' · ');
