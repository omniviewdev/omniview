/**
 * What a part's page loads when it opens (`public/parts/<Part>.json`): everything the page shows that the sidebar and the header
 * do not already have. Pure: `generate.ts` hands it the facts, and `partFile.test.ts` holds what it leaves out.
 */
import type { ExampleSource, PreviewLayout } from './exampleSources.ts';
import { mainExport } from './nav.ts';
import type { PropGroup } from './props.ts';
import type { TokenUse } from './tokenUsage.ts';

export type PartExample = {
  name: string;
  caption?: string;
  /** The example's files, a bundle of JSON under the site root. */
  source: string;
  layout: PreviewLayout;
  /** `@height`: the frame is this tall, whatever the example's content is. */
  height?: number;
};

export type PartFile = {
  /** The example the page opens with. */
  primary: string;
  /** What `import { … } from` names, and the module it names it from: the root, or a subpath of the Kit. */
  exportName: string;
  from: string;
  /** The examples a reader sees, in the order of their source: the part's own, without a parity case or an example marked `@hidden`. */
  examples: PartExample[];
  /** The editorial advice about using the part. */
  usage: string[];
  propGroups: PropGroup[];
  tokenUsage: TokenUse[];
};

/** Whether the page (and the search) shows an example of a part: its own, and not marked `@hidden`. A parity case belongs to a group of its own. */
export const isShown = (example: Pick<ExampleSource, 'group' | 'hidden'>, part: string) =>
  example.group === part && !example.hidden;

export type PartFileInput = {
  part: string;
  from: string;
  /** The example the part opens with when it has a preference (`curated` in `generate.ts`); `Default`, else the first, when it has none. */
  preferred?: string | undefined;
  /** Every example of the part: those of its parity group and those marked `@hidden` too. */
  examples: readonly ExampleSource[];
  /** How the part's previews sit in their frames: its override, else its category's, else centered. An example's own `@layout` wins. */
  layout: PreviewLayout;
  /** Where an example's files are, under the site root. */
  bundle: (example: ExampleSource) => string;
  exports: readonly string[];
  usage: readonly string[];
  propGroups: PropGroup[];
  tokenUsage: TokenUse[];
};

export function buildPartFile({
  part,
  from,
  preferred,
  examples,
  layout,
  bundle,
  exports,
  usage,
  propGroups,
  tokenUsage,
}: PartFileInput): PartFile {
  const shown = examples.filter((example) => isShown(example, part));
  const primary =
    shown.find(({ name }) => name === preferred) ??
    shown.find(({ name }) => name === 'Default') ??
    shown[0];
  if (!primary)
    throw new Error(
      `${part} has no example the page can show: every one is a parity case or marked @hidden`,
    );
  return {
    primary: primary.name,
    exportName: mainExport(part, exports),
    from,
    examples: shown.map((example): PartExample => ({
      name: example.name,
      ...(example.caption ? { caption: example.caption } : {}),
      source: bundle(example),
      layout: example.layout ?? layout,
      ...(example.height === undefined ? {} : { height: example.height }),
    })),
    usage: [...usage],
    propGroups,
    tokenUsage,
  };
}
