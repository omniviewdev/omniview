/**
 * The search index, as data in and shards out. Pure: `generate.ts` reads the facts from Kit source and the catalog, this file
 * turns them into records and writes the two MiniSearch shards (`core` opens with the dialog, `api` loads on the first keystroke),
 * and `src/search/engine.ts` holds the options both sides share.
 */
import MiniSearch from 'minisearch';
import { displayName } from '../src/exampleName.ts';
import { withoutUndefined } from '../src/propType.ts';
import {
  encodeShard,
  indexOptions,
  SHARD_KINDS,
  type SearchDoc,
  type ShardName,
} from '../src/search/engine.ts';
import { mainExport } from './nav.ts';

export type SearchPart = {
  /** The public name: the key of the page and of `?component=`. */
  part: string;
  /** The subpath the part is imported from; absent for the root. */
  from?: string | undefined;
  /** What navigation, titles and search call it (`Sortable` is `useSortable`). */
  label: string;
  category: string;
  summary: string;
  /** The names the part's barrel exports as values. */
  exports: readonly string[];
  /** The examples a reader sees: the part's own, not its parity cases. */
  examples: readonly { name: string; caption?: string | undefined }[];
  usage: readonly string[];
  props: readonly { name: string; variant: string; type: string; description: string }[];
};

export type ExportKind = 'function' | 'hook' | 'const' | 'type' | 'class' | 'enum';

export type SearchExport = {
  name: string;
  kind: ExportKind;
  /** The part whose page shows it; absent for an export of the theme or shared barrels. */
  part?: string | undefined;
  /** What the row says it belongs to: the part's label, `Theming`. */
  owner: string;
  /** The subpath it is imported from; absent for the root. */
  from?: string | undefined;
};

export type SearchToken = {
  name: string;
  kind: 'color' | 'scale';
  group: string;
  description?: string | undefined;
  /** Parts whose styles read it, those that write it themselves first. */
  users: readonly string[];
};

export type SearchGuide = {
  title: string;
  sections: readonly { href: string; heading: string; text: string }[];
};

export type SearchInput = {
  parts: readonly SearchPart[];
  exports: readonly SearchExport[];
  tokens: readonly SearchToken[];
  icons: readonly string[];
  themes: readonly { id: string; name: string; scheme: string }[];
  guides: readonly SearchGuide[];
  /** `content/search.ts`: word → the targets that carry it. */
  synonyms: Readonly<Record<string, readonly string[]>>;
  /** `content/icon-tags.ts`. */
  iconTags: Readonly<Record<string, readonly string[] | undefined>>;
};

const plain = (text: string) => text.replace(/`/g, '').replace(/\s+/g, ' ').trim();

const clip = (text: string, max: number) =>
  text.length <= max ? text : `${text.slice(0, max - 1).replace(/\s+\S*$/, '')}…`;

// A sentence ends at a stop before a capital: "e.g." and "v1.2" do not end one.
const firstSentence = (text: string) => /^(.+?[.!?])(?=\s+[A-Z]|$)/.exec(text)?.[1] ?? text;

const VARIANT = /^(?:variant|overload) \d+$/;

// What a type says that is worth a word in a search: its names, not the keywords every type is made of.
const TYPE_NOISE =
  /^(?:string|number|boolean|bigint|symbol|void|undefined|null|never|unknown|any|readonly|keyof|typeof|extends|infer|true|false|[A-Z]|\d+)$/;
const typeWords = (type: string) =>
  (type.match(/[A-Za-z_]\w*/g) ?? []).filter((word) => !TYPE_NOISE.test(word)).join(' ');

/** Every record of both shards, in the order a scope lists them when nothing is typed. */
export function searchDocs(input: SearchInput): Record<ShardName, SearchDoc[]> {
  const words = new Map<string, string[]>();
  for (const [word, targets] of Object.entries(input.synonyms)) {
    for (const target of targets) words.set(target, [...(words.get(target) ?? []), word]);
  }
  const keywords = (...targets: string[]) =>
    targets.flatMap((target) => words.get(target) ?? []).join(' ') || undefined;

  const parts = new Set(input.parts.map(({ part }) => part));
  const groups = new Set(input.tokens.map(({ group }) => group));
  const unknown = [
    ...[...words.keys()]
      .filter((target) =>
        target.startsWith('tokens:')
          ? !(['color', 'scale'].includes(target.slice(7)) || groups.has(target.slice(7)))
          : !parts.has(target),
      )
      .map(
        (target) =>
          `content/search.ts names "${target}", which is neither a public part nor a group of tokens`,
      ),
    ...Object.keys(input.iconTags)
      .filter((name) => !input.icons.includes(name))
      .map((name) => `content/icon-tags.ts names "${name}", which is not a glyph`),
  ];
  if (unknown.length) throw new Error(unknown.join('\n'));

  const core: Omit<SearchDoc, 'id'>[] = [];
  const api: Omit<SearchDoc, 'id'>[] = [];

  // The row of a component shows its category and summary, which navigation already carries; the shard keeps only what it must.
  for (const entry of input.parts) {
    const alias = [...new Set([entry.part, ...entry.exports])]
      .filter((name) => name !== entry.label)
      .join(' ');
    const main = mainExport(entry.part, entry.exports);
    core.push({
      k: 'component',
      n: entry.label,
      p: entry.part,
      ...(main === entry.part ? {} : { a: main }),
      ...(entry.from ? { f: entry.from } : {}),
      alias,
      keywords: keywords(entry.part),
      text: `${entry.category} ${plain(entry.summary)}`,
    });
  }
  // A caption is searched for its first sentence and not shown: the shard is budgeted in bytes, and a name and a part say which example it is.
  for (const entry of input.parts) {
    for (const { name, caption } of entry.examples) {
      core.push({
        k: 'example',
        n: displayName(name),
        p: entry.part,
        text: `${entry.label} ${clip(firstSentence(plain(caption ?? '')), 160)}`,
      });
    }
  }
  for (const token of input.tokens) {
    core.push({
      k: 'token',
      n: token.name,
      u: token.users.length,
      keywords: keywords(`tokens:${token.kind}`, `tokens:${token.group}`),
      text: `${token.group} ${token.description ?? ''}`.trim(),
    });
  }
  for (const name of input.icons) {
    core.push({ k: 'icon', n: name, keywords: input.iconTags[name]?.join(' ') });
  }
  for (const { id, name, scheme } of input.themes) {
    core.push({ k: 'theme', n: name, s: scheme, a: id, text: scheme });
  }
  for (const guide of input.guides) {
    for (const { href, heading, text } of guide.sections) {
      core.push({ k: 'guide', n: heading, p: guide.title, a: href, d: clip(text, 90), text });
    }
  }

  for (const entry of input.parts) {
    const seen = new Set<string>();
    for (const prop of entry.props) {
      if (seen.has(prop.name)) continue;
      seen.add(prop.name);
      const type = withoutUndefined(prop.type).replace(/\s+/g, ' ');
      const variant = VARIANT.test(prop.variant) ? '' : prop.variant;
      api.push({
        k: 'prop',
        n: prop.name,
        p: entry.part,
        d: clip(type, 60),
        text: `${entry.label} ${variant} ${typeWords(clip(type, 120))} ${clip(firstSentence(plain(prop.description)), 160)}`,
      });
    }
  }
  for (const entry of input.exports) {
    api.push({
      k: 'export',
      n: entry.name,
      ...(entry.part ? { p: entry.part } : {}),
      s: entry.owner,
      a: entry.kind,
      ...(entry.from ? { f: entry.from } : {}),
      text: `${entry.kind} ${entry.owner}`,
    });
  }
  for (const entry of input.parts) {
    for (const tip of entry.usage)
      api.push({ k: 'usage', n: clip(plain(tip), 64), p: entry.part, text: plain(tip) });
  }

  const numbered = (docs: Omit<SearchDoc, 'id'>[]) =>
    docs.map((doc, id): SearchDoc => ({ ...doc, id }));
  return { core: numbered(core), api: numbered(api) };
}

export type SearchShards = {
  core: string;
  api: string;
  counts: Record<ShardName, Record<string, number>>;
};

export function searchShards(input: SearchInput): SearchShards {
  const docs = searchDocs(input);
  const shards = {} as Record<ShardName, string>;
  const counts = {} as SearchShards['counts'];
  for (const name of Object.keys(SHARD_KINDS) as ShardName[]) {
    const index = new MiniSearch<SearchDoc>(indexOptions);
    index.addAll(docs[name]);
    shards[name] = encodeShard(index);
    counts[name] = {};
    for (const { k } of docs[name]) counts[name][k] = (counts[name][k] ?? 0) + 1;
  }
  return { ...shards, counts };
}
