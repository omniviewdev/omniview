import { Button, Input } from '@omniviewdev/base-ui';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails, KEEP_EDITING, KEEP_RUNNING, sourceOf, visibleText } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps } from '../../consent-ui/ConsentPage';
import { useRefusedNo } from '../../consent-ui/refused';
import { useSafeFocus } from '../../consent-ui/safeFocus';
import styles from './ActionConfirm.module.css';

const TYPED_LIMIT = 100;

export function ActionConfirm({ request, onDecision, refusedNos }: ActionConfirmProps) {
  const isRefused = useRefusedNo(refusedNos);
  const titleId = useId();
  const messageId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const deny = useRef<HTMLElement>(null);
  const typedField = useRef<HTMLInputElement>(null);
  const ending = request.stage === 'end-operations' ? request : undefined;
  // A name with a hidden character, or too long to read, cannot be typed as it is: the word is then the host's.
  const word = request.typedName;
  const phrase = word === undefined ? undefined : word.length <= TYPED_LIMIT && visibleText(word) === word ? word.trim() : 'delete';
  const [typed, setTyped] = useState('');
  const isTyped = phrase === undefined || typed.normalize('NFC').trim() === phrase.normalize('NFC');

  // The wait opens where the question was: a second click of the press that answered it must not end the wait.
  const [isArmed, setArmed] = useState(ending === undefined);
  useEffect(() => {
    const timer = setTimeout(() => {
      setArmed(true);
    }, 500);
    return () => {
      clearTimeout(timer);
    };
  }, []);

  useLayoutEffect(() => {
    const element = dialog.current;
    if (element !== null && !element.open) {
      element.showModal();
    }

    deny.current?.focus();
  }, []);
  useSafeFocus(() => typedField.current ?? deny.current);

  return (
    <dialog ref={dialog} className={styles.dialog} aria-labelledby={titleId} aria-describedby={messageId}
      onClose={() => {
        onDecision(false); 
      }}
      onCancel={event => {
        event.preventDefault();
        if (ending?.stopping !== true && !isRefused) {
          onDecision(false);
        }
      }}>
      <h1 id={titleId} className={styles.title}>{ending === undefined ? CONSENT_TITLE : visibleText(ending.title)}</h1>
      <section className={styles.details} aria-label="Request details" tabIndex={0}>
        {ending !== undefined ? (
          <>
            <ul id={messageId}>{ending.operations.map((operation, index) => <li key={index}><bdi>{visibleText(operation.title)}</bdi> · <bdi>{sourceOf(operation)}</bdi> · {operation.state}</li>)}</ul>
            {ending.discards.length > 0 && <ul aria-label="Unsaved changes">{ending.discards.map((tab, index) => <li key={index}><bdi>{visibleText(tab)}</bdi></li>)}</ul>}
            {ending.alsoEnds !== '' && <p>{ending.operations.length + ending.discards.length > 0 ? 'Also ends' : 'Ends'}: {ending.alsoEnds}</p>}
          </>
        ) : <>
          <p id={messageId}>{CONSENT_MESSAGE}</p>
          <ConsentDetails request={request} />
        </>}
      </section>
      {phrase !== undefined && (
        <label className={styles.typed}>
          {`Type ${phrase} to confirm`}
          <Input.Root><Input.Control ref={typedField} autoComplete="off" spellCheck={false} value={typed} onChange={event => {
            setTyped(event.target.value);
          }} /></Input.Root>
        </label>
      )}
      <footer className={styles.actions}>
        {ending?.stopping !== true && <Button ref={deny} type="button" tabIndex={0} variant="outline" disabled={isRefused} onClick={() => {
          onDecision(false); 
        }}>{ending === undefined ? 'Deny' : ending.unsaved ? KEEP_EDITING : KEEP_RUNNING}</Button>}
        <Button type="button" tabIndex={0} variant="solid" color="danger" disabled={!isArmed || !isTyped} onClick={() => {
          onDecision(true); 
        }}>{ending?.label ?? CONSENT_ALLOW}</Button>
      </footer>
    </dialog>
  );
}
