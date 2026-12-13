import { Disclosure, FormActions, Text } from '@omniviewdev/kit';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { CONSENT_ALLOW, CONSENT_MESSAGE, CONSENT_TITLE, ConsentDetails, visibleText } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps } from '../../consent-ui/ConsentPage';
import styles from './ActionConfirm.module.css';

// The page is the window: no card, no backdrop, no close control. The native window's own close denies.
export function ActionConfirm({ request, onDecision, onContentHeight }: ActionConfirmProps) {
  const titleId = useId();
  const messageId = useId();
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);

  // The window is as tall as this page's content. The scroller takes whatever the header and footer leave, so the
  // content's height is the page's own height less the scroller's slack: more than the viewport when the details do
  // not fit, less when they do. It is read after every commit that can change it, and again once fonts are in, as
  // they change where lines break.
  useLayoutEffect(() => {
    const frame = root.current;
    const area = scroller.current;
    const content = area?.firstElementChild;
    if (frame === null || area === null || !content || !onContentHeight) {
      return undefined;
    }

    let isCurrent = true;
    const report = () => {
      const height = Math.ceil(frame.clientHeight - area.clientHeight + content.getBoundingClientRect().height);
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

  const action = visibleText(request.target.Action);
  const title = visibleText(request.title.trim()) || (action === '' ? CONSENT_TITLE : `Run ${action}?`);
  const message = visibleText(request.message.trim()) || CONSENT_MESSAGE;
  const confirmLabel = visibleText((request.label ?? '').trim()) || CONSENT_ALLOW;
  const isDestructive = request.effect === 'destructive';
  const isAgent = request.origin === 'external-agent';

  return (
    <div ref={root} className={styles.root} role="alertdialog" aria-labelledby={titleId} aria-describedby={messageId}>
      <header className={styles.header}>
        <div id={titleId} className={styles.title}>
          <Text as="h1" variant="heading"><bdi>{title}</bdi></Text>
        </div>
        <div id={messageId} className={styles.message}>
          <Text as="p"><bdi>{message}</bdi></Text>
          {isAgent && <Text as="p" variant="caption" tone="muted">Requested by an external agent.</Text>}
        </div>
      </header>
      <div ref={scroller} className={styles.scroll} tabIndex={open ? 0 : undefined}>
        <Disclosure title="Details" open={open} onOpenChange={setOpen}>
          <div className={styles.details}>
            <ConsentDetails request={request} />
          </div>
        </Disclosure>
      </div>
      <footer className={styles.footer}>
        <FormActions
          cancel={{ label: 'Cancel', onSelect: () => {
            onDecision(false); 
          } }}
          primary={{ label: confirmLabel, onSelect: () => {
            onDecision(true); 
          } }}
          tone={isDestructive ? 'danger' : 'neutral'}
          // A person's own click may be answered with Enter. An agent's request, and a destructive one, start on the safe answer.
          autoFocus={isAgent || isDestructive ? 'cancel' : 'primary'}
        />
      </footer>
    </div>
  );
}
