import { useSyncExternalStore, type MouseEvent, type ReactNode } from 'react';
import { ExternalLink } from '../../ExternalLink/ExternalLink';
import { useLinkHandler } from '../../Link/Link';
import { tip } from '../../TooltipHost';
import styles from '../Markdown.module.css';
import { useSettings } from './settings';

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
  /** The words are the address itself. */
  readonly isAddress: boolean;
  readonly children: ReactNode;
};

export function DocumentLink({ href, isAddress, children }: DocumentLinkProps): ReactNode {
  const { addresses, openLink } = useSettings();
  const leaves = useLinkHandler()?.external !== undefined;
  if (href.startsWith('#')) {
    return <FragmentLink fragment={href.slice(1)}>{children}</FragmentLink>;
  }

  const address = addresses.link(href);
  if (address === '') {
    return children;
  }

  // The words of a link are the author's, and so is a title, which could name another address: the tip shows the true one.
  const addressTip = tip(address)['data-ov-tip'];
  if (openLink === undefined && leaves) {
    return <ExternalLink address={address}>{children}</ExternalLink>;
  }

  const words = isAddress ? <bdi dir="ltr">{children}</bdi> : children;
  if (openLink === undefined) {
    return (
      <a
        href={address}
        tabIndex={0}
        data-ov-tip={addressTip}
        target="_blank"
        rel="noopener noreferrer"
      >
        {words}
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
      data-ov-tip={addressTip}
      onClick={open}
      onAuxClick={open}
    >
      {words}
    </button>
  );
}
