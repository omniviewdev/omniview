import { isThemeColor, pluginColorDefault, pluginColorProperty } from '../../theme/pluginColor';
import { STATUS_ROLES, type StatusRole } from './roles';

/**
 * A plugin-owned ink for a built-in status. `owner` and `id` are lowercase identifiers (one to 64 letters, digits or hyphens, starting with a letter).
 * A theme can supply the ink for `owner.id`. Otherwise use the active scheme's optional hex default, then the parent ink.
 * The parent still determines the glyph and tint.
 */
export type StatusRefinement = {
  readonly owner: string;
  readonly id: string;
  readonly refines: `status-${StatusRole}`;
  readonly defaults?:
    | { readonly dark?: string | undefined; readonly light?: string | undefined }
    | undefined;
};

function parentRole(value: unknown): StatusRole | undefined {
  if (typeof value !== 'string' || !value.startsWith('status-')) {
    return undefined;
  }

  const role = value.slice('status-'.length) as StatusRole;
  return STATUS_ROLES.includes(role) ? role : undefined;
}

/** Checks an untyped declaration before the host admits a plugin's contribution. */
export function isStatusRefinement(value: unknown): value is StatusRefinement {
  if (
    typeof value !== 'object' ||
    value === null ||
    !('owner' in value) ||
    !('id' in value) ||
    !('refines' in value) ||
    typeof value.owner !== 'string' ||
    typeof value.id !== 'string' ||
    pluginColorProperty(value.owner, value.id) === undefined ||
    parentRole(value.refines) === undefined
  ) {
    return false;
  }

  const defaults = 'defaults' in value ? value.defaults : undefined;
  return (
    defaults === undefined ||
    (typeof defaults === 'object' &&
      defaults !== null &&
      !Array.isArray(defaults) &&
      (!('dark' in defaults) || defaults.dark === undefined || isThemeColor(defaults.dark)) &&
      (!('light' in defaults) || defaults.light === undefined || isThemeColor(defaults.light)))
  );
}

/** Icon-only status surfaces take a role or use the refinement's parent role. */
export function statusRoleOf(
  status: StatusRole | StatusRefinement | undefined,
): StatusRole | undefined {
  return typeof status === 'string' ? status : parentRole(status?.refines);
}

/** The theme override wins; the active CSS scope chooses a validated default or the unrefined ink. */
export function refinementInk(
  role: StatusRole | undefined,
  refinement: StatusRefinement | undefined,
): string | undefined {
  if (role === undefined || refinement?.refines !== `status-${role}`) {
    return undefined;
  }

  const { owner, id } = refinement;
  const property =
    typeof owner === 'string' && typeof id === 'string'
      ? pluginColorProperty(owner, id)
      : undefined;
  if (property === undefined) {
    return undefined;
  }

  const fallback = pluginColorDefault(refinement.defaults, 'var(--_status-role-ink)');
  return fallback === undefined ? `var(${property})` : `var(${property}, ${fallback})`;
}
