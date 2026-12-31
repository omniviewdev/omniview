import {
  Badge,
  Button,
  Chip,
  Disclosure,
  Field,
  FormActions,
  Icon,
  Status,
  Text,
  TextInput,
  TooltipHost,
  timeText,
  type IconName,
} from '@omniviewdev/kit';
import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import {
  CONSENT_ALLOW,
  CONSENT_TITLE,
  breakableAfterDots,
  ConsentDetails,
  cut,
  dependentsFact,
  dependentsRollup,
  isolatedText,
  linkedFact,
  linkedRollup,
  PlannedChanges,
  reachLabel,
  stoppedText,
  Titled,
  useAskedText,
  visibleText,
  whichText,
  type Fact,
} from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps, Change, RunContext } from '../../consent-ui/ConsentPage';
import { useSafeFocus } from '../../consent-ui/safeFocus';
import {
  scopeOfTarget,
  type DependentCounts,
  type Scope,
  type ScopePart,
} from '../../consent-ui/NativeArguments';
import styles from './ActionConfirm.module.css';
import type { Fact as HostFact } from '../../consent-ui/ConsentPage';
import { useArmed } from './armed';
import { Tiled } from './Tile';
import { EndOperations } from './EndOperations';
import { useContentHeight } from './contentHeight';
import { worded } from './words';

// A plugin's message, and a parameter's value and name, are cut where they are long, and the cut is said. The whole text is in Details.
const MESSAGE_LIMIT = 300;
const VALUE_LIMIT = 300;
const NAME_LIMIT = 100;
// What divides the host's own message: each line ahead of it stays in the open, and what follows it explains.
const EXPLAINS = '\n\n';
// How many types or scopes a fact names beside its number, and how many parts of a scope have a row. The details name them all.
const NAMED_LIMIT = 2;
const SCOPE_LIMIT = 3;
const REACH_LIMIT = 4;
// The columns that a title of about three lines holds, those that its values share, and the least that one gets.
const TITLE_ROOM = 100;
const TITLE_VALUES_ROOM = 72;
const TITLE_VALUE_LEAST = 16;
// A long id keeps both of its ends, where one differs from the next: two lines of the code face hold as much.
const ID_ENDS = { head: 28, tail: 40 } as const;
// A name over this many characters may not fit two lines. Its start then gives way on the first, and its end, these many characters, stands below it and is never cut.
const NAME_ENDS = { whole: 40, tail: 20 } as const;
// The labels that are the host's own. A plugin's label that reads as one of them says that it is a scope's.
const HOST_LABELS: ReadonlySet<string> = new Set([
  'target',
  'object',
  'connection',
  'connection id',
  'asked by',
  'dependents',
  'linked',
  'plugin',
  'owned by',
  'changes',
  'reads',
  'parameters',
  'file',
  'scope',
  'details',
  'why',
  'stopped',
  'asked',
  'suggested by',
]);
// What a person types when the page has no name to ask for that can be typed. It is the host's own word, by the effect, and never one that a plugin wrote.
const hostVerb = (effect: string) => (effect === 'destructive' ? 'delete' : 'confirm');

function Cutoff({ hidden }: { readonly hidden: number }) {
  return hidden === 0 ? null : (
    <Text variant="caption" tone="muted" data-cut="">{`…${String(hidden)} more characters`}</Text>
  );
}

/** One fact: the label with its glyph, and the value beside it. A row of a group whose heading says what its rows are has no glyph, and its label stands where the others' do. */
function Row({
  icon,
  label,
  children,
}: {
  readonly icon?: IconName;
  readonly label: ReactNode;
  readonly children: ReactNode;
}) {
  return (
    <div className={styles.row}>
      <dt>
        {icon === undefined ? <span className={styles.noGlyph} /> : <Icon name={icon} />}
        {label}
      </dt>
      <dd>{children}</dd>
    </div>
  );
}

/** A value from outside the host, escaped. It is whole in the page, which holds it to two lines so that no one name takes the room of the other facts, and cuts the middle of one that is longer; the details draw it whole. */
function Named({
  text,
  isWhole = false,
}: {
  readonly text: string;
  /** The name of a connection: it may be told from another by any part of it. */
  readonly isWhole?: boolean;
}) {
  const shown = visibleText(text);
  if (isWhole) {
    return <bdi>{shown}</bdi>;
  }

  if (shown.length <= NAME_ENDS.whole) {
    return (
      <span className={styles.clip}>
        <bdi>{shown}</bdi>
      </span>
    );
  }

  // Characters, not code units: a pair is never split.
  const characters = Array.from(shown);
  return (
    <span className={styles.ends}>
      <bdi>{characters.slice(0, -NAME_ENDS.tail).join('')}</bdi>
      <bdi>{characters.slice(-NAME_ENDS.tail).join('')}</bdi>
    </span>
  );
}

/** The id of a connection or a type, which is the host's: an element of its own in the code face, that no name is drawn in. */
function HostId({ id }: { readonly id: string }) {
  const { head, tail } = ID_ENDS;
  return (
    <code className={styles.id}>
      <bdi>
        {visibleText(id.length > head + tail + 1 ? `${id.slice(0, head)}…${id.slice(-tail)}` : id)}
      </bdi>
    </code>
  );
}

/** What is not known says so, with a glyph of its own. */
function Known({ fact: { text, isUnknown } }: { readonly fact: Fact }) {
  return isUnknown ? (
    <span className={styles.unknown}>
      <Icon name="circle-help" />
      {text}
    </span>
  ) : (
    <span className={styles.number}>{text}</span>
  );
}

// The types that the grant lets a borrowed action reach: the first few, and how many more the details name. Each is an element of its own, so that a name with a comma is not read as two.
function Reach({ names }: { readonly names: readonly string[] }) {
  if (names.length === 0) {
    return <Known fact={{ text: 'Unknown', isUnknown: true }} />;
  }

  return (
    <span>
      {names.slice(0, REACH_LIMIT).map((name, at) => {
        const { text, hidden } = cut(name, NAME_LIMIT);
        return (
          <Fragment key={at}>
            {at > 0 && ', '}
            <bdi>{visibleText(text)}</bdi>
            <Cutoff hidden={hidden} />
          </Fragment>
        );
      })}
      {names.length > REACH_LIMIT && ` +${String(names.length - REACH_LIMIT)}`}
    </span>
  );
}

// Of a person's own question, what a plugin's action reaches is a row only where it is known: nothing there was read and failed. The host's own deletion says what it could not learn. The details say both.
function reachOf(
  fact: Fact | undefined,
  isPersonal: boolean,
  isOfPlugin: boolean,
): Fact | undefined {
  if (!isPersonal || fact?.isUnknown !== true) {
    return fact;
  }

  return isOfPlugin ? undefined : { ...fact, text: fact.text.replace(/^Unknown/, 'Not known') };
}

/** A name when it is short enough to be read and typed and is drawn as it is, with no marker for a hidden character, so that what is read is what is typed; empty otherwise. */
const typable = (name = '') =>
  name.length > NAME_LIMIT || visibleText(name) !== name ? '' : name.trim();

/** Text from a check, a plugin or a cluster, drawn as quoted data: escaped, and set apart from the words of the host. It scrolls in a box of its own when it is long, and the box is a Tab stop, so that a keyboard can read the rest. */
function Quote({ text, label }: { readonly text: string; readonly label: string }) {
  return (
    <blockquote
      className={styles.quote}
      role="region"
      data-ov-scroll-region=""
      tabIndex={0}
      aria-label={label}
    >
      <bdi>{visibleText(text)}</bdi>
    </blockquote>
  );
}

// A glyph of East Asia or an emoji is as wide as two others.
const columns = (glyph = '') => (glyph >= '\u1100' ? 2 : 1);
const widthOf = (glyphs: readonly string[]) =>
  glyphs.reduce((sum, glyph) => sum + columns(glyph), 0);

/** Text of at most `room` columns, with its two ends: a path or a version differs at its end. */
function inRoom(text: string, room: number): string {
  const glyphs = Array.from(text);
  if (widthOf(glyphs) <= room) {
    return text;
  }

  // The whole is wider than the room, so each end stops before it meets the other.
  let head = 0;
  for (let width = columns(glyphs[0]); width <= room / 3; width += columns(glyphs[head])) {
    head += 1;
  }

  let tail = glyphs.length;
  for (
    let width = columns(glyphs[tail - 1]);
    width <= room - room / 3 - 1;
    width += columns(glyphs[tail - 1])
  ) {
    tail -= 1;
  }

  return `${glyphs.slice(0, head).join('')}…${glyphs.slice(tail).join('')}`;
}

/**
 * A title of about three lines: its values share the room evenly. It is never clipped, so one that needs more has them. `whole` is each parameter that needs a line of its own:
 * one that was cut, or every one where the words alone are too long.
 */
function titleInRoom(parts: Request['titleParts']) {
  const values = parts?.filter((part) => part.value) ?? [];
  const room = Math.max(
    TITLE_VALUE_LEAST,
    Math.floor(TITLE_VALUES_ROOM / Math.max(1, values.length)),
  );
  const drawn = parts?.map((part) =>
    part.value
      ? { ...part, text: inRoom(visibleText(part.text), room) }
      : { ...part, text: visibleText(part.text) },
  );
  const isTight = widthOf(Array.from(drawn?.map((part) => part.text).join('') ?? '')) > TITLE_ROOM;
  const whole = new Map(
    values
      .filter(
        ({ text, name }) =>
          name !== undefined && (isTight || inRoom(visibleText(text), room) !== visibleText(text)),
      )
      .map((part) => [part.name, part]),
  );
  return { parts: drawn, whole: [...whole.values()] };
}

type Request = ActionConfirmProps['request'];
type Parameters = NonNullable<Request['parameters']>;

const opWord = { add: 'Add', replace: 'Replace', remove: 'Remove' } as const;

function Value({ text }: { readonly text: string | undefined }) {
  return text === undefined ? (
    <Text as="span" tone="muted">
      hidden
    </Text>
  ) : (
    <bdi>{visibleText(text)}</bdi>
  );
}

// The words of a change the run sends, and of a difference of the server's from it, whose two sides are what was asked for and what would be stored.
const sentWords = { ...opWord, before: 'Before', after: 'After' } as const;
const serverWords = {
  add: 'Also adds',
  replace: 'Stores instead',
  remove: 'Would not keep',
  before: 'Asked',
  after: 'Would store',
} as const;
const SERVER_CHANGES = 'Server differences';

function ChangeItem({
  change: { path, op, before, after },
  words,
}: {
  readonly change: Change;
  readonly words: typeof sentWords | typeof serverWords;
}) {
  return (
    <li className={styles.change}>
      <div className={styles.target}>
        <Text variant="caption" tone="muted">
          {words[op]}
        </Text>
        <code className={styles.path}>
          <bdi>{visibleText(path)}</bdi>
        </code>
      </div>
      <dl className={styles.values}>
        {op !== 'add' && (
          <>
            <dt>{words.before}</dt>
            <dd>
              <Value text={before} />
            </dd>
          </>
        )}
        {op !== 'remove' && (
          <>
            <dt>{words.after}</dt>
            <dd>
              <Value text={after} />
            </dd>
          </>
        )}
      </dl>
    </li>
  );
}

// Why a fix or a rollback runs, and what it will change. It is a named section of its own, so that what else a question has to say beside this has a place next to it. The changes come first: they are
// the host's own preview, and they are what the check's sentences, which follow, must not push out of the window. Every string of the check is quoted, never the page's own words, and each long
// one scrolls in a box of its own. A mark says whether the changes were previewed, and the words of the page do not say it again.
function Why({
  context,
  planned,
  told,
}: {
  readonly context: RunContext;
  /** A fact of the question says already that nothing previewed it. */ readonly told: boolean;
  /** A plan lists each object's changes itself. */ readonly planned: boolean;
}) {
  const {
    checkID,
    checkTitle,
    message,
    verification,
    evidence = [],
    changes = [],
    omittedChanges = 0,
    previewedAt,
    unchecked,
    serverChanges = [],
    omittedServerChanges = 0,
    notes = [],
    warnings = [],
  } = context;
  const hasTitle = checkTitle !== undefined && checkTitle !== '';
  const hasID = checkID !== '';
  // An apply has no reason to give: its changes then head the section themselves.
  const hasReason =
    hasTitle || hasID || Boolean(message) || Boolean(verification) || evidence.length > 0;
  return (
    <section className={styles.why} aria-label={hasReason ? 'Why' : 'Changes'}>
      {hasReason && (
        <Text as="h2" variant="title">
          Why
        </Text>
      )}
      {!planned && (
        <div className={styles.changes}>
          <div className={styles.changesHead}>
            <Text as="h3" variant="title">
              {previewedAt === undefined
                ? 'Changes'
                : `Changes (${String(changes.length + omittedChanges)})`}
            </Text>
            {previewedAt === undefined ? (
              <Status role="attention">No preview</Status>
            ) : (
              <span className={styles.preview}>
                {unchecked !== true && <Status role="info">Previewed</Status>}
                {unchecked === true && !told && (
                  <Status role="attention">Not checked by server</Status>
                )}
                <Text variant="caption" tone="muted">
                  <time dateTime={new Date(previewedAt).toISOString()}>
                    {timeText(previewedAt, 'time')}
                  </time>
                </Text>
              </span>
            )}
          </div>
          {changes.length > 0 && (
            <ol className={styles.changeList} aria-label="Changes">
              {changes.map((change, index) => (
                <ChangeItem key={index} change={change} words={sentWords} />
              ))}
            </ol>
          )}
          {omittedChanges > 0 && (
            <Text
              variant="caption"
              tone="muted"
            >{`+${String(omittedChanges)} more not shown`}</Text>
          )}
        </div>
      )}
      {serverChanges.length + omittedServerChanges > 0 && (
        <div className={styles.changes}>
          <Text
            as="h3"
            variant="title"
          >{`${SERVER_CHANGES} (${String(serverChanges.length + omittedServerChanges)})`}</Text>
          {serverChanges.length > 0 && (
            <ol className={styles.changeList} aria-label={SERVER_CHANGES}>
              {serverChanges.map((change, index) => (
                <ChangeItem key={index} change={change} words={serverWords} />
              ))}
            </ol>
          )}
          {omittedServerChanges > 0 && (
            <Text
              variant="caption"
              tone="muted"
            >{`+${String(omittedServerChanges)} more not shown`}</Text>
          )}
        </div>
      )}
      {warnings.length > 0 && (
        <div className={styles.changes}>
          <Text as="h3" variant="title">
            Warnings
          </Text>
          {warnings.map((warning, index) => (
            <Quote key={index} text={warning} label="Warning" />
          ))}
        </div>
      )}
      {notes.length > 0 && (
        <div className={styles.changes}>
          <Text as="h3" variant="title">
            Notes
          </Text>
          <ul aria-label="Notes">
            {notes.map(({ text, source }, index) => (
              <li key={index}>
                {source === 'host' ? (
                  <Text as="span">
                    <bdi>{visibleText(text)}</bdi>
                  </Text>
                ) : (
                  <Quote text={text} label="Check note" />
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      <dl className={styles.facts}>
        {(hasTitle || hasID) && (
          <>
            <dt>Check</dt>
            <dd>
              {hasTitle && <Quote text={checkTitle} label="Check title" />}
              {hasID && (
                <Text variant="caption" tone="muted">
                  <bdi>{visibleText(checkID)}</bdi>
                </Text>
              )}
            </dd>
          </>
        )}
        {message && (
          <>
            <dt>Finding</dt>
            <dd>
              <Quote text={message} label="Finding" />
            </dd>
          </>
        )}
        {evidence.length > 0 && (
          <>
            <dt>Evidence</dt>
            <dd>
              <div
                className={styles.evidenceBox}
                role="region"
                data-ov-scroll-region=""
                tabIndex={0}
                aria-label="Evidence rows"
              >
                <dl className={styles.evidence}>
                  {evidence.map(({ label, value }, index) => (
                    <Fragment key={index}>
                      <dt>
                        <bdi>{visibleText(label)}</bdi>
                      </dt>
                      <dd>
                        <bdi>{visibleText(value)}</bdi>
                      </dd>
                    </Fragment>
                  ))}
                </dl>
              </div>
            </dd>
          </>
        )}
        {verification && (
          <>
            <dt>Verification</dt>
            <dd>
              <Quote text={verification} label="Verification" />
            </dd>
          </>
        )}
      </dl>
    </section>
  );
}

/** Names a number stands for, each a chip of its own so that no name of a plugin's runs into the host's words. */
function Names({
  names,
  all,
}: {
  readonly names: ReadonlyArray<{ readonly text: string; readonly count?: number | undefined }>;
  readonly all: number;
}) {
  const shown = names.slice(0, NAMED_LIMIT);
  return (
    <>
      {shown.map(({ text, count }, index) => (
        <Chip key={index} size="small" tone="neutral" cut="middle" tail={6} count={count}>
          {visibleText(text)}
        </Chip>
      ))}
      {all > shown.length && (
        <Text variant="caption" tone="muted">
          <span className={styles.number}>{`+${String(all - shown.length)}`}</span>
        </Text>
      )}
    </>
  );
}

// What depends on the one target the question is about, as the graph counted it. Why a number is not known, and every type, are in the details. A question about several targets
// carries these with each target, in the details, and says them together here.
function Dependents({ fact, counts }: { readonly fact: Fact; readonly counts: DependentCounts }) {
  const { byType = [], omittedTypes = 0 } = counts;
  // A least number of a type is in the details: beside a name that gives way it could be cut to a smaller one.
  return (
    <Row icon="workflow" label="Dependents">
      <Known fact={fact} />
      <Names
        names={byType.map(({ type, n, atLeast }) => ({
          text: type,
          count: atLeast === true ? undefined : n,
        }))}
        all={byType.length + omittedTypes}
      />
    </Row>
  );
}

/** The label of a part of a scope: the contract's own, unless it reads as one of the host's or has a letter that could be drawn as one. */
function scopeLabel(dimension: string, kind = 'Scope'): string {
  const label = visibleText(dimension);
  // Spaces are collapsed where the label is drawn, so they are collapsed where it is compared.
  return HOST_LABELS.has(label.trim().replace(/\s+/g, ' ').toLowerCase()) || !/^[ -~]*$/.test(label)
    ? `${kind}: ${label}`
    : label.charAt(0).toUpperCase() + label.slice(1);
}

function ScopeValues({ values }: Pick<ScopePart, 'values'>) {
  if (values === 'all') {
    return 'All';
  }

  const [first] = values;
  if (first === undefined) {
    return 'None';
  }

  if (values.length > 1) {
    return (
      <>
        <span className={styles.number}>{values.length}</span>
        <Names
          names={values.map((value) => ({ text: value === '' ? 'Empty' : value }))}
          all={values.length}
        />
      </>
    );
  }

  return first === '' ? <Text tone="muted">Empty</Text> : <Named text={first} />;
}

/** Where the target is, a row for each part of its scope, by the label that its contract gives it. */
function ScopeRows({ parts }: { readonly parts: readonly ScopePart[] | undefined }) {
  if (parts === undefined) {
    return (
      <Row icon="layers" label="Scope">
        <Known fact={{ text: 'Unknown', isUnknown: true }} />
      </Row>
    );
  }

  const hidden = parts.length - SCOPE_LIMIT;
  return (
    <>
      {parts.slice(0, SCOPE_LIMIT).map(({ dimension, values }) => (
        <Row
          key={dimension}
          icon="layers"
          label={<bdi className={styles.line}>{scopeLabel(dimension)}</bdi>}
        >
          <ScopeValues values={values} />
        </Row>
      ))}
      {hidden > 0 && <Row icon="layers" label="Scope">{`+${String(hidden)} more in Details`}</Row>}
    </>
  );
}

/** The scopes of several targets as one: each value of a dimension once. */
function joined(scopes: readonly Scope[]): readonly ScopePart[] {
  const parts = new Map<string, Set<string>>();
  for (const { dimension, value } of scopes.flat()) {
    parts.set(dimension, (parts.get(dimension) ?? new Set()).add(value));
  }

  return [...parts].map(([dimension, values]) => ({ dimension, values: [...values] }));
}

/** The scope of each object of a plan, as the host lists it: `dimension=value`, a part of a scope each. */
const plannedScopes = (
  targets: ReadonlyArray<{ readonly scope?: readonly string[] }>,
): readonly Scope[] =>
  targets.map(({ scope = [] }) =>
    scope.map((entry) => {
      const at = entry.indexOf('=');
      return { dimension: entry.slice(0, at), value: entry.slice(at + 1) };
    }),
  );

// One plugin of a borrowed question. The name is the plugin's own text; the id is the host's and an element of its own, so that no name passes for one.
function Plugin({ name, id }: { readonly name: string; readonly id: string }) {
  return (
    <>
      {name !== '' && (
        <>
          <Named text={name} />{' '}
        </>
      )}
      <code className={styles.path}>
        <bdi>{visibleText(id)}</bdi>
      </code>
    </>
  );
}

// Each parameter is called as its form calls it: by the title its schema gives it, else by the words of its name. The exact name stands beside a title
// that could pass for another: two that read alike, or one with a letter that could be drawn as another.
type Called = Parameters[number] & { readonly label: string; readonly alike: boolean };

// What is written of a parameter's name, and how much of it was cut.
function nameOf({ name, label, alike }: Called) {
  const title = cut(label, NAME_LIMIT);
  const exact = cut(alike && label !== name ? name : '', NAME_LIMIT);
  return {
    title: visibleText(title.text),
    exact: visibleText(exact.text),
    hidden: title.hidden + exact.hidden,
  };
}

// One group of the parameters, each a row as the facts above are: the name in the label's track and the value in its own, so that a title that reads as "name: value" is not taken for one. A title is the
// plugin's: one that reads as a label of the host's says that it is a parameter's. A line feed in a value is drawn as its escape, so that no value passes for a second parameter.
function ParameterRows({
  label,
  parameters,
  whole,
}: {
  readonly label: string;
  readonly parameters: readonly Called[];
  readonly whole: boolean;
}) {
  return (
    <section aria-label={label}>
      <dl className={styles.rows}>
        {parameters.map((parameter) => {
          const { title, exact, hidden } = nameOf(parameter);
          const shown = whole
            ? { text: parameter.value, hidden: 0 }
            : cut(parameter.value, VALUE_LIMIT);
          return (
            <Row
              key={parameter.name}
              label={
                <span className={styles.name}>
                  <bdi>
                    {HOST_LABELS.has(title.trim().replace(/\s+/g, ' ').toLowerCase())
                      ? `Parameter: ${title}`
                      : title}
                  </bdi>
                  {exact !== '' && (
                    <>
                      {' '}
                      <code className={styles.path}>
                        <bdi>{exact}</bdi>
                      </code>
                    </>
                  )}
                </span>
              }
            >
              <span className={styles.value}>
                <bdi>{visibleText(shown.text)}</bdi>
              </span>
              <Cutoff hidden={hidden + shown.hidden} />
              {/* A part of its own, so that no value passes for the host's mark. */}
              {parameter.default === true && (
                <>
                  {' '}
                  <span>
                    <Chip size="small" tone="neutral">
                      default
                    </Chip>
                  </span>
                </>
              )}
            </Row>
          );
        })}
      </dl>
    </section>
  );
}

// The glyph of each row of a question of the host's, by its label.
const FACT_ICONS: Readonly<Record<string, IconName>> = {
  Target: 'box',
  Credential: 'key-round',
  For: 'server',
  'Sends to': 'globe',
  'Until now': 'history',
  'May name an address': 'globe',
  'Other settings': 'settings',
  Address: 'globe',
  Changes: 'git-compare',
  Ends: 'unplug',
  'Asked by': 'user',
  Covers: 'layers',
  Until: 'clock',
  'Used by': 'workflow',
  Plugin: 'blocks',
  Connection: 'server',
  'Shared with': 'link',
  'Made by': 'package',
  Told: 'link',
  'Its connection': 'server',
  'Whose names': 'box',
  'Data source': 'box',
  'Queries sent with': 'sliders-horizontal',
  'Stays shared': 'link',
};

/** One value of a row: an address is whole, and wraps after the dots of its host; a note, a warning and what only explains stand beside it. */
function FactLine({
  label,
  value: { text, was, note = '', help = '', warn = '', address, tile, environment },
}: {
  readonly label: string;
  readonly value: HostFact['values'][number];
}) {
  return (
    <span className={styles.fact}>
      {/* The arrow is the host's, and each side an element of its own: no value writes a change that is not one. */}
      {was !== undefined && (
        <>
          <bdi>{visibleText(was)}</bdi>
          <Icon name="arrow-right" />
          <span className={styles.said}>is now</span>
        </>
      )}
      {address === true ? (
        <span className={styles.path}>
          <bdi>{breakableAfterDots(visibleText(text))}</bdi>
        </span>
      ) : (
        <Tiled tile={tile} environment={environment} name={text}>
          <Text variant={label === 'Target' || label === 'Credential' ? 'title' : 'body'}>
            <bdi>{visibleText(text)}</bdi>
          </Text>
        </Tiled>
      )}
      {note !== '' && (
        <Text variant="caption" tone="muted">
          <bdi>{visibleText(note)}</bdi>
        </Text>
      )}
      {warn !== '' && (
        <Chip size="small" tone="warning">
          {warn}
        </Chip>
      )}
      {help !== '' && <Badge icon="circle-help" label={`About ${label}`} detail={help} />}
    </span>
  );
}

// What an action on a borrowed connection was given. Its descriptor names no object, so this is all the host can say of what it is about.
function Given({
  parameters,
  lent,
  whole,
}: {
  readonly parameters: Parameters;
  readonly lent: boolean;
  readonly whole: boolean;
}) {
  const headingId = useId();
  const labels = parameters.map((parameter) => parameter.label ?? worded(parameter.name));
  // Spaces are collapsed where a title is drawn, so they are collapsed where it is compared.
  const alike = (label: string) => label.trim().replace(/\s+/g, ' ').toLowerCase();
  const often = new Map<string, number>();
  for (const label of labels) {
    often.set(alike(label), (often.get(alike(label)) ?? 0) + 1);
  }

  const called = parameters.map((parameter, at) => ({
    ...parameter,
    label: labels[at],
    alike: (often.get(alike(labels[at])) ?? 0) > 1 || !/^[ -~]*$/.test(labels[at]),
  }));
  const given = called.filter((parameter) => parameter.unset !== true);
  const unset = called.filter((parameter) => parameter.unset === true);
  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}>
        <Text as="h2" variant="title">
          Parameters
        </Text>
      </div>
      {given.length > 0 && (
        <>
          {lent && (
            <Text as="h3" variant="body">
              Given to the action
            </Text>
          )}
          <ParameterRows label="Parameters given" parameters={given} whole={whole} />
        </>
      )}
      {/* Nothing states what these will be: they are named, so that a short list is not read as all there is. Each name is a chip of its own. */}
      {unset.length > 0 && (
        <dl className={styles.rows}>
          <Row label="Not set">
            {/* A box of their own, which wraps: a row holds a number and its names to one line, and no name here gives way. */}
            <span className={styles.chips}>
              {unset.map((parameter) => {
                const { title, exact, hidden } = nameOf(parameter);
                return (
                  <Fragment key={parameter.name}>
                    {' '}
                    <Chip size="small" tone="neutral">
                      {exact === '' ? title : `${title} ${exact}`}
                    </Chip>
                    <Cutoff hidden={hidden} />
                  </Fragment>
                );
              })}
            </span>
          </Row>
        </dl>
      )}
    </section>
  );
}

/** A plugin's message, whole up to MESSAGE_LIMIT characters: it names its dangers, and they are read before the answer. A longer one is cut there, and whole behind More. */
function PluginMessage({
  text,
  isOpen,
  onToggle,
}: {
  readonly text: string;
  readonly isOpen: boolean;
  readonly onToggle: () => void;
}) {
  const head = cut(text, MESSAGE_LIMIT);
  return (
    <>
      <Text as="p">
        <bdi>{visibleText(isOpen || head.hidden === 0 ? text : `${head.text}…`)}</bdi>
      </Text>
      {head.hidden > 0 && (
        <Button variant="ghost" size="compact" aria-expanded={isOpen} onClick={onToggle}>
          {isOpen ? 'Less' : 'More'}
        </Button>
      )}
    </>
  );
}

/** The host's own message: each consequence a line in the open, and what explains them behind a help glyph, whole in Details. */
function Said({ text }: { readonly text: string }) {
  const at = text.indexOf(EXPLAINS);
  const lines = (at < 0 ? text : text.slice(0, at)).split('\n');
  const why = at < 0 ? '' : visibleText(text.slice(at + EXPLAINS.length));
  return lines.map((line, index) => (
    <Text key={index} as="p">
      <bdi>{isolatedText(line, false, breakableAfterDots)}</bdi>
      {why !== '' && index === lines.length - 1 && (
        <>
          {' '}
          <Badge icon="circle-help" label="About this request" detail={why} />
        </>
      )}
    </Text>
  ));
}

// The page is the window: no card, no backdrop, no close control. The native window's own close denies.
export function ActionConfirm({ request, ...rest }: ActionConfirmProps) {
  return request.stage === 'end-operations' ? (
    <EndOperations request={request} {...rest} />
  ) : (
    <Question request={request} {...rest} />
  );
}

function Question({ request, onDecision, refusedNos, onContentHeight }: ActionConfirmProps) {
  const titleId = useId();
  const messageId = useId();
  const factsId = useId();
  const which = whichText(request);
  const askedText = useAskedText(request);
  const reachId = useId();
  const wholeId = useId();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState('');
  // A long message of a plugin is whole or cut.
  const [isMore, setMore] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const typedField = useRef<HTMLDivElement>(null);
  const header = useRef<HTMLElement>(null);
  const scroller = useRef<HTMLDivElement>(null);

  const { isArmed, isHeld } = useArmed(askedText === undefined ? '' : 'asked', refusedNos);
  useContentHeight({ root, header, scroller }, onContentHeight);
  useSafeFocus(
    () =>
      typedField.current?.querySelector('input') ??
      root.current?.querySelector<HTMLElement>('[data-ov-part="cancel"]'),
  );

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        if (!isHeld) {
          onDecision(false);
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [isHeld, onDecision]);

  const { subject, context, pageOf, pageName = '', borrowed, facts = [] } = request;
  // A person asked for it in the app, on a connection of the plugin's own. An agent's question, and one about another plugin's connection, say and ask for more.
  const isPersonal = request.kind === 'window' && borrowed === undefined;
  // The host puts them on one of the two.
  const allParameters = request.parameters ?? borrowed?.given;
  // What was not given is in the details of a person's own question, and not among what was.
  const parameters =
    isPersonal && allParameters !== undefined && allParameters.length > 0
      ? allParameters.filter((parameter) => parameter.unset !== true)
      : allParameters;
  const batch =
    'details' in request && request.details.kind === 'batch' ? request.details : undefined;
  const only = batch?.targets.length === 1 ? batch.targets[0] : undefined;
  const dependentCounts =
    request.dependentCounts ?? only?.evidence?.dependentCounts ?? only?.dependentCounts;
  const dependents = reachOf(
    dependentCounts && dependentsFact(dependentCounts),
    isPersonal,
    request.providerDeclared,
  );
  const dependentsTogether = reachOf(
    batch !== undefined && batch.targets.length > 1
      ? dependentsRollup(
          batch.targets.map((target) => target.evidence?.dependentCounts ?? target.dependentCounts),
        )
      : undefined,
    isPersonal,
    request.providerDeclared,
  );
  const linkedEvidence =
    request.linkedEvidence ?? only?.evidence?.linkedEvidence ?? only?.linkedEvidence;
  const linked = reachOf(
    linkedEvidence && linkedFact(linkedEvidence),
    isPersonal,
    request.providerDeclared,
  );
  const linkedTogether = reachOf(
    batch !== undefined && batch.targets.length > 1
      ? linkedRollup(
          batch.targets.map((target) => target.evidence?.linkedEvidence ?? target.linkedEvidence),
        )
      : undefined,
    isPersonal,
    request.providerDeclared,
  );
  // What the action reaches beyond its target is in the scroller: the header and the footer never push each other out of the window.
  const hasReach =
    dependents !== undefined ||
    dependentsTogether !== undefined ||
    linked !== undefined ||
    linkedTogether !== undefined;
  const action = visibleText(request.target.Action);
  const titled = titleInRoom(request.titleParts);
  const title =
    visibleText(request.title.trim()) || (action === '' ? CONSENT_TITLE : `Run ${action}?`);
  const confirmLabel = visibleText((request.label ?? '').trim()) || CONSENT_ALLOW;
  const isDestructive = request.effect === 'destructive';
  const isAgent = request.kind === 'agent';

  // A question that names no subject (an agent's) is about the target that the host bound to it.
  const isBound = subject === undefined && (request.stage === 'group' || request.stage === 'exact');
  const typeName =
    request.typeTarget === undefined || request.typeTarget.name === ''
      ? request.target.ResourceType
      : request.typeTarget.name;
  // An action of the plugin itself: the plugin is its target, and it has no connection.
  const isOfPlugin =
    request.stage === 'exact' &&
    request.providerDeclared &&
    [request.target.Connection, request.target.ResourceType, request.target.Object].every(
      (part) => part === '',
    );
  const plugin = isOfPlugin
    ? { name: request.pluginName || request.target.Provider, kind: 'Plugin' }
    : undefined;
  const target = (subject ?? plugin)?.name ?? (isBound ? request.target.Object || typeName : '');
  // An agent's object is called by its type too: by its id, as the question binds no name for it.
  const targetKind =
    (subject ?? plugin)?.kind ??
    (!isBound
      ? ''
      : request.typeTarget !== undefined
        ? 'Type'
        : request.target.Object === ''
          ? ''
          : request.target.ResourceType);
  const connection =
    subject?.meta ?? (isBound ? request.connectionName || request.target.Connection : '');
  // An id that stands under a name: of a type that shares its name, and of a plugin, which may call itself anything.
  const pluginID =
    targetKind === 'Plugin' && connection === '' && target !== request.target.Provider
      ? request.target.Provider
      : '';
  const hostID =
    request.typeTarget?.id ??
    (request.stage === 'plugin-install' ? request.target.Object : pluginID);
  const connectionID = request.showConnectionID === true ? request.target.Connection : '';
  // The host's list of several names each object's own place. The target of the question is the first of them alone.
  const several =
    request.stage === 'action-plan' &&
    request.planned.ofHost === true &&
    request.planned.targets.length > 1
      ? request.planned.targets
      : undefined;
  const scope =
    subject?.scopeUnknown === true
      ? undefined
      : subject?.scope !== undefined
        ? joined([subject.scope])
        : several !== undefined
          ? joined(plannedScopes(several))
          : batch !== undefined
            ? joined(batch.targets.map(({ reference }) => reference.address.scope))
            : scopeOfTarget(request.target.Scope)
                // An action on a type names no object: that its scope takes any id is not a fact of a target.
                ?.filter(
                  ({ dimension, values }) =>
                    values !== 'all' || dimension !== request.typeTarget?.idDimension,
                );
  const message = request.message.trim();
  // What a person types before the request can be approved. Of their own question it is the word that the host asks for, and nothing where it asks for none. Of any other destructive one it is the name of its one subject.
  // A name that cannot be typed as it is drawn gives way to a word of the host's own, never one that a plugin wrote: a batch has no one name, and a question with no subject (an agent's) has none to ask for.
  const isBatch = batch !== undefined && batch.targets.length > 1;
  const asked = isPersonal || isBatch ? request.typedName : subject?.name;
  const phrase =
    isPersonal && asked === undefined
      ? undefined
      : isPersonal || isDestructive
        ? typable(asked) || hostVerb(request.effect)
        : undefined;
  const isTyped = phrase === undefined || typed.normalize('NFC').trim() === phrase.normalize('NFC');

  // A delete asked again says what changed since the yes: that is read before the facts, in the smallest window too. Every other message follows the facts, so
  // that no message, whoever writes it, ever pushes one of them out of view. A delete's words are the host's.
  const changedFirst = request.stage === 'resource-delete';
  const said = message !== '' && (
    <div
      id={messageId}
      className={styles.message}
      data-lines={request.providerDeclared ? undefined : ''}
    >
      {request.providerDeclared ? (
        <PluginMessage
          text={message}
          isOpen={isMore}
          onToggle={() => {
            setMore(!isMore);
          }}
        />
      ) : // What changed since a deletion was asked names what a plugin named: no line of it is the host's to give away.
      changedFirst ? (
        <Text as="p">
          <bdi>{visibleText(message)}</bdi>
        </Text>
      ) : (
        <Said text={message} />
      )}
    </div>
  );

  return (
    <div
      ref={root}
      className={styles.root}
      data-ov-inset=""
      data-ov-area="content"
      role="alertdialog"
      aria-labelledby={titleId}
      aria-describedby={[
        factsId,
        hasReach && reachId,
        message !== '' && messageId,
        titled.whole.length > 0 && wholeId,
      ]
        .filter(Boolean)
        .join(' ')}
    >
      <header
        ref={header}
        className={styles.header}
        role="group"
        aria-label="Question"
        data-ov-scroll-region=""
      >
        {/* A title about settings says where they send, at its end: it is never cut. */}
        <div
          id={titleId}
          className={styles.title}
          data-parts={titled.parts === undefined ? undefined : ''}
          data-whole={request.stage === 'settings' && !request.providerDeclared ? '' : undefined}
        >
          <Text as="h1" variant="heading">
            {titled.parts === undefined &&
            !request.providerDeclared &&
            request.title.trim() !== '' ? (
              <bdi>{isolatedText(request.title.trim())}</bdi>
            ) : (
              <Titled title={title} parts={titled.parts} unseen={styles.said} />
            )}
          </Text>
        </div>
        <dl id={factsId} className={styles.rows}>
          {request.stoppedAt !== undefined && (
            <Row icon="circle-help" label="Stopped">
              {stoppedText(request.stoppedAt)}
            </Row>
          )}
          {askedText !== undefined && (
            <Row icon="clock" label="Asked">
              {askedText}
            </Row>
          )}
          {borrowed !== undefined ? (
            <>
              <Row icon="blocks" label="Plugin">
                <Plugin name={borrowed.asks} id={borrowed.asksID} />
              </Row>
              {/* Which objects a borrowed action touches, and how many, nothing bounds. */}
              <Row icon="target" label={reachLabel(request.effect)}>
                <Reach names={borrowed.reach ?? []} />
                <span className={styles.line}>
                  <Text variant="caption" tone="muted">
                    On this connection
                  </Text>
                </span>
              </Row>
            </>
          ) : (
            target !== '' && (
              <Row icon="box" label="Target">
                <Tiled
                  tile={targetKind === 'Connection' ? request.connectionTile : undefined}
                  environment={
                    targetKind === 'Connection' ? request.connectionEnvironment : undefined
                  }
                  name={target}
                >
                  <Text variant="title">
                    <Named text={target} isWhole={targetKind === 'Connection'} />
                  </Text>
                </Tiled>
                {targetKind !== '' && (
                  <span className={styles.line}>
                    <Text variant="caption" tone="muted">
                      <bdi>{visibleText(targetKind)}</bdi>
                    </Text>
                  </span>
                )}
                {which !== undefined && (
                  <span className={styles.line}>
                    <Text variant="caption" tone="muted">
                      {which}
                    </Text>
                  </span>
                )}
                {hostID !== '' && <HostId id={hostID} />}
              </Row>
            )
          )}
          {connection !== '' && (
            <Row
              {...(request.stage === 'plugin-install'
                ? { icon: 'package', label: 'File' }
                : { icon: 'server', label: 'Connection' })}
            >
              <Tiled
                tile={request.connectionTile}
                environment={request.connectionEnvironment}
                name={connection}
              >
                {connection === connectionID ? (
                  <HostId id={connectionID} />
                ) : (
                  <Named text={connection} isWhole />
                )}
              </Tiled>
              {connection !== connectionID && connectionID !== '' && <HostId id={connectionID} />}
            </Row>
          )}
          {isOfPlugin && (
            <Row icon="server" label="Connection">
              None
            </Row>
          )}
          <ScopeRows parts={scope} />
          {context?.suggestedBy !== undefined && (
            <Row icon="blocks" label="Suggested by">
              <Plugin name={context.suggestedBy.name} id={context.suggestedBy.id} />
            </Row>
          )}
          {borrowed !== undefined && (
            <Row icon="blocks" label="Owned by">
              <Plugin name={borrowed.owner} id={borrowed.ownerID} />
            </Row>
          )}
          {facts.map(({ label, values }) => (
            <Row key={label} icon={FACT_ICONS[label] ?? 'info'} label={label}>
              {values.map((value, at) => (
                <FactLine key={at} label={label} value={value} />
              ))}
            </Row>
          ))}
          {!facts.some((fact) => fact.label === 'Asked by') && (
            <Row icon="user" label="Asked by">
              {isAgent ? (
                <Chip tone="warning">External agent</Chip>
              ) : pageOf === undefined ? (
                'IDE window'
              ) : (
                <>
                  <Chip tone="warning">Plugin page</Chip>
                  <Plugin name={pageName} id={pageOf} />
                </>
              )}
            </Row>
          )}
          {request.stage !== 'action-plan' &&
            (allParameters ?? (borrowed === undefined ? undefined : []))?.length === 0 && (
              <Row icon="sliders-horizontal" label="Parameters">
                None
              </Row>
            )}
        </dl>
      </header>
      <div
        ref={scroller}
        className={styles.scroll}
        data-ov-scrolls="body"
        role="region"
        data-ov-scroll-region=""
        aria-label="Question details"
        tabIndex={
          open ||
          message !== '' ||
          titled.whole.length > 0 ||
          parameters !== undefined ||
          context !== undefined ||
          hasReach ||
          request.stage === 'action-plan'
            ? 0
            : undefined
        }
      >
        {changedFirst && said}
        {hasReach && (
          <dl id={reachId} className={styles.reach}>
            {dependentCounts !== undefined && dependents !== undefined && (
              <Dependents fact={dependents} counts={dependentCounts} />
            )}
            {dependentsTogether !== undefined && (
              <Row icon="workflow" label="Dependents">
                <Known fact={dependentsTogether} />
              </Row>
            )}
            {linked !== undefined && (
              <Row icon="link" label="Linked">
                <Known fact={linked} />
              </Row>
            )}
            {linkedTogether !== undefined && (
              <Row icon="link" label="Linked">
                <Known fact={linkedTogether} />
              </Row>
            )}
          </dl>
        )}
        {!changedFirst && said}
        {titled.whole.length > 0 && (
          <dl id={wholeId} className={styles.reach}>
            {titled.whole.map(({ text, name = '' }) => (
              <Row
                key={name}
                icon="sliders-horizontal"
                label={<bdi className={styles.line}>{scopeLabel(name, 'Parameter')}</bdi>}
              >
                <Quote text={text} label={name} />
              </Row>
            ))}
          </dl>
        )}
        {/* A value that another plugin's check made is shown whole: it is what the person says yes to. */}
        {parameters !== undefined && parameters.length > 0 && (
          <Given
            parameters={parameters}
            lent={borrowed !== undefined}
            whole={context?.suggestedBy !== undefined}
          />
        )}
        {context !== undefined && (
          <Why
            context={context}
            planned={request.stage === 'action-plan'}
            told={facts.some((fact) => fact.label === 'Not told')}
          />
        )}
        {request.stage === 'action-plan' && (
          <div className={styles.planned}>
            <PlannedChanges
              planned={request.planned}
              plugin={[borrowed?.asks, borrowed?.asksID].find(Boolean) ?? ''}
            />
          </div>
        )}
        <Disclosure title="Details" open={open} onOpenChange={setOpen}>
          <div className={styles.details}>
            <ConsentDetails request={request} plan={false} />
          </div>
        </Disclosure>
      </div>
      <footer className={styles.footer}>
        {phrase !== undefined && (
          <div ref={typedField} className={styles.typed}>
            <Field label={`Type ${phrase} to confirm`} layout="stacked">
              <TextInput mono autoFocus value={typed} onValueChange={setTyped} />
            </Field>
          </div>
        )}
        <FormActions
          cancel={{
            label: 'Cancel',
            disabledReason: isHeld ? 'Wait a moment to enable Cancel' : undefined,
            onSelect: () => {
              onDecision(false);
            },
          }}
          primary={{
            label: confirmLabel,
            // The command does nothing until it is armed and the phrase is typed, whatever the kit's own guard does, and Enter in the field is not a way to press it.
            onSelect: () => {
              if (isArmed && isTyped) {
                onDecision(true);
              }
            },
            disabledReason: !isArmed
              ? `Wait a moment to enable ${confirmLabel}`
              : isTyped
                ? undefined
                : `Type ${phrase ?? ''} to enable ${confirmLabel}`,
          }}
          tone={isDestructive ? 'danger' : 'neutral'}
          // Every question starts on the safe answer, and where a phrase is to be typed the focus starts on its field.
          autoFocus={phrase === undefined ? 'cancel' : undefined}
        />
      </footer>
      <TooltipHost />
    </div>
  );
}
