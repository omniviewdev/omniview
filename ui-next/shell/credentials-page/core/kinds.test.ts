import { describe, expect, it } from 'vitest';
import { BRANDED_KINDS } from './brands';
import { SAY } from './entry';
import { CATEGORIES, KINDS, categoryOf, kindOf, tileOfKind } from './kinds';

// The SDK's canonical types as of v0.35 (`credential.presentation.v1`): each type's fields, and whether a field must be entered. The catalog is held to it: a kind names a type that exists, and only fields that the type has.
const CANONICAL: Readonly<
  Record<string, Readonly<Record<string, { readonly required: boolean }>>>
> = {
  'core.bearer/v1': { token: { required: true } },
  'core.basic/v1': { username: { required: true }, password: { required: true } },
  'core.x509/v1': { certificate_chain: { required: true }, private_key: { required: true } },
  'core.ssh-key/v1': { private_key: { required: true } },
  'core.ssh-cert/v1': { certificate: { required: true }, private_key: { required: true } },
  'core.oauth-token-set/v1': {
    access_token: { required: true },
    refresh_token: { required: false },
    token_type: { required: true },
  },
  'core.opaque/v1': { value: { required: true } },
  'core.aws-credentials/v1': {
    access_key_id: { required: true },
    secret_access_key: { required: true },
    session_token: { required: false },
  },
};

describe('the catalog of kinds', () => {
  it('names a type of the SDK and only fields that the type has, for every kind', () => {
    for (const kind of KINDS) {
      const type = CANONICAL[kind.type];
      expect(type, `${kind.id} names a type of the SDK`).toBeDefined();
      for (const name of Object.keys(kind.fields)) {
        expect(
          Object.hasOwn(type ?? {}, name),
          `${kind.id} names the field ${name} of ${kind.type}`,
        ).toBe(true);
      }
    }
  });

  it('has a kind for every type of the SDK, so that every type a person may enter can be chosen', () => {
    for (const type of Object.keys(CANONICAL)) {
      expect(
        KINDS.some((kind) => kind.type === type),
        `a kind of ${type}`,
      ).toBe(true);
    }
  });

  it("gives every kind an id and a title of its own, in a category of the SDK's closed list", () => {
    expect(new Set(KINDS.map((kind) => kind.id)).size).toBe(KINDS.length);
    expect(new Set(KINDS.map((kind) => kind.title)).size).toBe(KINDS.length);
    for (const kind of KINDS) {
      expect(categoryOf(kind.category), `${kind.id} is in a category`).toBe(kind.category);
      expect(tileOfKind(kind).icon).not.toBe('');
    }
  });

  it('keeps the categories in a closed list of unique ids, every one with a kind', () => {
    expect(new Set(CATEGORIES.map((category) => category.id)).size).toBe(CATEGORIES.length);
    for (const category of CATEGORIES) {
      expect(
        KINDS.some((kind) => kind.category === category.id),
        `${category.id} has a kind`,
      ).toBe(true);
    }

    expect(categoryOf('constructor')).toBeUndefined();
    expect(categoryOf('')).toBeUndefined();
  });

  it('only tightens what its type declares: it hides a field only where the field may be left empty, makes required only a field that was not, and names only sections that it has (what a kind may not do to a secret is held at `applyKind`, in `gallery.test.ts`)', () => {
    for (const kind of KINDS) {
      const type = CANONICAL[kind.type] ?? {};
      for (const [name, preset] of Object.entries(kind.fields)) {
        if (preset.hidden === true) {
          expect(type[name]?.required, `${kind.id} hides ${name}, which may be left empty`).toBe(
            false,
          );
          expect(
            preset.required,
            `${kind.id} does not hide a field it makes required`,
          ).toBeUndefined();
        }

        if (preset.required === true) {
          expect(type[name]?.required, `${kind.id} makes ${name} required, which it was not`).toBe(
            false,
          );
        }

        if (preset.group !== undefined) {
          expect(
            kind.groups?.some((group) => group.name === preset.group),
            `${kind.id} names a section it does not have: ${preset.group}`,
          ).toBe(true);
        }
      }
    }
  });

  it("holds every text to the bounds a plugin's are held to, and a prefix line to one that fits under a field", () => {
    for (const kind of KINDS) {
      expect(kind.title.length, `${kind.id} title`).toBeLessThanOrEqual(SAY.title);
      expect(kind.description.length, `${kind.id} description`).toBeLessThanOrEqual(
        SAY.description,
      );
      for (const group of kind.groups ?? []) {
        expect(group.title.length).toBeLessThanOrEqual(SAY.group);
      }

      for (const preset of Object.values(kind.fields)) {
        expect(preset.label?.length ?? 0).toBeLessThanOrEqual(SAY.label);
        expect(preset.help?.length ?? 0).toBeLessThanOrEqual(SAY.help);
        expect(preset.placeholder?.length ?? 0).toBeLessThanOrEqual(SAY.placeholder);
        expect(preset.initial?.length ?? 0).toBeLessThanOrEqual(SAY.initial);
        expect(preset.starts?.say.length ?? 0).toBeLessThanOrEqual(80);
        expect(preset.starts?.with.length ?? 1).toBeGreaterThan(0);
      }
    }
  });

  it('is the catalog that the brand marks are for: every kind a mark names is a kind of the catalog', () => {
    for (const id of BRANDED_KINDS) {
      expect(kindOf(id), `${id} is a kind`).toBeDefined();
    }
  });

  it('finds a kind by its id, and nothing by a name an object has', () => {
    expect(kindOf('aws.session')?.title).toBe('AWS temporary credentials');
    expect(kindOf('constructor')).toBeUndefined();
    expect(kindOf('')).toBeUndefined();
  });
});
