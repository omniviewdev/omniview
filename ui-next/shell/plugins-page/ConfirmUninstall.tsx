import { Button, IconButton, Text } from '@omniviewdev/kit';
import { useId } from 'react';
import { restoreFocus } from '../palette/focus';
import { useModalFocus } from '../useModalFocus';
import type { UninstallWords } from './core/uninstallWords';
import styles from './ConfirmUninstall.module.css';

// The Uninstall confirm (ch16 S136): one modal dialog that says what removing a plugin does and asks once. It is rendered only while it is open, so the page owns whether it is there and mounting is opening. The
// dialog is the browser's own modal, as the palette's is (`showModal`: the top layer, the rest of the window inert, Tab kept inside). Escape, the close X, Cancel and a press on the scrim all say no; only the
// confirm says yes. The host's call has no option, so no choice is drawn. The words are the host's, from `uninstallWords`.

export type ConfirmUninstallProps = {
  readonly words: UninstallWords;
  /** The plugin's version, drawn under the title so the person sees which build is going. */
  readonly version: string;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function ConfirmUninstall({ words, version, onConfirm, onCancel }: ConfirmUninstallProps) {
  const ids = useId();
  const titleId = `${ids}-title`;
  const introId = `${ids}-intro`;
  const dialog = useModalFocus('[data-pl-part="confirm-cancel"]', (element, opener) => {
    element.close();
    return () => {
      restoreFocus(opener);
    };
  });

  return (
    <dialog
      ref={dialog}
      className={styles.scrim}
      aria-labelledby={titleId}
      aria-describedby={introId}
      data-pl-part="confirm"
      onPointerDown={(event) => {
        // A press on the scrim, outside the box, says no; a press inside never does.
        if (event.target === event.currentTarget) {
          onCancel();
        }
      }}
      onCancel={(event) => {
        // Escape is the browser's close request. The page decides whether the dialog goes: it is not closed behind it, so it cannot be left open with nothing that owns it, or gone with nothing told.
        event.preventDefault();
        onCancel();
      }}
    >
      <div className={styles.box} data-ov-area="floating">
        <div className={styles.head}>
          <div className={styles.identity}>
            <div id={titleId}>
              <Text as="h2" variant="title" data-pl-part="confirm-title">
                {words.title}
              </Text>
            </div>
            <p className={styles.version} data-pl-part="confirm-version">
              {version}
            </p>
          </div>
          <IconButton
            icon="close"
            label="Close"
            variant="ghost"
            size="row"
            onClick={onCancel}
            data-pl-part="confirm-close"
          />
        </div>
        <div className={styles.body} data-ov-scrolls="pane">
          <div id={introId} data-pl-part="confirm-body">
            <Text as="p">{words.intro}</Text>
          </div>
          {words.sections.map((section) => (
            <div key={section.heading} className={styles.section} data-pl-part="confirm-section">
              <Text as="h3" variant="title">
                {section.heading}
              </Text>
              <Text as="p">{section.text}</Text>
            </div>
          ))}
        </div>
        <div className={styles.foot}>
          <Button onClick={onCancel} data-pl-part="confirm-cancel">
            Cancel
          </Button>
          <Button
            variant="primary"
            tone="danger"
            onClick={onConfirm}
            data-pl-part="confirm-confirm"
          >
            {words.confirm}
          </Button>
        </div>
      </div>
    </dialog>
  );
}
