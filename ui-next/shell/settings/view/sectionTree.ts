import type { SectionSpec } from '../../core/fields';

/** One group of a page as the host declared it: its own rows, and the groups nested in it. */
export type SectionNode = {
  readonly id: string;
  readonly label: string;
  readonly help: string;
  /** Declared collapsed: the group can fold and starts folded. */
  readonly collapsed: boolean;
  /** 0 for the page's own rows (no header), 1 and 2 for groups. */
  readonly depth: number;
  readonly own: readonly string[];
  readonly children: readonly SectionNode[];
  /** Every field of the group, nested groups included. */
  readonly all: readonly string[];
};

/** The sections that hold any of a page's fields, and the groups they are nested in. Sections of other pages are left out. */
export function sectionsOfPage(
  sections: readonly SectionSpec[],
  fields: readonly string[],
): readonly SectionSpec[] {
  const mine = new Set(fields);
  const byId = new Map(
    sections.flatMap((section) =>
      section.id === undefined ? [] : [[section.id, section] as const],
    ),
  );
  const keep = new Set<string>();
  for (const section of sections) {
    if (section.id !== undefined && section.fields.some((field) => mine.has(field.id))) {
      for (
        let at: SectionSpec | undefined = section;
        at?.id !== undefined && !keep.has(at.id);
        at = at.parent === undefined ? undefined : byId.get(at.parent)
      ) {
        keep.add(at.id);
      }
    }
  }

  return sections.filter((section) => section.id !== undefined && keep.has(section.id));
}

/** The declared groups as a tree, in the order the adapter gave them. */
export function sectionTree(sections: readonly SectionSpec[]): readonly SectionNode[] {
  const ids = new Set(
    sections.flatMap((section) => (section.id === undefined ? [] : [section.id])),
  );
  const build = (section: SectionSpec): SectionNode => {
    const children = sections.filter((child) => child.parent === section.id).map(build);
    const own = section.fields.map((field) => field.id);
    return {
      id: section.id ?? '',
      label: section.label ?? '',
      help: section.help ?? '',
      collapsed: section.collapsed === true,
      depth: section.depth ?? 0,
      own,
      children,
      all: [...own, ...children.flatMap((child) => child.all)],
    };
  };

  return sections
    .filter((section) => section.parent === undefined || !ids.has(section.parent))
    .map(build);
}
