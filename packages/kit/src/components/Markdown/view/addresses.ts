import { externalURL } from '../../../shared/externalURL';
import { LONGEST_ADDRESS } from '../engine/limits';
import { NOTHING } from '../engine/targets';
import type { MarkdownProps } from '../Markdown';

const PICTURE = /^(?:blob:|data:image\/(?:png|gif|jpeg|webp|avif)[;,])/i;
/** Addresses that are kept. A document that has more asks for them again. */
const KEPT = 1000;

/** What a caller's function answers. One that fails has no answer. */
function ask<Answer>(question: () => Answer): Answer | undefined {
  try {
    return question();
  } catch {
    return undefined;
  }
}

/** The answers by what was asked, so that every place that names an address shares one string, and a caller is asked once. */
function kept(answer: (key: string) => string) {
  const answers = new Map<string, string>();
  return (key: string) => {
    let known = answers.get(key);
    if (known === undefined) {
      known = answer(key);
      if (answers.size >= KEPT) {
        answers.clear();
      }

      answers.set(key, known);
    }

    return known;
  };
}

/** No caller is asked about these: one that puts its own address in front would make them lead somewhere. */
const isNowhere = (address: string) =>
  address === '' || address === NOTHING || address.length > LONGEST_ADDRESS;

export type Addresses = {
  /** The web address of a link, or '' for one that leads nowhere this part may open. */
  readonly link: (href: string) => string;
  /** The address a picture is loaded from, or '' when the caller wants none. */
  readonly picture: (src: string, alt: string) => string;
};

export function createAddresses({
  baseUrl,
  resolveLink,
  resolveImage,
}: Pick<MarkdownProps, 'baseUrl' | 'resolveLink' | 'resolveImage'>): Addresses {
  // A caller without types can answer anything.
  const web = (address: unknown) =>
    typeof address !== 'string' || address.length > LONGEST_ADDRESS ? '' : externalURL(address);
  const absolute = (address: string) =>
    web(address) ||
    (baseUrl === undefined || isNowhere(address)
      ? ''
      : web(ask(() => new URL(address, baseUrl).href)));
  const picture = kept((key) => {
    const [src = '', alt = ''] = JSON.parse(key) as string[];
    const answer = ask(() => resolveImage?.({ src, url: absolute(src) || undefined, alt }));
    return typeof answer === 'string' && PICTURE.test(answer) ? answer : web(answer);
  });
  return {
    link: kept((href) =>
      resolveLink === undefined || isNowhere(href)
        ? absolute(href)
        : web(href) || web(ask(() => resolveLink(href))),
    ),
    picture: (src, alt) =>
      resolveImage === undefined || isNowhere(src) ? '' : picture(JSON.stringify([src, alt])),
  };
}
