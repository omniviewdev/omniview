import { Fragment, useMemo } from 'react';
import { componentPath } from './links';
import { PageLink } from './PageLink';
import { tokenize } from './usage';

/** The parts of the reference by name, for the links in a text. */
export type PartDirectory = { names: ReadonlySet<string>; slugs: ReadonlyMap<string, string> };

/** Editorial text with its names made links and its code made code. `self` is the part the text is about: it is not linked to itself. */
export function Prose({
  text,
  self,
  directory,
}: {
  text: string;
  self: string;
  directory: PartDirectory;
}) {
  const segments = useMemo(() => tokenize(text, directory.names, self), [text, self, directory]);
  return segments.map((segment, index) => {
    switch (segment.kind) {
      case 'code':
        return <code key={index}>{segment.text}</code>;
      case 'part':
        return (
          <PageLink
            key={index}
            className="part-link"
            to={componentPath(directory.slugs.get(segment.part) ?? segment.part)}
          >
            {segment.text}
          </PageLink>
        );
      case 'text':
        return <Fragment key={index}>{segment.text}</Fragment>;
    }
  });
}
