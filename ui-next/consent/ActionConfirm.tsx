import { Chip, Disclosure, Field, FormActions, MissingValue, Status, Text, TextInput, formatTime } from '@omniviewdev/kit';
import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { CHANGES_UNCHECKED, CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails, cut, DEPENDENTS_ADVISORY, DependentTypes, dependentsRollup, dependentsSummary, LinkedList, linkedRollup, linkedSummary, visibleText, type Cut } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps, Change, RunContext } from '../../consent-ui/ConsentPage';
import type { DependentCounts, LinkedEvidence } from '../../consent-ui/NativeArguments';
import styles from './ActionConfirm.module.css';

// The header and the footer are the parts of the page that do not scroll, and the command that approves is in the footer. What a plugin writes in the header of a question
// that names its subject is cut where it would push that command out of the window, and the cut is said. The whole text is in Details.
const TITLE_LIMIT = 120;
const MESSAGE_LIMIT = 300;
const NAME_LIMIT = 100;
const KIND_LIMIT = 48;
const META_LIMIT = 72;
// The command that approves does nothing for this long after the page is first drawn: an Enter or a click that was already on its way when the window appeared lands on a command that is not armed yet.
const ARMING_MS = 500;
// What a person types when the page has no name of the subject to ask for. It is the host's own word, by the effect, and never one that a plugin wrote.
const hostVerb = (effect: string) => (effect === 'destructive' ? 'delete' : 'confirm');

function Cutoff({ hidden }: { readonly hidden: number }) {
  return hidden === 0 ? null : <Text variant="caption" tone="muted" data-cut="">{`…${String(hidden)} more characters`}</Text>;
}

/** Text from a check, a plugin or a cluster, drawn as quoted data: escaped, and set apart from the words of the host. It scrolls in a box of its own when it is long, and the box is a Tab stop, so that a keyboard can read the rest. */
function Quote({ text, label }: { readonly text: string; readonly label: string }) {
  return <blockquote className={styles.quote} role="region" data-ov-scroll-region="" tabIndex={0} aria-label={label}><bdi>{visibleText(text)}</bdi></blockquote>;
}

const opWord = { add: 'Add', replace: 'Replace', remove: 'Remove' } as const;

function Value({ text }: { readonly text: string | undefined }) {
  return text === undefined ? <MissingValue name="Value withheld" /> : <bdi>{visibleText(text)}</bdi>;
}

// The words of a change the run sends, and of a difference of the server's from it, whose two sides are what was asked for and what would be stored.
const sentWords = { ...opWord, before: 'Before', after: 'After' } as const;
const serverWords = { add: 'Also adds', replace: 'Stores instead', remove: 'Would not keep', before: 'You asked for', after: 'Server would store' } as const;
const SERVER_CHANGES = 'The server would also change, or would not keep';

function ChangeItem({ change: { path, op, before, after }, words }: { readonly change: Change; readonly words: typeof sentWords | typeof serverWords }) {
  return (
    <li className={styles.change}>
      <div className={styles.target}>
        <Text variant="caption" tone="muted">{words[op]}</Text>
        <code className={styles.path}><bdi>{visibleText(path)}</bdi></code>
      </div>
      <dl className={styles.values}>
        {op !== 'add' && <>
          <dt>{words.before}</dt>
          <dd><Value text={before} /></dd>
        </>}
        {op !== 'remove' && <>
          <dt>{words.after}</dt>
          <dd><Value text={after} /></dd>
        </>}
      </dl>
    </li>
  );
}

// Why a fix or a rollback runs, and what it will change. It is a named section of its own, so that what else a question has to say beside this has a place next to it. The changes come first: they are
// the host's own preview, and they are what the check's sentences, which follow, must not push out of the window. Every string of the check is quoted, never the page's own words, and each long
// one scrolls in a box of its own. A mark says whether the changes were previewed, and the words of the page do not say it again.
function Why({ context }: { readonly context: RunContext }) {
  const { checkID, checkTitle, message, verification, evidence = [], changes = [], omittedChanges = 0, previewedAt, unchecked, serverChanges = [], omittedServerChanges = 0, notes = [], warnings = [] } = context;
  const hasTitle = checkTitle !== undefined && checkTitle !== '';
  const hasID = checkID !== '';
  return (
    <section className={styles.why} aria-label="Why">
      <Text as="h2" variant="title">Why</Text>
      <div className={styles.changes}>
        <div className={styles.changesHead}>
          <Text as="h3" variant="title">{previewedAt === undefined ? 'Changes' : `Changes (${String(changes.length + omittedChanges)})`}</Text>
          {previewedAt === undefined ? <Status role="attention">No preview</Status> : (
            <span className={styles.preview}>
              {unchecked === true ? <Status role="attention">Not checked</Status> : <Status role="info">Previewed</Status>}
              <Text variant="caption" tone="muted"><time dateTime={new Date(previewedAt).toISOString()}>{formatTime(previewedAt, 'time')}</time></Text>
            </span>
          )}
        </div>
        {unchecked === true && <Text as="p" variant="caption">{CHANGES_UNCHECKED}</Text>}
        {changes.length > 0 && <ol className={styles.changeList} aria-label="Changes">
          {changes.map((change, index) => <ChangeItem key={index} change={change} words={sentWords} />)}
        </ol>}
        {omittedChanges > 0 && <Text variant="caption" tone="muted">{`+${String(omittedChanges)} more not shown`}</Text>}
      </div>
      {serverChanges.length + omittedServerChanges > 0 && <div className={styles.changes}>
        <Text as="h3" variant="title">{`${SERVER_CHANGES} (${String(serverChanges.length + omittedServerChanges)})`}</Text>
        {serverChanges.length > 0 && <ol className={styles.changeList} aria-label={SERVER_CHANGES}>
          {serverChanges.map((change, index) => <ChangeItem key={index} change={change} words={serverWords} />)}
        </ol>}
        {omittedServerChanges > 0 && <Text variant="caption" tone="muted">{`+${String(omittedServerChanges)} more not shown`}</Text>}
      </div>}
      {warnings.length > 0 && <div className={styles.changes}>
        <Text as="h3" variant="title">Warnings</Text>
        {warnings.map((warning, index) => <Quote key={index} text={warning} label="Warning" />)}
      </div>}
      {notes.length > 0 && <div className={styles.changes}>
        <Text as="h3" variant="title">Notes</Text>
        <ul aria-label="Notes">
          {notes.map(({ text, source }, index) => (
            <li key={index}>{source === 'host' ? <Text as="span"><bdi>{visibleText(text)}</bdi></Text> : <Quote text={text} label="Check note" />}</li>
          ))}
        </ul>
      </div>}
      <dl className={styles.facts}>
        {(hasTitle || hasID) && <>
          <dt>Check</dt>
          <dd>
            {hasTitle && <Quote text={checkTitle} label="Check title" />}
            {hasID && <Text variant="caption" tone="muted"><bdi>{visibleText(checkID)}</bdi></Text>}
          </dd>
        </>}
        {message && <>
          <dt>Finding</dt>
          <dd><Quote text={message} label="Finding" /></dd>
        </>}
        {evidence.length > 0 && <>
          <dt>Evidence</dt>
          <dd>
            <div className={styles.evidenceBox} role="region" data-ov-scroll-region="" tabIndex={0} aria-label="Evidence rows">
              <dl className={styles.evidence}>
                {evidence.map(({ label, value }, index) => (
                  <Fragment key={index}>
                    <dt><bdi>{visibleText(label)}</bdi></dt>
                    <dd><bdi>{visibleText(value)}</bdi></dd>
                  </Fragment>
                ))}
              </dl>
            </div>
          </dd>
        </>}
        {verification && <>
          <dt>Verification</dt>
          <dd><Quote text={verification} label="Verification" /></dd>
        </>}
      </dl>
    </section>
  );
}

// What depends on the one target the question is about, as the graph counted it. The sentence is the host's own and says so when the graph gave no count or did not read everything; the type names
// are a plugin's, so they are quoted. A question about several targets carries its counts with each target, in the details.
function Dependents({ counts }: { readonly counts: DependentCounts }) {
  const headingId = useId();
  const hasTypes = (counts.byType?.length ?? 0) + (counts.omittedTypes ?? 0) > 0;
  const mark = counts.total === undefined ? 'Not counted' : counts.partial === true ? 'Partly counted' : undefined;
  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}><Text as="h2" variant="title">Dependents</Text></div>
      <div className={styles.changesHead}>
        <Text as="p">{dependentsSummary(counts)}</Text>
        {mark !== undefined && <Status role="attention">{mark}</Status>}
      </div>
      {hasTypes && <blockquote className={styles.quote} role="region" data-ov-scroll-region="" tabIndex={0} aria-label="Dependents by type"><DependentTypes counts={counts} labelled={false} /></blockquote>}
      {counts.total !== undefined && <Text as="p" variant="caption" tone="muted">{DEPENDENTS_ADVISORY}</Text>}
    </section>
  );
}

// What the counts of several targets say together, in the host's words and ahead of the details: how many have dependents and how many were not counted in full. The count of each is in the details.
function DependentsRollup({ counts }: { readonly counts: ReadonlyArray<DependentCounts | undefined> }) {
  const headingId = useId();
  const text = dependentsRollup(counts);
  if (text === undefined) {
    return null;
  }

  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}><Text as="h2" variant="title">Dependents</Text></div>
      <Text as="p">{text}</Text>
      <Text as="p" variant="caption" tone="muted">{DEPENDENTS_ADVISORY}</Text>
    </section>
  );
}

// What keys link to the one target the question is about. The sentence is the host's own and never says "nothing" of what was not read; the list is a plugin's words, so it is quoted. A question about several targets carries them with each
// target, in the details.
function Linked({ evidence }: { readonly evidence: LinkedEvidence }) {
  const headingId = useId();
  const listed = (evidence.items?.length ?? 0) + (evidence.omitted ?? 0) > 0;
  const mark = evidence.reason !== undefined ? 'Not checked' : evidence.partial === true ? 'Partly read' : undefined;
  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}><Text as="h2" variant="title">Linked resources</Text></div>
      <div className={styles.changesHead}>
        <Text as="p">{linkedSummary(evidence)}</Text>
        {mark !== undefined && <Status role="attention">{mark}</Status>}
      </div>
      {listed && <blockquote className={`${styles.quote ?? ''} ${styles.linked ?? ''}`} role="region" data-ov-scroll-region="" tabIndex={0} aria-label="Linked resource list"><LinkedList evidence={evidence} labelled={false} nameLimit={NAME_LIMIT} /></blockquote>}
    </section>
  );
}

// What keys link to several targets, said together and ahead of the details. The list of each is in the details.
function LinkedRollup({ text }: { readonly text: string }) {
  const headingId = useId();
  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}><Text as="h2" variant="title">Linked resources</Text></div>
      <Text as="p">{text}</Text>
    </section>
  );
}

// One plugin of a borrowed question. The name is the plugin's own text, cut where it is long; the id is the host's and an element of its own, so that no name passes for one.
function Plugin({ name, id }: { readonly name: string; readonly id: string }) {
  const named = cut(name, NAME_LIMIT);
  return (
    <>
      {named.text !== '' && <><bdi>{visibleText(named.text)}</bdi><Cutoff hidden={named.hidden} />{' '}</>}
      <code className={styles.path}><bdi>{visibleText(id)}</bdi></code>
    </>
  );
}

type Borrowed = NonNullable<ActionConfirmProps['request']['borrowed']>;
type Parameters = NonNullable<Borrowed['given']>;

// One group of the parameters. Each parameter is one line: a line feed in a value is drawn as its escape, so that no value passes for a second parameter.
function ParameterList({ label, parameters }: { readonly label: string; readonly parameters: Parameters }) {
  return (
    <blockquote className={styles.quote} role="region" data-ov-scroll-region="" tabIndex={0} aria-label={label}>
      <ul className={styles.given}>
        {parameters.map(({ name, value }) => {
          const named = cut(name, NAME_LIMIT);
          const shown = cut(value, MESSAGE_LIMIT);
          return (
            <li key={name}>
              <code className={styles.path}><bdi>{visibleText(named.text)}</bdi></code>: <bdi>{visibleText(shown.text)}</bdi>
              <Cutoff hidden={named.hidden + shown.hidden} />
            </li>
          );
        })}
      </ul>
    </blockquote>
  );
}

// The object that parameters were filled from, named whichever of its facts they took.
function FilledObject({ object }: { readonly object: NonNullable<Borrowed['object']> }) {
  const kind = cut(object.kind, KIND_LIMIT);
  const id = cut(object.id, MESSAGE_LIMIT);
  return (
    <div role="group" aria-label="Object">
      <Text as="p">
        Object: <bdi>{visibleText(kind.text)}</bdi><Cutoff hidden={kind.hidden} />{' '}
        <code className={styles.path}><bdi>{visibleText(id.text)}</bdi></code><Cutoff hidden={id.hidden} />
        {object.scope?.map(entry => {
          const shown = cut(entry, MESSAGE_LIMIT);
          return <Fragment key={entry}>, <code className={styles.path}><bdi>{visibleText(shown.text)}</bdi></code><Cutoff hidden={shown.hidden} /></Fragment>;
        })}
      </Text>
    </div>
  );
}

// What an action on a borrowed connection was given. Its descriptor names no object, so this is all the host can say of what it is about.
// What the host filled stands under a heading of its own, apart from the rest: no value given to the action can pass for one of them.
function Given({ verb, object, parameters }: { readonly verb: string; readonly object: Borrowed['object']; readonly parameters: Parameters }) {
  const headingId = useId();
  const unchecked = `Omniview does not check which objects the action ${verb}, or how many.`;
  const taken = parameters.filter(parameter => parameter.filled);
  const given = parameters.filter(parameter => !parameter.filled);
  return (
    <section className={styles.why} aria-labelledby={headingId}>
      <div id={headingId}><Text as="h2" variant="title">Parameters</Text></div>
      {object !== undefined && <FilledObject object={object} />}
      <Text as="p">{parameters.length === 0 ? `${unchecked} It was given no parameters.` : `${unchecked} This is all that it was given:`}</Text>
      {taken.length > 0 && <>
        <Text as="h3" variant="body">Taken by Omniview from the object</Text>
        <ParameterList label="Parameters taken from the object" parameters={taken} />
      </>}
      {given.length > 0 && <>
        <Text as="h3" variant="body">Given to the action</Text>
        <ParameterList label="Parameters given" parameters={given} />
      </>}
    </section>
  );
}

// The page is the window: no card, no backdrop, no close control. The native window's own close denies.
export function ActionConfirm({ request, onDecision, onContentHeight }: ActionConfirmProps) {
  const titleId = useId();
  const messageId = useId();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState('');
  const root = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);

  // The window is as tall as this page's content. The scroller takes whatever the header and footer leave, so the
  // content's height is the page's own height less the scroller's slack: more than the viewport when the details do
  // not fit, less when they do. It is read after every commit that can change it, and again once fonts are in, as
  // they change where lines break. The content is everything in the scroller, from the top of its first element to the bottom of its last.
  useLayoutEffect(() => {
    const frame = root.current;
    const area = scroller.current;
    const first = area?.firstElementChild;
    const last = area?.lastElementChild;
    if (frame === null || area === null || !first || !last || !onContentHeight) {
      return undefined;
    }

    let isCurrent = true;
    const report = () => {
      const height = Math.ceil(frame.clientHeight - area.clientHeight + last.getBoundingClientRect().bottom - first.getBoundingClientRect().top);
      // Without a layout there is nothing to say.
      if (isCurrent && height > 0) {
        onContentHeight(height);
      }
    };

    report();
    void document.fonts?.ready.then(report);

    return () => {
      isCurrent = false;
    };
  }, [open, onContentHeight]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        onDecision(false);
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [onDecision]);

  // The command that approves is armed once, a moment after the page is first drawn.
  const [isArmed, setArmed] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => {
      setArmed(true);
    }, ARMING_MS);
    return () => {
      clearTimeout(timer);
    };
  }, []);

  const { subject, origin, context, pageOf, borrowed } = request;
  const verb = request.effect === 'read' ? 'reads' : 'changes';
  // The plugin whose page asked, as text: its id is the host's, and still shown escaped and cut.
  const page = pageOf === undefined ? undefined : cut(pageOf, KIND_LIMIT);
  const batch = 'details' in request && request.details.kind === 'batch' ? request.details : undefined;
  const only = batch?.targets.length === 1 ? batch.targets[0] : undefined;
  const dependentCounts = request.dependentCounts ?? only?.evidence?.dependentCounts ?? only?.dependentCounts;
  const rolled = batch !== undefined && batch.targets.length > 1 ? batch.targets.map(target => target.evidence?.dependentCounts ?? target.dependentCounts) : undefined;
  const linkedEvidence = request.linkedEvidence ?? only?.evidence?.linkedEvidence ?? only?.linkedEvidence;
  const linkedTogether = batch !== undefined && batch.targets.length > 1 ? linkedRollup(batch.targets.map(target => target.evidence?.linkedEvidence ?? target.linkedEvidence)) : undefined;
  const isExplained = subject !== undefined || origin !== undefined || context !== undefined;
  // A question the host explains is cut where it is long. One that it does not is drawn as it always was.
  const limited = (text: string, limit: number): Cut => (isExplained ? cut(text, limit) : { text, hidden: 0 });
  const action = visibleText(request.target.Action);
  const titled = limited(request.title.trim(), TITLE_LIMIT);
  const messaged = limited(request.message.trim(), MESSAGE_LIMIT);
  const title = visibleText(titled.text) || (action === '' ? CONSENT_TITLE : `Run ${action}?`);
  const message = visibleText(messaged.text) || CONSENT_MESSAGE;
  const confirmLabel = visibleText((request.label ?? '').trim()) || CONSENT_ALLOW;
  const isDestructive = request.effect === 'destructive';
  const isAgent = request.kind === 'agent';

  const named = subject === undefined ? undefined : cut(subject.name, NAME_LIMIT);
  // The kind and the connection are cut apart, so that a long kind never takes the place of the connection: which connection it is on is the part of the line that is asked for.
  const kind = subject === undefined ? undefined : cut(subject.kind, KIND_LIMIT);
  const meta = subject === undefined ? undefined : cut(subject.meta, META_LIMIT);
  const kindLine = kind === undefined || meta === undefined ? '' : [kind.text, meta.text].filter(part => part !== '').join(' · ');
  // What a person types before a destructive request can be approved: the name of its one subject, when the page draws that name whole and as it is, with no marker for a hidden character, so that what is read is what is
  // typed. Otherwise it is a word of the host's own, never one that a plugin wrote: a batch has no one name, a name that is cut or marked cannot be typed, and a question with no subject (an agent's) has none to ask for.
  const isBatch = 'details' in request && request.details.kind === 'batch' && request.details.targets.length > 1;
  const name = named === undefined || named.hidden > 0 || visibleText(named.text) !== named.text ? '' : named.text.trim();
  const phrase = !isDestructive ? undefined : !isBatch && name !== '' ? name : hostVerb(request.effect);
  const isTyped = phrase === undefined || typed.normalize('NFC').trim() === phrase.normalize('NFC');

  return (
    <div ref={root} className={styles.root} role="alertdialog" aria-labelledby={titleId} aria-describedby={messageId}>
      <header className={styles.header}>
        <div id={titleId} className={styles.title}>
          <Text as="h1" variant="heading"><bdi>{title}</bdi></Text>
          <Cutoff hidden={titled.hidden} />
        </div>
        {subject !== undefined && named !== undefined && kind !== undefined && meta !== undefined && (
          <div className={styles.subject} role="group" aria-label="Subject">
            <div className={styles.identity}>
              <Text variant="title"><bdi>{visibleText(named.text)}</bdi></Text>
              <Cutoff hidden={named.hidden} />
              {kindLine !== '' && <Text variant="caption" tone="muted"><bdi>{visibleText(kindLine)}</bdi></Text>}
              <Cutoff hidden={kind.hidden + meta.hidden} />
            </div>
            <div className={styles.asks}>
              <Chip tone={isAgent || page !== undefined ? 'warning' : 'neutral'} icon={isAgent || page !== undefined ? 'plug' : 'user'}>
                {isAgent ? 'External agent' : page !== undefined ? 'Plugin page' : 'IDE window'}
              </Chip>
            </div>
          </div>
        )}
        <div id={messageId} className={styles.message}>
          <Text as="p"><bdi>{message}</bdi></Text>
          <Cutoff hidden={messaged.hidden} />
          {isAgent && subject === undefined && <Text as="p" variant="caption" tone="muted">Requested by an external agent.</Text>}
          {borrowed !== undefined && (
            <div role="group" aria-label="Plugins">
              <Text as="p"><Plugin name={borrowed.asks} id={borrowed.asksID} /> {verb} something through the connection <bdi>{visibleText(named?.text ?? '')}</bdi> of <Plugin name={borrowed.owner} id={borrowed.ownerID} />.</Text>
            </div>
          )}
          {page !== undefined && (
            <div role="group" aria-label="Asked by">
              <Text as="p" variant="caption" tone="muted">A page of <bdi>{visibleText(page.text)}</bdi> asks.</Text>
              <Cutoff hidden={page.hidden} />
            </div>
          )}
        </div>
      </header>
      <div ref={scroller} className={styles.scroll} role="region" data-ov-scroll-region="" aria-label="Question details" tabIndex={open || borrowed !== undefined || context !== undefined || dependentCounts !== undefined || linkedEvidence !== undefined || linkedTogether !== undefined || rolled !== undefined ? 0 : undefined}>
        {borrowed !== undefined && <Given verb={verb} object={borrowed.object} parameters={borrowed.given ?? []} />}
        {dependentCounts !== undefined && <Dependents counts={dependentCounts} />}
        {rolled !== undefined && <DependentsRollup counts={rolled} />}
        {linkedEvidence !== undefined && <Linked evidence={linkedEvidence} />}
        {linkedTogether !== undefined && <LinkedRollup text={linkedTogether} />}
        {context !== undefined && <Why context={context} />}
        <Disclosure title="Details" open={open} onOpenChange={setOpen}>
          <div className={styles.details}>
            <ConsentDetails request={request} />
          </div>
        </Disclosure>
      </div>
      <footer className={styles.footer}>
        {phrase !== undefined && (
          <div className={styles.typed}>
            <Field label={`Type ${phrase} to confirm`} layout="stacked">
              <TextInput mono autoFocus value={typed} onValueChange={setTyped} />
            </Field>
          </div>
        )}
        <FormActions
          cancel={{ label: 'Cancel', onSelect: () => {
            onDecision(false); 
          } }}
          primary={{
            label: confirmLabel,
            // The command does nothing until it is armed and the phrase is typed, whatever the kit's own guard does, and Enter in the field is not a way to press it.
            onSelect: () => {
              if (isArmed && isTyped) {
                onDecision(true);
              }
            },
            disabledReason: !isArmed ? `Wait a moment to enable ${confirmLabel}` : isTyped ? undefined : `Type ${phrase ?? ''} to enable ${confirmLabel}`,
          }}
          tone={isDestructive ? 'danger' : 'neutral'}
          // Every question starts on the safe answer, and where a phrase is to be typed the focus starts on its field.
          autoFocus={phrase === undefined ? 'cancel' : undefined}
        />
      </footer>
    </div>
  );
}
