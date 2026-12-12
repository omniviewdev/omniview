import { ConfirmDialog } from '@omniviewdev/kit';
import { CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps } from '../../consent-ui/ConsentPage';
import styles from './ActionConfirm.module.css';

export function ActionConfirm({ request, onDecision }: ActionConfirmProps) {
  return (
    <ConfirmDialog
      title={CONSENT_TITLE}
      message={CONSENT_MESSAGE}
      confirmLabel={CONSENT_ALLOW}
      tone="danger"
      details={
        <section className={styles.details} aria-label="Request details" tabIndex={0}>
          <ConsentDetails request={request} />
        </section>
      }
      onConfirm={() => {
        onDecision(true); 
      }}
      onCancel={() => {
        onDecision(false); 
      }}
    />
  );
}
