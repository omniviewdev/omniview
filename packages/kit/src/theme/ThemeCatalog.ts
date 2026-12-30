import { DEFAULT_THEME_ID, THEMES, type ThemeScheme } from '../generated/tokenNames';
import {
  compileThemeVariant,
  getBuiltinDefinition,
  type CompiledThemeDefinition,
  type CompileThemeFamily,
  type EffectiveThemeDefinition,
  type ThemeCompileContext,
  type ThemeCompileError,
} from './compiler';
import { builtinContrast } from './resolvedPalette';
import { themeOwnerPrefix, themeVariantOwner, type ThemeOwner } from './themeOwner';
import { compileDefinition, type ThemeAdmissionIssue, type ThemePaint } from './variants';
import { addListener } from '../shared/listen';
import { compareText } from '../shared/values';

export type ThemeCatalogTheme = {
  readonly id: string;
  readonly name: string;
  readonly scheme: ThemeScheme;
  readonly contrast: 'normal' | 'high';
  readonly material: 'any' | 'opaque-only';
  /** The ultimate built-in palette base, absent for built-in themes. */
  readonly base?: string;
  readonly family?: CompiledThemeDefinition['family'];
  /** The encoded plugin owner segment or `user:`, absent for built-in themes. */
  readonly owner?: string;
  readonly ownerKind?: 'plugin' | 'user';
  /** Exact unavailable parent of a personal variant. The scheme default supplies the base. */
  readonly missingParent?: string;
  /** Changes when this theme's stylesheet changes, not when another theme is registered. */
  readonly revision: number;
};

export type ThemeCatalogRefusal = {
  readonly id: string;
  readonly owner?: string;
  readonly issues: ReadonlyArray<ThemeAdmissionIssue | ThemeCompileError>;
};

export type ThemeCatalogReplacement = {
  readonly lifetime?: string | undefined;
  /** A retired variant must not recover stale paint if re-added within the same owner lifetime. */
  readonly variantLifetimes?: Readonly<Record<string, string | undefined>>;
  /** Previously admitted original families, used when a refusal has no local last-good paint. */
  readonly lastAccepted?: ReadonlyArray<{
    readonly family: CompileThemeFamily;
    readonly variants: readonly string[];
  }>;
};

/** An owner snapshot from the host. Plugin IDs do not imply personal ownership. */
export type ThemeCatalogOwnerInput = ThemeCatalogReplacement & {
  readonly ownerID: string;
  readonly ownerKind?: string | undefined;
  readonly families: readonly CompileThemeFamily[];
};

export type ThemeCatalogUpdate = {
  readonly admitted: ReadonlyMap<string, CompiledThemeDefinition>;
  readonly refusals: readonly ThemeCatalogRefusal[];
};

type Entry = {
  readonly lifetime: string | undefined;
  readonly theme: ThemeCatalogTheme;
  readonly definition: CompiledThemeDefinition;
  readonly css: string;
  readonly sheet: CSSStyleSheet | undefined;
};

const builtins: readonly ThemeCatalogTheme[] = THEMES.map((theme) => ({
  ...theme,
  contrast: builtinContrast(theme.id),
  material: 'any',
  revision: 0,
}));
const darkFallback = builtins.find((theme) => theme.id === DEFAULT_THEME_ID)!;
const lightFallback = builtins.find((theme) => theme.id === 'system-light')!;
const retiredSchemeLimit = 256;

function recoverDefinition(
  owner: string,
  familyId: string,
  variantId: string,
  accepted: ThemeCatalogReplacement['lastAccepted'],
) {
  const saved = accepted?.find(
    ({ family, variants }) => family.id === familyId && variants.includes(variantId),
  );
  if (!saved) {
    return undefined;
  }

  const result = compileThemeVariant(saved.family, variantId, { owner });
  return result.ok ? result.definition : undefined;
}

/** Compare the compiler's plain data, including provenance not represented in paint. */
function sameThemeData(left: unknown, right: unknown): boolean {
  if (Object.is(left, right)) {
    return true;
  }

  if (typeof left !== 'object' || left === null || typeof right !== 'object' || right === null) {
    return false;
  }

  if (Array.isArray(left)) {
    if (!Array.isArray(right) || left.length !== right.length) {
      return false;
    }
  } else if (Array.isArray(right)) {
    return false;
  }

  const a = left as Readonly<Record<string, unknown>>;
  const b = right as Readonly<Record<string, unknown>>;
  for (const key in a) {
    if (Object.hasOwn(a, key) && (!Object.hasOwn(b, key) || !sameThemeData(a[key], b[key]))) {
      return false;
    }
  }

  for (const key in b) {
    if (Object.hasOwn(b, key) && !Object.hasOwn(a, key)) {
      return false;
    }
  }

  return true;
}

/** A registry for one window. The registration owns both the picker entry and its scoped stylesheet. */
export class ThemeCatalog {
  /** The encoded plugin owner segment or `user:`. */
  static ownerOf(id: string): string | undefined {
    return themeVariantOwner(id);
  }

  readonly #target: Document | undefined;
  readonly #sheet: typeof CSSStyleSheet | undefined;
  readonly #listeners = new Set<() => void>();
  readonly #retiredSchemes = new Map<string, ThemeScheme>();
  #hint: { readonly id: string; readonly scheme: ThemeScheme } | undefined;
  #entries = new Map<string, Entry>();
  #registrations: WeakSet<Entry> | undefined;
  #snapshot = builtins;
  #revision = 0;

  constructor(target: Document | undefined = globalThis.document) {
    this.#target = target;
    const Sheet = target?.defaultView?.CSSStyleSheet ?? globalThis.CSSStyleSheet;
    if (
      target?.adoptedStyleSheets !== undefined &&
      typeof Sheet?.prototype?.replaceSync === 'function'
    ) {
      this.#sheet = Sheet;
    }
  }

  get documentRoot(): HTMLElement | undefined {
    return this.#target?.documentElement;
  }

  readonly getSnapshot = () => this.#snapshot;

  /** Read the effective palette, optional paint and provenance of this exact variant, not a resolved sibling. */
  readonly getDefinition = (id: string): EffectiveThemeDefinition | undefined =>
    this.#entries.get(id)?.definition ?? getBuiltinDefinition(id);

  readonly subscribe = (listener: () => void) => addListener(this.#listeners, listener);

  /** Preserve the saved variant's scheme without admitting its palette. */
  rememberScheme(id: string, scheme: ThemeScheme): void {
    if (!themeVariantOwner(id) || (this.#hint?.id === id && this.#hint.scheme === scheme)) {
      return;
    }

    this.#hint = { id, scheme };
    this.#notify();
  }

  /** Resolve the requested ID, then an admitted same-scheme sibling, then the scheme default. */
  resolve(id: string, scheme?: ThemeScheme, highContrast = false): ThemeCatalogTheme {
    const requested = this.#entries.get(id)?.theme ?? builtins.find((theme) => theme.id === id);
    const desired =
      scheme ??
      requested?.scheme ??
      this.#retiredSchemes.get(id) ??
      (this.#hint?.id === id ? this.#hint.scheme : undefined);
    if (desired === undefined) {
      return darkFallback;
    }

    const exact = requested?.scheme === desired ? requested : undefined;
    if (exact && (!highContrast || exact.contrast === 'high')) {
      return exact;
    }

    let sibling: ThemeCatalogTheme | undefined;
    if (themeVariantOwner(id)) {
      const familyPrefix = id.slice(0, id.lastIndexOf('/') + 1);
      for (const theme of this.#snapshot) {
        if (theme.scheme !== desired || !theme.id.startsWith(familyPrefix)) {
          continue;
        }

        if (highContrast && theme.contrast === 'high') {
          return theme;
        }

        if (!sibling || (sibling.contrast === 'high' && theme.contrast === 'normal')) {
          sibling = theme;
        }
      }
    }

    return exact ?? sibling ?? (desired === 'light' ? lightFallback : darkFallback);
  }

  /** Register a compiled theme for its owner. Refuse duplicates and invalid definitions. */
  register(definition: CompiledThemeDefinition, owner: ThemeOwner): () => void {
    const { id } = definition;
    if (this.#entries.has(id) || builtins.some((theme) => theme.id === id)) {
      throw new Error(`Theme "${id}" is already registered`);
    }

    const prefix = themeOwnerPrefix(owner);
    const segment = themeVariantOwner(id);
    const personal = typeof owner !== 'string';
    const ownsDefinition = personal
      ? definition.owner?.kind === 'user'
      : definition.owner?.kind === 'plugin' && definition.owner.id === owner;
    if (!prefix || !segment || !id.startsWith(prefix) || !ownsDefinition) {
      throw new Error(`Invalid owner for theme "${id}"`);
    }

    if (this.#target && !this.#sheet) {
      throw new Error('Constructed theme stylesheets are unavailable in this document');
    }

    const paint = compileDefinition(definition);
    if (!paint.ok) {
      throw new Error(
        `Invalid theme "${id}": ${paint.issues.map((issue) => issue.code).join(', ')}`,
      );
    }

    const entry = this.#entry(definition, segment, paint);
    const registrations = (this.#registrations ??= new WeakSet<Entry>());
    registrations.add(entry);
    this.#publish(new Map(this.#entries).set(id, entry));
    return () => {
      if (this.#entries.get(id) === entry && registrations.delete(entry)) {
        const next = new Map(this.#entries);
        next.delete(id);
        this.#publish(next);
      }
    };
  }

  /** Replace one owner's families atomically. Install any referenced plugin owners before personal themes. */
  replace(
    owner: ThemeOwner,
    families: readonly CompileThemeFamily[],
    { lifetime, variantLifetimes, lastAccepted }: ThemeCatalogReplacement = {},
  ): ThemeCatalogUpdate {
    const prefix = themeOwnerPrefix(owner);
    if (!prefix) {
      throw new Error(
        typeof owner === 'string' ? `Invalid theme owner "${owner}"` : 'Invalid theme owner',
      );
    }

    const personal = typeof owner !== 'string';
    const context: ThemeCompileContext = personal
      ? { owner, resolveParent: this.getDefinition }
      : { owner };
    const refusalOwner = personal ? 'user:' : owner;
    const received = new Map<string, CompileThemeFamily | undefined>();
    for (const family of families) {
      for (const variant of family.variants) {
        const id = `${prefix}${family.id}/${variant.id}`;
        received.set(id, received.has(id) ? undefined : family);
      }
    }

    const previous = this.#entries;
    let next = previous;
    const admitted = new Map<string, CompiledThemeDefinition>();
    const refusals: ThemeCatalogRefusal[] = [];
    for (const [id, entry] of previous) {
      if (
        id.startsWith(prefix) &&
        (entry.lifetime !== (variantLifetimes?.[id] ?? lifetime) || !received.has(id))
      ) {
        if (next === previous) {
          next = new Map(previous);
        }

        next.delete(id);
      }
    }

    for (const [id, family] of received) {
      const segment = themeVariantOwner(id);
      if (!segment) {
        refusals.push({ id, owner: refusalOwner, issues: [{ code: 'id_invalid' }] });
        continue;
      }

      if (this.#target && !this.#sheet) {
        refusals.push({ id, owner: refusalOwner, issues: [{ code: 'stylesheets_unavailable' }] });
        continue;
      }

      const variantLifetime = variantLifetimes?.[id] ?? lifetime;
      const existing = previous.get(id);
      const prior = existing?.lifetime === variantLifetime ? existing : undefined;
      const slash = id.lastIndexOf('/');
      const variantId = id.slice(slash + 1);
      const result = family && compileThemeVariant(family, variantId, context);
      let definition = result?.ok ? result.definition : undefined;
      let paint = definition && compileDefinition(definition, true);
      const accepted = definition !== undefined && paint?.ok === true;
      if (!definition || !paint?.ok) {
        const issues =
          result && !result.ok
            ? result.errors
            : paint && !paint.ok
              ? paint.issues
              : [{ code: 'duplicate_id' } as const];
        refusals.push({ id, owner: refusalOwner, issues });
        if (personal) {
          // Refusal must never keep paint inherited from an uninstalled base.
          definition = result && !result.ok ? result.fallback : undefined;
          if (!definition && prior) {
            if (next === previous) {
              next = new Map(previous);
            }

            next.delete(id);
          }
        } else {
          if (prior) {
            continue;
          }

          definition = recoverDefinition(
            owner,
            id.slice(prefix.length, slash),
            variantId,
            lastAccepted,
          );
        }

        paint = definition && compileDefinition(definition, true);
        if (!definition || !paint?.ok) {
          continue;
        }
      }

      const entry = this.#entry(definition, segment, paint, prior, variantLifetime);
      if (accepted) {
        admitted.set(id, entry.definition);
      }

      if (entry === prior) {
        // A successful replacement supersedes the old disposer even when its paint stays mounted.
        this.#registrations?.delete(entry);
        continue;
      }

      if (next === previous) {
        next = new Map(previous);
      }

      next.set(id, entry);
    }

    if (next !== previous) {
      this.#publish(next);
    }

    return { admitted, refusals };
  }

  #entry(
    definition: CompiledThemeDefinition,
    owner: string,
    { css, contrast, material }: ThemePaint,
    prior?: Entry,
    lifetime?: string,
  ): Entry {
    const { id, name, scheme, base, family, missingParent } = definition;
    if (
      prior?.css === css &&
      prior.theme.name === name &&
      prior.theme.base === base &&
      prior.theme.family?.name === family.name &&
      prior.theme.missingParent === missingParent &&
      prior.theme.contrast === contrast &&
      prior.theme.material === material
    ) {
      return sameThemeData(prior.definition, definition) ? prior : { ...prior, definition };
    }

    const theme = {
      id,
      name,
      scheme,
      family,
      owner,
      ownerKind: definition.owner.kind,
      contrast,
      material,
      ...(base !== undefined && { base }),
      ...(missingParent !== undefined && { missingParent }),
    };
    if (prior?.css === css) {
      return { ...prior, theme: { ...theme, revision: prior.theme.revision }, definition };
    }

    let sheet: CSSStyleSheet | undefined;
    if (this.#sheet) {
      sheet = new this.#sheet();
      sheet.replaceSync(css);
    }

    return { lifetime, theme: { ...theme, revision: ++this.#revision }, definition, css, sheet };
  }

  #publish(next: Map<string, Entry>): void {
    let removed: Set<CSSStyleSheet> | undefined;
    for (const [id, { theme, sheet }] of this.#entries) {
      const current = next.get(id);
      if (!current) {
        // Linked edits can rename variants indefinitely. Keep only recent scheme metadata, never retired paint.
        this.#retiredSchemes.delete(id);
        this.#retiredSchemes.set(id, theme.scheme);
        if (this.#retiredSchemes.size > retiredSchemeLimit) {
          const oldest = this.#retiredSchemes.keys().next();
          if (!oldest.done) {
            this.#retiredSchemes.delete(oldest.value);
          }
        }
      }

      if (sheet && current?.sheet !== sheet) {
        (removed ??= new Set()).add(sheet);
      }
    }

    if (this.#target) {
      const adopted = this.#target.adoptedStyleSheets;
      const discarded = removed;
      let replacement = discarded ? adopted.filter((sheet) => !discarded.has(sheet)) : undefined;
      for (const [id, { sheet }] of next) {
        if (sheet && this.#entries.get(id)?.sheet !== sheet) {
          (replacement ??= [...adopted]).push(sheet);
        }
      }

      if (replacement) {
        this.#target.adoptedStyleSheets = replacement;
      }
    }

    this.#entries = next;
    const installed = Array.from(next.values(), ({ theme }) => theme);
    installed.sort((a, b) => compareText(a.id, b.id));
    this.#snapshot = installed.length ? [...builtins, ...installed] : builtins;
    this.#notify();
  }

  #notify(): void {
    for (const listener of this.#listeners) {
      listener();
    }
  }
}
