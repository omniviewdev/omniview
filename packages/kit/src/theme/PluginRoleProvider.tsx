import { createContext, useContext, useMemo, type ReactNode } from 'react';
import { THEME_TOKEN_PREFIX } from '../generated/themePalettes';
import { isStatusRefinement, type StatusRefinement } from '../components/Status/refinement';
import { pluginColorDefault, pluginColorProperty } from './pluginColor';
import { isColorRole } from './resolvedPalette';
import { tokenVar } from './tokenVar';

/** The manifest declarations the host projects for one active plugin. */
export type PluginRoleOwner = {
  readonly id: string;
  readonly roles: ReadonlyArray<{
    readonly id: string;
    readonly description?: string | undefined;
    readonly derive?: string | undefined;
    readonly refines?: string | undefined;
    readonly default?:
      | { readonly dark?: string | undefined; readonly light?: string | undefined }
      | null
      | undefined;
  }>;
};

export type PluginRoleValue = {
  /** A CSS color: the scoped theme override, the scheme default, or the effective parent role. */
  readonly color: string;
  /** The handle for Status and other status glyphs, only for roles declared with refines. */
  readonly refinement?: StatusRefinement;
};

type Roles = ReadonlyMap<string, PluginRoleValue | undefined>;
const PluginRoles = createContext<Roles | undefined>(undefined);

function resolveRole(
  owner: string,
  { id, derive, refines, default: defaults }: PluginRoleOwner['roles'][number],
): PluginRoleValue | undefined {
  const property = pluginColorProperty(owner, id);
  if (property === undefined) {
    return undefined;
  }

  let parent = derive;
  let refinement: StatusRefinement | undefined;
  if (refines !== undefined) {
    const candidate = { owner, id, refines, defaults: defaults ?? undefined };
    if (derive !== undefined || !isStatusRefinement(candidate)) {
      return undefined;
    }

    refinement = candidate;
    parent = refinement.refines;
  }

  if (parent === undefined || !isColorRole(parent)) {
    return undefined;
  }

  const base = tokenVar(`${THEME_TOKEN_PREFIX}${parent}`);
  const color = `var(${property}, ${pluginColorDefault(defaults, base) ?? base})`;
  return refinement === undefined ? { color } : { color, refinement };
}

/** Publish the host's complete active-owner snapshot without writing any tokens. */
export function PluginRoleProvider({
  owners,
  children,
}: {
  readonly owners: readonly PluginRoleOwner[];
  readonly children?: ReactNode;
}) {
  const roles = useMemo(() => {
    if (owners.length === 0) {
      return undefined;
    }

    const values = new Map<string, PluginRoleValue | undefined>();
    for (const { id: owner, roles: declarations } of owners) {
      for (const declaration of declarations) {
        const key = `${owner}.${declaration.id}`;
        values.set(key, values.has(key) ? undefined : resolveRole(owner, declaration));
      }
    }

    return values;
  }, [owners]);
  return <PluginRoles.Provider value={roles}>{children}</PluginRoles.Provider>;
}

/** Read a declared role by its manifest owner and local ID. Missing owners and roles return undefined. */
export function usePluginRole(owner: string, id: string): PluginRoleValue | undefined {
  return useContext(PluginRoles)?.get(`${owner}.${id}`);
}
