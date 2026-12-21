import type { FormStore } from '../../core/fields';

// Presentation of the host's material settings. The host snapshot owns the labels, options, values and defaults.
export const WINDOW_MATERIAL = 'appearance.windowMaterial';
export const GLASS_STYLE = 'appearance.glassStyle';
export const SURFACE_OPACITIES = ['appearance.chromeOpacity', 'appearance.contentOpacity', 'appearance.menuOpacity', 'appearance.sheetOpacity'] as const;
export const MATERIAL_FIELDS = [WINDOW_MATERIAL, GLASS_STYLE, ...SURFACE_OPACITIES] as const;

/** A group reset can restore an inactive surface, but cannot bypass a policy lock or race another write to the group. */
export function materialResetBlock(form: FormStore): string | undefined {
  let modified = false;
  for (const id of MATERIAL_FIELDS) {
    const field = form.field(id);
    if (!field || field.readonly || field.default === undefined) {
      return 'Unavailable.';
    }

    if (field.busy) {
      return 'Save in progress.';
    }

    if (field.lock && (id === WINDOW_MATERIAL || field.lock.source !== 'condition')) {
      return field.lock.reason;
    }

    modified ||= field.modified;
  }

  return modified ? undefined : 'Already at defaults.';
}
