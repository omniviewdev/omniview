import { Chip, Disclosure, Field, FormActions, MissingValue, Status, Text, TextInput, formatTime } from '@omniviewdev/kit';
import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails, visibleText } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps, Change, RunContext } from '../../consent-ui/ConsentPage';
import styles from './ActionConfirm.module.css';

// The header and the footer are the parts of the page that do not scroll, and the command that approves is in the footer. What a plugin writes in the header of a question
// that names its subject is cut where it would push that command out of the window, and the cut is said. The whole text is in Details.
const TITLE_LIMIT = 120;
const MESSAGE_LIMIT = 300;
const NAME_LIMIT = 100;
const KIND_LIMIT = 48;
const META_LIMIT = 72;

type Cut = { readonly text: string; readonly hidden: number };

/** The first `limit` UTF-16 units of `value`, never half of a surrogate pair, and how many it leaves out. */
function cut(value: string, limit: number): Cut {
  if (value.length <= limit) {
    return { text: value, hidden: 0 };
  }

  const end = value.charCodeAt(limit - 1) >= 0xd800 && value.charCodeAt(limit - 1) <= 0xdbff ? limit - 1 : limit;
  return { text: value.slice(0, end), hidden: value.length - end };
}

function Cutoff({ hidden }: { readonly hidden: number }) {
  return hidden === 0 ? null : <Text variant="caption" tone="muted" data-cut="">{`…${String(hidden)} more characters`}</Text>;
}

/** Text from a check, a plugin or a cluster, drawn as quoted data: escaped, and set apart from the words of the host. */
function Quote({ text }: { readonly text: string }) {
  return <blockquote className={styles.quote}><bdi>{visibleText(text)}</bdi></blockquote>;
}

const opWord = { add: 'Add', replace: 'Replace', remove: 'Remove' } as const;

function Value({ text }: { readonly text: string | undefined }) {
  return text === undefined ? <MissingValue name="Value withheld" /> : <bdi>{visibleText(text)}</bdi>;
}

function ChangeItem({ change: { path, op, before, after } }: { readonly change: Change }) {
  return (
    <li className={styles.change}>
      <div className={styles.target}>
        <Text variant="caption" tone="muted">{opWord[op]}</Text>
        <code className={styles.path}><bdi>{visibleText(path)}</bdi></code>
      </div>
      <dl className={styles.values}>
        {op !== 'add' && <>
          <dt>Before</dt>
          <dd><Value text={before} /></dd>
        </>}
        {op !== 'remove' && <>
          <dt>After</dt>
          <dd><Value text={after} /></dd>
        </>}
      </dl>
    </li>
  );
}

// Why a fix or a rollback runs, and what it will change. It is a named section of its own, so that what else a question has to say beside this has a place next to it. Every string here is
// from a check or a plugin: it is quoted, never the page's own words. A mark says whether the changes were previewed, and the words of the page do not say it again.
function Why({ context }: { readonly context: RunContext }) {
  const { checkID, checkTitle, message, verification, evidence = [], changes = [], omittedChanges = 0, previewedAt } = context;
  const hasTitle = checkTitle !== undefined && checkTitle !== '';
  const hasID = checkID !== '';
  return (
    <section className={styles.why} aria-label="Why">
      <Text as="h2" variant="title">Why</Text>
      <dl className={styles.facts}>
        {(hasTitle || hasID) && <>
          <dt>Check</dt>
          <dd>
            {hasTitle && <Quote text={checkTitle} />}
            {hasID && <Text variant="caption" tone="muted"><bdi>{visibleText(checkID)}</bdi></Text>}
          </dd>
        </>}
        {message && <>
          <dt>Finding</dt>
          <dd><Quote text={message} /></dd>
        </>}
        {evidence.length > 0 && <>
          <dt>Evidence</dt>
          <dd>
            <dl className={styles.evidence}>
              {evidence.map(({ label, value }, index) => (
                <Fragment key={index}>
                  <dt><bdi>{visibleText(label)}</bdi></dt>
                  <dd><bdi>{visibleText(value)}</bdi></dd>
                </Fragment>
              ))}
            </dl>
          </dd>
        </>}
        {verification && <>
          <dt>Verification</dt>
          <dd><Quote text={verification} /></dd>
        </>}
      </dl>
      <div className={styles.changes}>
        <div className={styles.changesHead}>
          <Text as="h3" variant="title">{previewedAt === undefined ? 'Changes' : `Changes (${String(changes.length + omittedChanges)})`}</Text>
          {previewedAt === undefined ? <Status role="attention">No preview</Status> : (
            <span className={styles.preview}>
              <Status role="info">Previewed</Status>
              <Text variant="caption" tone="muted"><time dateTime={new Date(previewedAt).toISOString()}>{formatTime(previewedAt, 'time')}</time></Text>
            </span>
          )}
        </div>
        {changes.length > 0 && <ol className={styles.changeList} aria-label="Changes">
          {changes.map((change, index) => <ChangeItem key={index} change={change} />)}
        </ol>}
        {omittedChanges > 0 && <Text variant="caption" tone="muted">{`+${String(omittedChanges)} more not shown`}</Text>}
      </div>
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

  const { subject, origin, context } = request;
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
  const isFix = origin !== undefined || context !== undefined;

  const named = subject === undefined ? undefined : cut(subject.name, NAME_LIMIT);
  // The kind and the connection are cut apart, so that a long kind never takes the place of the connection: which connection it is on is the part of the line that is asked for.
  const kind = subject === undefined ? undefined : cut(subject.kind, KIND_LIMIT);
  const meta = subject === undefined ? undefined : cut(subject.meta, META_LIMIT);
  const kindLine = kind === undefined || meta === undefined ? '' : [kind.text, meta.text].filter(part => part !== '').join(' · ');
  // What a person types before a destructive request can be approved: the subject's name, as the page draws it, so that what is read is what is typed. A batch has no one name, and a name the
  // page cuts is not one a person can read whole: for these the phrase is the verb of the command ("delete").
  const isBatch = 'details' in request && request.details.kind === 'batch' && request.details.targets.length > 1;
  const subjectName = named === undefined ? '' : visibleText(named.text).trim();
  const phrase = !isDestructive || named === undefined ? undefined
    : isBatch || named.hidden > 0 || subjectName === '' ? confirmLabel.toLowerCase() : subjectName;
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
              <Chip tone={isAgent ? 'warning' : 'neutral'} icon={isAgent ? 'plug' : 'user'}>{isAgent ? 'External agent' : 'IDE window'}</Chip>
            </div>
          </div>
        )}
        <div id={messageId} className={styles.message}>
          <Text as="p"><bdi>{message}</bdi></Text>
          <Cutoff hidden={messaged.hidden} />
          {isAgent && subject === undefined && <Text as="p" variant="caption" tone="muted">Requested by an external agent.</Text>}
        </div>
      </header>
      <div ref={scroller} className={styles.scroll} tabIndex={open || context !== undefined ? 0 : undefined}>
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
            // The command does nothing until the phrase is typed, whatever the kit's own guard does, and Enter in the field is not a way to press it.
            onSelect: () => {
              if (isTyped) {
                onDecision(true);
              }
            },
            disabledReason: isTyped ? undefined : `Type ${phrase ?? ''} to enable ${confirmLabel}`,
          }}
          tone={isDestructive ? 'danger' : 'neutral'}
          // A person's own click may be answered with Enter. An agent's request, a fix and a destructive one start on the safe answer, and where a name is to be typed the focus starts on its field.
          autoFocus={phrase !== undefined ? undefined : isAgent || isDestructive || isFix ? 'cancel' : 'primary'}
        />
      </footer>
    </div>
  );
}
