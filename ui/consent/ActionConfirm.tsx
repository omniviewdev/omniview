import { Button } from '@omniviewdev/base-ui';
import { useId, useLayoutEffect, useRef } from 'react';
import { CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps } from '../../consent-ui/ConsentPage';
import styles from './ActionConfirm.module.css';

export function ActionConfirm({ request, onDecision }: ActionConfirmProps) {
  const titleId = useId();
  const messageId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const deny = useRef<HTMLElement>(null);

  useLayoutEffect(() => {
    const element = dialog.current;
    if (element !== null && !element.open) {
      element.showModal();
    }

    deny.current?.focus();
  }, []);

  return (
    <dialog ref={dialog} className={styles.dialog} aria-labelledby={titleId} aria-describedby={messageId}
      onClose={() => {
        onDecision(false); 
      }}
      onCancel={event => {
        event.preventDefault();
        onDecision(false);
      }}>
      <h1 id={titleId} className={styles.title}>{CONSENT_TITLE}</h1>
      <section className={styles.details} aria-label="Request details" tabIndex={0}>
        <p id={messageId}>{CONSENT_MESSAGE}</p>
        <ConsentDetails request={request} />
      </section>
      <footer className={styles.actions}>
        <Button ref={deny} type="button" tabIndex={0} variant="outline" onClick={() => {
          onDecision(false); 
        }}>Deny</Button>
        <Button type="button" tabIndex={0} variant="solid" color="danger" onClick={() => {
          onDecision(true); 
        }}>{CONSENT_ALLOW}</Button>
      </footer>
    </dialog>
  );
}
