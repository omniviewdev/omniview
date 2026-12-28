import { BRAND_MARK_IDS, isBrandMarkId } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { KINDS } from './kinds';
import { BRANDED_KINDS, BRANDED_TYPES, brandOf, brandOfType } from './brands';

describe('brandOf', () => {
  it("names the mark of a kind that is one brand's product", () => {
    expect(brandOf('db.postgres')).toBe('postgresql');
    expect(brandOf('k8s.token')).toBe('kubernetes');
    expect(brandOf('k8s.client-cert')).toBe('kubernetes');
    expect(brandOf('aws.access-keys')).toBe('amazonwebservices');
    expect(brandOf('aws.session')).toBe('amazonwebservices');
    expect(brandOf('git.https')).toBe('git');
  });

  it("names the mark of every kind of the catalog that is one brand's product, and of no other", () => {
    const generic = [
      'db.login',
      'db.uri',
      'ssh.key',
      'ssh.cert',
      'ssh.password',
      'generic.login',
      'generic.basic',
      'generic.api-key',
      'generic.bearer',
      'generic.oauth-client',
      'generic.oauth-tokens',
      'generic.tls',
      'generic.secret',
      'generic.env',
    ];
    expect(
      KINDS.filter((kind) => brandOf(kind.id) === undefined)
        .map((kind) => kind.id)
        .sort(),
    ).toEqual([...generic].sort());
  });

  it("names the mark of a type that is one brand's product", () => {
    expect(brandOfType('core.aws-credentials/v1')).toBe('amazonwebservices');
    for (const type of [
      'core.bearer/v1',
      'core.basic/v1',
      'core.x509/v1',
      'toString',
      '__proto__',
      '',
    ]) {
      expect(brandOfType(type), type).toBeUndefined();
    }
  });

  it("names no mark for a generic kind or type: a brand mark is never on a type that is not clearly that brand's", () => {
    for (const kind of [
      'db.login',
      'db.uri',
      'generic.login',
      'core.basic/v1',
      'core.bearer/v1',
      'core.opaque/v1',
      'ssh.key',
      '',
    ]) {
      expect(brandOf(kind), kind).toBeUndefined();
    }
  });

  it('is not fooled by the names of Object.prototype', () => {
    for (const kind of ['toString', 'constructor', '__proto__', 'hasOwnProperty']) {
      expect(brandOf(kind), kind).toBeUndefined();
    }
  });

  it('lists only marks the kit draws: a mark the kit lacks would silently draw the glyph', () => {
    expect(BRANDED_KINDS.length).toBeGreaterThan(0);
    for (const type of BRANDED_TYPES) {
      expect(BRAND_MARK_IDS, type).toContain(brandOfType(type));
    }

    for (const kind of BRANDED_KINDS) {
      const brand = brandOf(kind);
      expect(isBrandMarkId(brand), `${kind} -> ${String(brand)}`).toBe(true);
      expect(BRAND_MARK_IDS, kind).toContain(brand);
    }
  });
});
