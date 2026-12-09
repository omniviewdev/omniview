import { BRAND_MARK_IDS, isBrandMarkId } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { BRANDED_KINDS, brandOf } from './brands';

describe('brandOf', () => {
  it('names the mark of a kind that is one brand\'s product', () => {
    expect(brandOf('db.postgres')).toBe('postgresql');
    expect(brandOf('k8s.token')).toBe('kubernetes');
    expect(brandOf('k8s.client-cert')).toBe('kubernetes');
  });

  it('names no mark for a generic kind or type: a brand mark is never on a type that is not clearly that brand\'s', () => {
    for (const kind of ['db.login', 'db.uri', 'generic.login', 'core.basic/v1', 'core.bearer/v1', 'core.opaque/v1', 'core.aws-credentials/v1', 'aws.access-keys', 'ssh.key', '']) {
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
    for (const kind of BRANDED_KINDS) {
      const brand = brandOf(kind);
      expect(isBrandMarkId(brand), `${kind} -> ${String(brand)}`).toBe(true);
      expect(BRAND_MARK_IDS, kind).toContain(brand);
    }
  });
});
