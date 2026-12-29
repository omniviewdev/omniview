/**
 * Where each public part sits in the reference. Pure: the generator reads the facts (`PartFacts`) from Kit source,
 * this file decides, and `content/nav.ts` holds the editorial layer.
 */

import type { IconName } from '@omniviewdev/kit';
import type { PreviewLayout } from './exampleSources.ts';
import { PAGE_IDS, type NavFilePage, type PageId } from './pages.ts';

export type NavSource = 'override' | 'tag' | 'export' | 'rule' | 'none';

/** Where a part's glyph comes from: its own `@icon` tag, else the glyph of its category. */
export type IconSource = 'tag' | 'category';

export const UNCATEGORIZED = 'Uncategorized';

/** The glyph of the section that holds the parts no layer placed. It is no category of `content/nav.ts`, so it has no entry there to carry one. */
export const UNCATEGORIZED_ICON = 'circle-help' satisfies IconName;

export type NavConfig = {
  /** A section lists pages (`scripts/pages.ts`), which come first in the sidebar, and categories of components. */
  sections: readonly {
    id: string;
    label: string;
    pages?: readonly PageId[];
    categories?: readonly string[];
  }[];
  /**
   * Every category a section lists has an entry, with the `icon` that stands for it (a glyph of Kit: the sidebar, the search, the breadcrumb and the overview draw it,
   * and a part with no `@icon` of its own takes it). The rest is optional: relabel or describe a category without touching its members; `layout` is how its parts'
   * previews sit in their frames unless a part or an example says otherwise.
   */
  categories: Readonly<
    Record<string, { icon: IconName; label?: string; description?: string; layout?: PreviewLayout }>
  >;
  /** Fallback for parts without `@category`. First match wins. */
  rules: readonly (readonly [RegExp, string])[];
  /** Editorial overrides. Keys must be public parts. */
  components?: Readonly<
    Record<
      string,
      {
        category?: string;
        label?: string;
        /** Position inside the category: lower first, then alphabetical. */
        order?: number;
        /** `nav`: no sidebar entry; `all`: no page and no search record. */
        hidden?: 'nav' | 'all';
        /** How the part's previews sit in their frames, where its category's default does not suit it. An example's `@layout` still wins. */
        layout?: PreviewLayout;
      }
    >
  >;
};

export type PartFacts = {
  part: string;
  /** Value exports of the part's barrel (types left out). */
  exports: readonly string[];
  /** `@category` of the part's main export. */
  category?: string | undefined;
  /** `@icon` of the same: the name of a glyph of Kit, as written; empty for a tag that has none. */
  icon?: string | undefined;
};

export type ResolvedPart = {
  part: string;
  slug: string;
  label: string;
  category: string;
  source: NavSource;
  reason: string;
  /** The glyph that stands for the part: its `@icon`, else its category's. */
  icon: string;
  iconSource: IconSource;
  order?: number;
  hidden?: 'nav' | 'all';
  /** How its examples' previews sit in their frames: the override, else the category's, else `centered`. */
  layout: PreviewLayout;
};

export type NavCategory = {
  id: string;
  /** The key used in `@category`, overrides and rules. */
  name: string;
  label: string;
  icon: string;
  description?: string;
  parts: ResolvedPart[];
};

export type NavSection = { id: string; label: string; pages: PageId[]; categories: NavCategory[] };

export type ResolvedNav = {
  sections: NavSection[];
  parts: ResolvedPart[];
  /** Fail every run: unknown override key, a category or page no section lists (or two do), duplicate slug or category. */
  errors: string[];
  /** Fail `--check`: a part placed by rule or by nothing, an empty category, a duplicate order. */
  warnings: string[];
};

/** The export a part is known by: the one named like it, else `<Part>Host`, else `use<Part>`, else the first its barrel has. */
export function mainExport(part: string, exports: readonly string[]): string {
  return (
    [part, `${part}Host`, `use${part}`].find((name) => exports.includes(name)) ?? exports[0] ?? part
  );
}

export function slugify(text: string): string {
  return text
    .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
    .replace(/([A-Z]+)([A-Z][a-z])/g, '$1-$2')
    .replace(/&/g, ' and ')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

const compare = (left: string, right: string) => {
  const [a, b] = [left.toLowerCase(), right.toLowerCase()];
  return a < b ? -1 : a > b ? 1 : left < right ? -1 : left > right ? 1 : 0;
};

function fromExports(facts: PartFacts): { category: string; reason: string } | undefined {
  if (facts.exports.length === 0) return;
  if (facts.exports.some((name) => name === `${facts.part}Host`)) {
    return { category: 'Overlays', reason: `host export (${facts.part}Host)` };
  }
  if (facts.exports.every((name) => /^[a-z]/.test(name))) {
    return { category: 'Behaviors', reason: `no component export (${facts.exports.join(', ')})` };
  }
}

/**
 * `icons` is every glyph Kit has: a category or a part that names another is an error, so that a name that is not a glyph fails the build and never
 * reaches a page that would draw nothing.
 */
export function resolveNav(
  parts: readonly PartFacts[],
  config: NavConfig,
  icons: ReadonlySet<string>,
): ResolvedNav {
  const errors: string[] = [];
  const warnings: string[] = [];
  const listed = new Map<string, string>();
  const placedPages = new Map<string, string>();
  for (const section of config.sections) {
    for (const category of section.categories ?? []) {
      const owner = listed.get(category);
      if (owner !== undefined)
        errors.push(`Category "${category}" is listed in sections "${owner}" and "${section.id}"`);
      else listed.set(category, section.id);
    }
    for (const page of section.pages ?? []) {
      const owner = placedPages.get(page);
      if (owner !== undefined)
        errors.push(`Page "${page}" is listed in sections "${owner}" and "${section.id}"`);
      else placedPages.set(page, section.id);
    }
  }
  for (const name of listed.keys()) {
    const icon = config.categories[name]?.icon;
    if (!icon)
      errors.push(
        `Category "${name}" has no icon: give it one in the categories of content/nav.ts`,
      );
    else if (!icons.has(icon))
      errors.push(`Category "${name}" names the icon "${icon}", which Kit does not have`);
  }
  // A page that no section lists has no sidebar entry and no route: it would be built and unreachable.
  for (const page of PAGE_IDS) {
    if (!placedPages.has(page)) errors.push(`Page "${page}" is in no section of content/nav.ts`);
  }
  const overrides = config.components ?? {};
  const known = new Set(parts.map(({ part }) => part));
  for (const key of Object.keys(overrides)) {
    if (!known.has(key))
      errors.push(`content/nav.ts overrides "${key}", which is not a public part`);
  }

  const resolved = parts.map((facts): ResolvedPart => {
    const { part } = facts;
    const override = overrides[part];
    let placed: { category: string; source: NavSource; reason: string };
    if (override?.category !== undefined) {
      placed = {
        category: override.category,
        source: 'override',
        reason: 'content/nav.ts override',
      };
    } else if (facts.category) {
      placed = { category: facts.category.trim(), source: 'tag', reason: '@category tag' };
    } else {
      const shape = fromExports(facts);
      const rule = config.rules.find(([pattern]) => pattern.test(part));
      if (shape) placed = { ...shape, source: 'export' };
      else if (rule) placed = { category: rule[1], source: 'rule', reason: `rule ${rule[0]}` };
      else {
        placed = {
          category: UNCATEGORIZED,
          source: 'none',
          reason: 'add @category or a content/nav.ts override',
        };
      }
    }
    if (placed.source === 'rule')
      warnings.push(`${part} is placed by ${placed.reason}: add @category ${placed.category}`);
    if (placed.source === 'none')
      warnings.push(`${part} has no category: add @category or a content/nav.ts override`);
    if (placed.source !== 'none' && !listed.has(placed.category)) {
      errors.push(
        `${part} names category "${placed.category}" (${placed.reason}), which no section lists`,
      );
    }
    if (facts.icon === '') errors.push(`${part} has an @icon tag with no icon name`);
    else if (facts.icon !== undefined && !icons.has(facts.icon))
      errors.push(`${part} has @icon "${facts.icon}", which Kit does not have`);
    return {
      part,
      slug: slugify(part),
      label: override?.label ?? part,
      category: placed.category,
      source: placed.source,
      reason: placed.reason,
      // The section of the parts that nothing placed is the one category that has no entry of its own.
      icon: facts.icon || (config.categories[placed.category]?.icon ?? UNCATEGORIZED_ICON),
      iconSource: facts.icon ? 'tag' : 'category',
      layout: override?.layout ?? config.categories[placed.category]?.layout ?? 'centered',
      ...(override?.order !== undefined ? { order: override.order } : {}),
      ...(override?.hidden ? { hidden: override.hidden } : {}),
    };
  });

  const slugs = new Map<string, string>();
  for (const { part, slug } of resolved) {
    const other = slugs.get(slug);
    if (other !== undefined) errors.push(`Parts "${other}" and "${part}" share the slug "${slug}"`);
    else slugs.set(slug, part);
  }

  const byCategory = new Map<string, ResolvedPart[]>();
  for (const part of resolved) {
    const list = byCategory.get(part.category);
    if (list) list.push(part);
    else byCategory.set(part.category, [part]);
  }
  for (const list of byCategory.values()) {
    list.sort((a, b) => (a.order ?? Infinity) - (b.order ?? Infinity) || compare(a.label, b.label));
    const seen = new Map<number, string>();
    for (const { part, order } of list) {
      if (order === undefined) continue;
      const other = seen.get(order);
      if (other !== undefined)
        warnings.push(`${other} and ${part} share order ${order} in ${list[0]?.category}`);
      else seen.set(order, part);
    }
  }

  const category = (name: string): NavCategory => {
    const { label, description } = config.categories[name] ?? {};
    return {
      id: slugify(name),
      name,
      label: label ?? name,
      icon: config.categories[name]?.icon ?? UNCATEGORIZED_ICON,
      ...(description !== undefined ? { description } : {}),
      parts: byCategory.get(name) ?? [],
    };
  };
  const sections: NavSection[] = config.sections.map(
    ({ id, label, pages = [], categories = [] }) => ({
      id,
      label,
      pages: [...pages],
      categories: categories.map((name) => {
        const entry = category(name);
        if (entry.parts.length === 0)
          warnings.push(`Category "${name}" is listed but has no parts`);
        return entry;
      }),
    }),
  );
  if (byCategory.has(UNCATEGORIZED)) {
    sections.push({
      id: 'uncategorized',
      label: UNCATEGORIZED,
      pages: [],
      categories: [category(UNCATEGORIZED)],
    });
  }
  return { sections, parts: resolved, errors, warnings };
}

export type NavFilePart = {
  part: string;
  slug: string;
  label: string;
  icon: string;
  summary: string;
  examples: number;
  source: NavSource;
  hidden?: 'nav' | 'all';
};

/** The shape of `public/nav.json`. */
export type NavFile = {
  revision: string;
  /** The `@omniviewdev/kit` version the revision holds. */
  version: string;
  sections: {
    id: string;
    label: string;
    /** The pages that are not a component's, in the order the sidebar lists them. */
    pages: NavFilePage[];
    categories: {
      id: string;
      label: string;
      icon: string;
      description?: string;
      parts: NavFilePart[];
    }[];
  }[];
};

export type { NavFilePage };

/** Storybook title of a part's examples; its parity examples are QA, not reference. */
export const storyTitle = (categoryLabel: string, partLabel: string, parity: boolean) =>
  parity ? `QA/${partLabel} parity` : `Kit/${categoryLabel}/${partLabel}`;

/** The id prefix Storybook derives from a title (its own `sanitize`). */
export const storyPrefix = (title: string) =>
  title
    .toLowerCase()
    .replace(/[ ’–—―′¿'`~!@#$%^&*()_|+\-=?;:'",.<>{}[\]\\/]/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-+|-+$/g, '');
