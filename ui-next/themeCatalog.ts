import {
  ThemeCatalog,
  type CompiledThemeDefinition,
  type EffectiveThemeDefinition,
  type ThemeCatalogRefusal,
  type ThemeCatalogOwnerInput,
} from '@omniviewdev/kit';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { useEffect, useRef, useState } from 'react';
import * as ThemeService from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice';
import type { ThemeSelection } from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';
import { dropCompiledThemeCache, writeCompiledThemeCache } from './themePaintCache';

type ThemeOwnerRead = ThemeCatalogOwnerInput & { readonly revision: string };

const userOwner = { kind: 'user' } as const;
const userKey = 'user:';
const pluginPrefix = 'plugin:';
const pluginKey = (id: string) => `${pluginPrefix}${id}`;

type AdmittedOwner = {
  readonly revision: string;
  readonly admitted: ReadonlyMap<string, CompiledThemeDefinition>;
  readonly parents?: ReadonlyMap<string, EffectiveThemeDefinition | undefined>;
};

// A null entry owns preloaded paint but has not received the full owner snapshot.
type CatalogOwners = ReadonlyMap<string, AdmittedOwner | null>;

export type ThemeCatalogRead = {
  readonly revision: string;
  readonly owners: readonly ThemeOwnerRead[];
  readonly lastSelected?: { readonly id: string; readonly scheme: string } | null;
};

export type ThemeCatalogSeed = { readonly catalog: ThemeCatalog; readonly owners: CatalogOwners };

export type ThemeCatalogSource = {
  readonly read: () => Promise<ThemeCatalogRead>;
  readonly changed: (refresh: () => void) => () => void;
  readonly confirm?: (
    id: string,
    revision: string,
    selection: ThemeSelection,
    admitted: boolean,
  ) => Promise<void>;
  readonly writeCache?: (
    id: string,
    revision: string,
    selection: ThemeSelection,
    colors: Readonly<Record<string, string>>,
  ) => Promise<void>;
  readonly dropCache?: (id: string, revision: string, selection: ThemeSelection) => Promise<void>;
  readonly report?: (
    owner: string,
    revision: string,
    refusals: readonly ThemeCatalogRefusal[],
  ) => void;
};

const maxReportIssues = 8;

export const hostThemeCatalogSource: ThemeCatalogSource = {
  read: ThemeService.ListThemeFamilies,
  changed: (refresh) => Events.On('themes/changed', refresh),
  confirm: ThemeService.ConfirmThemeAppearance,
  writeCache: writeCompiledThemeCache,
  dropCache: dropCompiledThemeCache,
  report: (owner, revision, refusals) => {
    const reports = refusals.map((refusal) => {
      const issues: Array<{ code: string; detail?: string }> = [];
      for (const issue of refusal.issues) {
        const code = issue.code;
        const detail =
          'finding' in issue
            ? `${issue.finding.foreground}/${issue.finding.background}`
            : code === 'metadata_invalid'
              ? issue.field
              : undefined;
        issues.push({ code, ...(detail && { detail }) });
        if (issues.length === maxReportIssues) {
          break;
        }
      }

      return { id: refusal.id, issues };
    });
    void ThemeService.ReportThemeRefusals(owner, revision, reports).catch(() => {
      // A disconnected diagnostic sink must not change admission or paint.
    });
  },
};

function rememberScheme(catalog: ThemeCatalog, hint: ThemeCatalogRead['lastSelected']) {
  if (hint?.scheme === 'light' || hint?.scheme === 'dark') {
    catalog.rememberScheme(hint.id, hint.scheme);
  }
}

function replaceUser(
  catalog: ThemeCatalog,
  owner: ThemeOwnerRead,
  previous: AdmittedOwner | null | undefined,
): AdmittedOwner {
  if (previous?.revision === owner.revision && previous.parents) {
    let changed = false;
    for (const [id, definition] of previous.parents) {
      if (catalog.getDefinition(id) !== definition) {
        changed = true;
        break;
      }
    }

    if (!changed) {
      return previous;
    }
  }

  const parents = new Map<string, EffectiveThemeDefinition | undefined>();
  for (const family of owner.families) {
    for (const variant of family.variants) {
      if (variant.extends?.startsWith('theme:plugin:')) {
        const id = variant.extends.slice(6);
        if (!parents.has(id)) {
          parents.set(id, catalog.getDefinition(id));
        }
      }
    }
  }

  const { admitted } = catalog.replace(userOwner, owner.families, owner);
  return { revision: owner.revision, admitted, parents };
}

/** Prepare the selected families for the React handoff, not the full installed catalog. */
export function preloadThemeCatalog(read: ThemeCatalogRead, target: Document): ThemeCatalogSeed {
  const catalog = new ThemeCatalog(target);
  rememberScheme(catalog, read.lastSelected);
  const owners = new Map<string, null>();
  let personal: ThemeOwnerRead | undefined;
  for (const owner of read.owners) {
    if (owner.ownerKind === 'user') {
      personal = owner;
    } else {
      catalog.replace(owner.ownerID, owner.families, owner);
      owners.set(pluginKey(owner.ownerID), null);
    }
  }

  if (personal) {
    catalog.replace(userOwner, personal.families, personal);
    owners.set(userKey, null);
  }

  return { catalog, owners };
}

export function useThemeCatalog(
  source = hostThemeCatalogSource,
  selection?: ThemeSelection,
  seed?: ThemeCatalogSeed,
) {
  const [catalog] = useState(() => seed?.catalog ?? new ThemeCatalog());
  const owners = useRef<CatalogOwners | undefined>(seed?.owners);
  const selected = useRef<{
    selection: ThemeSelection | undefined;
    confirm: (() => void) | undefined;
  }>({ selection: undefined, confirm: undefined });

  useEffect(() => {
    const state = selected.current;
    let generation = 0;
    let live = true;
    let revision: string | undefined;
    let attempt:
      | { readonly id: string; readonly revision: string; readonly selection: ThemeSelection }
      | undefined;

    const confirm = () => {
      const request = state.selection;
      if (!request || revision === undefined || (!source.confirm && !source.dropCache)) {
        return;
      }

      const scheme =
        request.scheme === 'dark' || request.scheme === 'light' ? request.scheme : undefined;
      const { id, owner, ownerKind } = catalog.resolve(request.id, scheme, request.highContrast);
      if (attempt?.selection === request && attempt.revision === revision && attempt.id === id) {
        return;
      }

      const key =
        ownerKind === 'user'
          ? userKey
          : owner === undefined
            ? undefined
            : pluginKey(decodeURIComponent(owner));
      let definition = key === undefined ? undefined : owners.current?.get(key)?.admitted.get(id);
      if (definition?.missingParent) {
        definition = undefined;
      } else if (definition?.parent) {
        const parent = catalog.getDefinition(definition.parent);
        // A retained last-good plugin palette can still be shown, but it is
        // not proof that the current candidate or its dependent paint was admitted.
        if (
          parent?.owner.kind !== 'plugin' ||
          !owners.current?.get(pluginKey(parent.owner.id))?.admitted.has(parent.id)
        ) {
          definition = undefined;
        }
      }

      const ticket = { id, revision, selection: request };
      attempt = ticket;
      const commit = async () => {
        await source.confirm?.(id, ticket.revision, request, definition !== undefined);
        if (
          !live ||
          attempt !== ticket ||
          state.selection !== request ||
          revision !== ticket.revision
        ) {
          return;
        }

        if (definition && source.confirm && source.writeCache) {
          const colors = Object.keys(definition.pluginColors).length
            ? { ...definition.colors, ...definition.pluginColors }
            : definition.colors;
          await source.writeCache(id, ticket.revision, request, colors);
        } else if (owner === undefined) {
          await source.dropCache?.(id, ticket.revision, request);
        }
        // Last-good paint stays available, but cannot confirm or overwrite the refused candidate's cache.
      };

      void commit().catch(() => {
        if (attempt === ticket) {
          attempt = undefined;
        }
      });
    };

    state.confirm = confirm;
    const refresh = () => {
      const ticket = ++generation;
      void source.read().then(
        (next) => {
          if (!live || ticket !== generation) {
            return;
          }

          rememberScheme(catalog, next.lastSelected);
          if (next.revision !== revision) {
            const previous = owners.current;
            const current = new Map<string, AdmittedOwner>();
            let personal: ThemeOwnerRead | undefined;
            for (const owner of next.owners) {
              if (owner.ownerKind === 'user') {
                personal = owner;
                continue;
              }

              const key = pluginKey(owner.ownerID);
              const prior = previous?.get(key);
              if (prior?.revision === owner.revision) {
                current.set(key, prior);
                continue;
              }

              const { admitted, refusals } = catalog.replace(owner.ownerID, owner.families, owner);
              current.set(key, { revision: owner.revision, admitted });
              if (refusals.length) {
                source.report?.(owner.ownerID, owner.revision, refusals);
              }
            }

            if (previous) {
              for (const key of previous.keys()) {
                if (key !== userKey && !current.has(key)) {
                  catalog.replace(key.slice(pluginPrefix.length), []);
                }
              }
            }

            if (personal) {
              current.set(userKey, replaceUser(catalog, personal, previous?.get(userKey)));
            } else if (previous?.has(userKey)) {
              catalog.replace(userOwner, []);
            }

            owners.current = current;
            revision = next.revision;
            attempt = undefined;
          }

          confirm();
        },
        () => {
          // A lost host connection does not erase the last catalog. Reconnect asks again.
        },
      );
    };

    const stop = source.changed(refresh);
    const disconnect = onEventsReconnect(() => {
      attempt = undefined;
      refresh();
    });
    refresh();

    return () => {
      live = false;
      state.confirm = undefined;
      stop();
      disconnect();
      // StrictMode re-subscribes in the same turn. Keep the supplied paint through that handoff.
      queueMicrotask(() => {
        if (state.confirm) {
          return;
        }

        if (owners.current) {
          for (const key of owners.current.keys()) {
            catalog.replace(key === userKey ? userOwner : key.slice(pluginPrefix.length), []);
          }
        }

        owners.current = undefined;
      });
    };
  }, [catalog, source]);

  useEffect(() => {
    selected.current.selection = selection;
    selected.current.confirm?.();
  }, [selection]);

  return catalog;
}
