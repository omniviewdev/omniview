import type { ReactElement, ReactNode } from 'react';
import type { FormStore } from '../../core/fields';
import type { FieldState, Scalar } from '../../core/fields';
import type { ScopeSession } from '../model/session';
import { addListener } from '../../../listen';

/** Where a page slot draws on its page: instead of the generic sections, above them, below them, or beside the title. */
export type SlotPosition = 'replace' | 'before-rows' | 'after-rows' | 'title-aside';

/** What a slot of a page is given: the page's own scope and the level of the headings it may draw. A slot reads and writes through them and nothing else. */
export type PageSlotContext = {
  readonly pageId: string;
  readonly fields: readonly string[];
  readonly level: 'h3' | 'h4';
  readonly form: FormStore;
  readonly session: ScopeSession;
  /** The plugin whose page this is. Absent on a page of the host: only a plugin's own views answer a plugin's page. */
  readonly pluginId?: string | undefined;
  /** The id the plugin declared the category under: what its page is told it is. */
  readonly declaredId?: string | undefined;
  /** The page draws no rows of its own below its slots (the category declares `pageOnly`). */
  readonly pageOnly?: boolean | undefined;
  /** The page's declared rows, drawn by the host: what a slot that cannot draw falls back to. */
  readonly rows?: (() => ReactNode) | undefined;
};

/**
 * A view that draws part of a page. It names the declared metadata it answers to in `on`: the page's custom `page`, a `host:` editor the page owns, or a field id the page draws;
 * a page that has any of them gets the slot. Never a page id.
 */
export type PageSlot = {
  readonly id: string;
  readonly on?: readonly string[] | undefined;
  readonly position: SlotPosition;
  /** The page keeps the explanation of each setting in a tip, because a slot of its own says it. */
  readonly helpAs?: 'tip' | undefined;
  readonly render: (context: PageSlotContext) => ReactNode;
};

/** What an editor slot is given: the field as the form holds it, the function that applies a chosen value and the row's standard control, for a slot that cannot draw. */
export type EditorSlotContext = {
  readonly field: FieldState;
  readonly choose: (value: Scalar) => void;
  readonly standard: () => ReactNode;
};

/** A control for the setting that declares `editor: <id>`, drawn in the setting's own row. */
export type EditorSlot = {
  readonly id: string;
  readonly concise?: boolean | undefined;
  /** The control is as wide as the row, under the setting's name. */
  readonly wide?: boolean | undefined;
  readonly rollback?: boolean | undefined;
  readonly render: (context: EditorSlotContext) => ReactElement | null;
};

/** What a policy gives a row: why it is locked and which of its choices are out of reach. */
export type RowRules = {
  readonly disabledReason?: string | undefined;
  readonly unavailableOption?: ((value: Scalar) => boolean) | undefined;
};

/** A rule set for the rows of named fields (a capability of the machine that locks a control). `useRules` is a hook, called by the row it belongs to. */
export type RowPolicy = {
  readonly id: string;
  readonly fields: readonly string[];
  readonly concise?: boolean | undefined;
  /** A concise row that still says its help under its title. */
  readonly helpLine?: boolean | undefined;
  readonly rollback?: boolean | undefined;
  readonly useRules: (fieldId: string, form: FormStore) => RowRules;
};

/** Something drawn at the end of a group, named by the group's section id (`<page>/<group>`). */
export type GroupSlot = {
  readonly id: string;
  readonly render: (context: PageSlotContext) => ReactNode;
};

/** A source of slots made when they are asked for, not before: a plugin's, which cost a bundle. It answers the same object for the same key for as long as it lives, and nothing for a key it does not own. */
export type SlotResolver = {
  readonly editor?: ((id: string) => EditorSlot | undefined) | undefined;
  readonly page?: ((key: string) => PageSlot | undefined) | undefined;
  /** These plugins were reloaded, updated, stopped or removed: what the resolver made for them is stale. Other plugins' stay. */
  readonly fence?: ((pluginIds: readonly string[]) => void) | undefined;
};

export type SlotRegistry = {
  /** The page slots that answer to any of the keys, in registration order, then the resolvers' for each key. */
  pageSlots(keys: readonly string[]): readonly PageSlot[];
  editor(id: string | undefined): EditorSlot | undefined;
  policy(fieldId: string): RowPolicy | undefined;
  group(sectionId: string): GroupSlot | undefined;
  registerPage(slot: PageSlot): () => void;
  registerEditor(slot: EditorSlot): () => void;
  registerPolicy(policy: RowPolicy): () => void;
  registerGroup(slot: GroupSlot): () => void;
  registerResolver(resolver: SlotResolver): () => void;
  /** Tells every resolver which plugins changed. */
  fence(pluginIds: readonly string[]): void;
};

export function createSlotRegistry(): SlotRegistry {
  const pages = new Map<string, PageSlot>();
  const editors = new Map<string, EditorSlot>();
  const policies = new Map<string, RowPolicy>();
  const groups = new Map<string, GroupSlot>();
  const resolvers = new Set<SlotResolver>();
  const add = <T extends { readonly id: string }>(map: Map<string, T>, item: T): (() => void) => {
    map.set(item.id, item);
    return () => {
      if (map.get(item.id) === item) {
        map.delete(item.id);
      }
    };
  };

  return {
    pageSlots: (keys) => {
      const found = [...pages.values()].filter((slot) =>
        (slot.on ?? [slot.id]).some((key) => keys.includes(key)),
      );
      for (const key of keys) {
        for (const resolver of resolvers) {
          const slot = resolver.page?.(key);
          if (slot !== undefined && !found.includes(slot)) {
            found.push(slot);
          }
        }
      }

      return found;
    },
    editor: (id) => {
      if (id === undefined) {
        return undefined;
      }

      for (const resolver of [undefined, ...resolvers]) {
        const slot = resolver === undefined ? editors.get(id) : resolver.editor?.(id);
        if (slot !== undefined) {
          return slot;
        }
      }

      return undefined;
    },
    policy: (fieldId) => [...policies.values()].find((policy) => policy.fields.includes(fieldId)),
    group: (sectionId) => groups.get(sectionId),
    registerPage: (slot) => add(pages, slot),
    registerEditor: (slot) => add(editors, slot),
    registerPolicy: (policy) => add(policies, policy),
    registerGroup: (slot) => add(groups, slot),
    registerResolver: (resolver) => addListener(resolvers, resolver),
    fence: (pluginIds) => {
      for (const resolver of [...resolvers]) {
        resolver.fence?.(pluginIds);
      }
    },
  };
}
