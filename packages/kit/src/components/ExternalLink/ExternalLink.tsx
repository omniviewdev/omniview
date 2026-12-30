import { useState, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { externalURL } from '../../shared/externalURL';
import { Icon } from '../Icon';
import { useLinkHandler } from '../Link/Link';
import { menuTrigger, useMenu } from '../Menu';
import styles from './ExternalLink.module.css';

export type ExternalLinkProps = {
  /** An absolute `http` or `https` address. Anything else is text. */
  readonly address: string;
  /** What it is called. Absent: the address itself. */
  readonly children?: ReactNode;
} & DataAttributes;

const REFUSED: Readonly<Record<string, string>> = {
  scheme: 'Not a web address',
  userinfo: 'The address has a login in it',
  'own-server': 'The address is this app',
  malformed: 'This address cannot be opened',
  'too-long': 'The address is too long',
  'no-press': 'Press again to open',
  'not-in-front': 'Press again to open',
  busy: 'Opening another address',
  timeout: 'The browser did not answer',
};

const FAILED = 'The browser did not open';

/**
 * A link that leaves the app: it opens in the system's browser, through the host (`LinkHandler.external`). The host of the address is always shown whole, in the form that is opened, so that neither the words of a link nor a look-alike letter can
 * hide where it goes. The rest of the address is in the tip. Its context menu opens and copies the address; a refusal is said beside it. Without a way to open, it is text with the same menu to copy.
 * @category Navigation
 * @icon external-link
 */
export function ExternalLink({ address, children, ...rest }: ExternalLinkProps) {
  const open = useLinkHandler()?.external;
  const [said, say] = useState<{ readonly text: string; readonly failed: boolean }>();
  const opened = externalURL(address);
  // The same string where it can be: the address may be long, and be named often.
  const href = opened === address ? address : opened;
  const go = () => {
    say(undefined);
    void open?.(href).then(
      (answer) => {
        if (!answer.ok) {
          say({
            text:
              (Object.hasOwn(REFUSED, answer.reason) ? REFUSED[answer.reason] : undefined) ??
              FAILED,
            failed: true,
          });
        }
      },
      () => {
        say({ text: FAILED, failed: true });
      },
    );
  };

  const copy = () => {
    void Promise.resolve()
      .then(async () => navigator.clipboard.writeText(href))
      .then(
        () => {
          say({ text: 'Address copied', failed: false });
        },
        () => {
          say({ text: 'The address was not copied', failed: true });
        },
      );
  };

  const menu = useMenu([
    ...(open === undefined
      ? []
      : [
          {
            kind: 'action',
            id: 'open',
            icon: 'external-link',
            label: 'Open in browser',
            onSelect: go,
          } as const,
        ]),
    { kind: 'action', id: 'copy', icon: 'copy', label: 'Copy address', onSelect: copy },
  ]);
  if (href === '') {
    return <span {...dataAttributes(rest)}>{children ?? address}</span>;
  }

  const { host } = new URL(href);
  const words = children ?? href;
  // The words are the address already: its host stands in them whole.
  const named = words === href || words === host;
  const press = (event: MouseEvent<HTMLElement>) => {
    // The second click of a double click is no second wish.
    if (
      event.defaultPrevented ||
      event.detail > 1 ||
      event.button !== (event.type === 'auxclick' ? 1 : 0)
    ) {
      return;
    }

    event.preventDefault();
    go();
  };

  // A button clicks again for each repeat of a key that is held.
  const hold = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === 'Enter' && event.repeat) {
      event.preventDefault();
    }
  };

  // No anchor: the browser's own link menu, a drag or a middle click would go around the host.
  // Isolated, so that a character that turns the direction of the words does not turn the host.
  const content = (
    <>
      <bdi>{words}</bdi>
      {named ? null : (
        <>
          {' '}
          <span className={styles.host} data-ov-part="host">
            {host}
          </span>
        </>
      )}
      {open === undefined ? null : <Icon name="external-link" size={12} />}
    </>
  );
  return (
    <>
      {open === undefined ? (
        <span
          {...dataAttributes(rest)}
          {...menuTrigger(menu, undefined, 'context')}
          data-ov-tip={href}
          data-ov-part="external-link"
          className={styles.text}
        >
          {content}
        </span>
      ) : (
        <button
          {...dataAttributes(rest)}
          {...menuTrigger(menu, undefined, 'context')}
          data-ov-tip={href}
          data-ov-part="external-link"
          type="button"
          role="link"
          tabIndex={0}
          className={styles.root}
          onKeyDown={hold}
          onClick={press}
          onAuxClick={press}
        >
          {content}
        </button>
      )}
      <span
        role="status"
        className={styles.said}
        data-ov-failed={said?.failed === true ? '' : undefined}
      >
        {said === undefined ? null : ` ${said.text}`}
      </span>
    </>
  );
}
