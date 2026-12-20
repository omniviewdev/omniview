import { useEffect, useState } from 'react';
import { CatalogSheet } from '../settings/view/PrivacySettings';
import { ConsentSheet } from './ConsentSheet';
import { hostConsent, type ConsentChoice, type ConsentHost } from './consentHost';
import { consentDue, INTERACTIVE_MS, type ConsentReason, type ConsentRecord } from './consentRules';

// Shows the consent sheet in the main window when it is due: once the window has been interactive for 10 s, with no other modal open, and then not again in this run.

/** A modal that is open in the window: a `Sheet` or a confirm is a `dialog` opened with `showModal()`. */
export const hostModalOpen = (): boolean => document.querySelector('dialog[open], [aria-modal="true"]') !== null;

/** How often a modal that blocks the sheet is looked for again. */
export const MODAL_RETRY_MS = 2000;

export type ConsentPromptProps = {
  /** True once the window's first page is drawn; the 10 s count starts then. */
  readonly interactive: boolean;
  readonly host?: ConsentHost;
  readonly modalOpen?: () => boolean;
  readonly now?: () => number;
};

type Due = { readonly reason: ConsentReason; readonly record: ConsentRecord };

export function ConsentPrompt({ interactive, host = hostConsent, modalOpen = hostModalOpen, now = Date.now }: ConsentPromptProps) {
  const [due, setDue] = useState<Due>();
  const [catalog, setCatalog] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!interactive) {
      return undefined;
    }

    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The record is read when the wait is over, not before: what the person did meanwhile (Settings, a policy) counts.
    const check = (): void => {
      void host.read().then((record) => {
        if (!live || record === undefined) {
          return;
        }

        const reason = consentDue(record, now());
        if (reason === undefined) {
          return;
        }

        if (modalOpen()) {
          timer = setTimeout(check, MODAL_RETRY_MS);
          return;
        }

        setDue({ reason, record });
      });
    };

    timer = setTimeout(check, INTERACTIVE_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [interactive, host, modalOpen, now]);

  if (due === undefined) {
    return null;
  }

  const close = (): void => {
    setDue(undefined);
  };

  const save = (level: ConsentChoice): void => {
    setBusy(true);
    setFailed(false);
    host.answer(level).then(close, () => {
      setFailed(true);
    }).finally(() => {
      setBusy(false);
    });
  };

  const notNow = (): void => {
    close();
    // A dismissal that is not recorded shows the sheet again in the next run; the person is not asked twice in this one.
    void host.dismiss().catch(() => undefined);
  };

  return (
    <>
      <ConsentSheet reason={due.reason} level={due.record.level} changed={due.record.changed} busy={busy} failed={failed} onSave={save} onNotNow={notNow} onCatalog={() => {
        setCatalog(true);
      }} />
      {catalog ? <CatalogSheet onClose={() => {
        setCatalog(false);
      }} /> : null}
    </>
  );
}
