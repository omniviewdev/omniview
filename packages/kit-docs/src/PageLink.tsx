import type { AnchorHTMLAttributes, MouseEvent } from 'react';
import { navigate } from './router';
import { siteHref } from './site';

/** A click that asks the page to open the link, as against one that asks the browser for a tab, a window or a download. */
export const isPlainClick = (event: MouseEvent) =>
  !event.defaultPrevented &&
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.altKey &&
  !event.shiftKey;

/**
 * A link to a page of the app. It has a real address, so that it can be copied and opened in a tab, and a plain click follows it
 * without a reload. `to` is under the site root.
 */
export function PageLink({
  to,
  onClick,
  ...rest
}: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'> & { to: string }) {
  return (
    <a
      {...rest}
      href={siteHref(to)}
      onClick={(event) => {
        onClick?.(event);
        if (!isPlainClick(event)) return;
        event.preventDefault();
        navigate(to);
      }}
    />
  );
}
