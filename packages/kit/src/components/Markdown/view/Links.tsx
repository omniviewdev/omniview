import { useSyncExternalStore, type MouseEvent, type ReactNode } from 'react';
import { externalURL } from '../../../shared/externalURL';
import { ExternalLink } from '../../ExternalLink/ExternalLink';
import { useLinkHandler } from '../../Link/Link';
import { tip } from '../../TooltipHost';
import styles from '../Markdown.module.css';
import { useSettings, type Settings } from './settings';

/** An address against another one, or '' when either cannot be read. */
function joined(address: string, base: string): string {
  try {
    return externalURL(new URL(address, base).href);
  } catch {
    return '';
  }
}

/** The web address of a link, or '' for one that leads nowhere this part may open. */
export function addressOf(
  href: string,
  { baseUrl, resolveLink }: Pick<Settings, 'baseUrl' | 'resolveLink'>,
): string {
  const own = externalURL(href);
  if (own !== '' || href === '') {
    return own;
  }

  if (resolveLink !== undefined) {
    return externalURL(resolveLink(href) ?? '');
  }

  return baseUrl === undefined ? '' : joined(href, baseUrl);
}

type InnerLinkProps = {
  readonly id?: string | undefined;
  readonly label?: string | undefined;
  readonly describedBy?: string | undefined;
  readonly onFollow: () => void;
  readonly children: ReactNode;
};

/** A link to a place in the same document. It is no anchor, because the address of the page is the host's route. */
export function InnerLink({ id, label, describedBy, onFollow, children }: InnerLinkProps) {
  return (
    <button
      id={id}
      type="button"
      role="link"
      tabIndex={0}
      className={styles.inlineLink}
      aria-describedby={describedBy}
      aria-label={label}
      onClick={onFollow}
    >
      {children}
    </button>
  );
}

/** A `#link`. It is text until the document has the place it names, which can come later in a text that grows. */
function FragmentLink({
  fragment,
  children,
}: {
  readonly fragment: string;
  readonly children: ReactNode;
}): ReactNode {
  const { document, follow } = useSettings();
  const hasPlace = () => document.placeOf(fragment) !== undefined;
  const leads = useSyncExternalStore(document.subscribe, hasPlace, hasPlace);
  if (!leads) {
    return children;
  }

  return (
    <InnerLink
      onFollow={() => {
        const place = document.placeOf(fragment);
        if (place !== undefined) {
          follow(place);
        }
      }}
    >
      {children}
    </InnerLink>
  );
}

type DocumentLinkProps = {
  readonly href: string;
  readonly title?: string | null | undefined;
  readonly children: ReactNode;
};

export function DocumentLink({ href, title, children }: DocumentLinkProps): ReactNode {
  const settings = useSettings();
  const leaves = useLinkHandler()?.external !== undefined;
  if (href.startsWith('#')) {
    return <FragmentLink fragment={href.slice(1)}>{children}</FragmentLink>;
  }

  const address = addressOf(href, settings);
  const { openLink } = settings;
  if (address === '') {
    return children;
  }

  const titleTip = tip(title ?? undefined)['data-ov-tip'];
  if (openLink === undefined && leaves) {
    // The author's title could name another address: the part shows the true one.
    return <ExternalLink address={address}>{children}</ExternalLink>;
  }

  if (openLink === undefined) {
    return (
      <a
        href={address}
        tabIndex={0}
        data-ov-tip={titleTip}
        target="_blank"
        rel="noopener noreferrer"
      >
        {children}
      </a>
    );
  }

  // A native destination would let the browser's link context menu bypass the host's opener.
  const open = (event: MouseEvent<HTMLButtonElement>) => {
    if (event.defaultPrevented || event.button !== (event.type === 'auxclick' ? 1 : 0)) {
      return;
    }

    event.preventDefault();
    openLink(address);
  };

  return (
    <button
      type="button"
      role="link"
      tabIndex={0}
      className={styles.inlineLink}
      data-ov-tip={titleTip}
      onClick={open}
      onAuxClick={open}
    >
      {children}
    </button>
  );
}
