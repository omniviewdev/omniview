import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { subjectOfResource } from './resourceSubject';

// What a target says of the resource its session belongs to, as the subject the tab and the card draw: the keys the host's visual store knows it by, made by the runtime and not by hand, and the glyph of its kind to draw until the store says.

const ADDRESS =
  '["omniview.address.v1","acme","north","acme:/items",[["scope","default"]],"orders-api"]';
const TYPE = { provider: 'acme', type: 'acme:/items' };

describe("the subject of a session's resource", () => {
  it("is the resource's key, its type's key and the kind's glyph", () => {
    expect(subjectOfResource({ icon: 'box', addressKey: ADDRESS, type: TYPE })).toEqual({
      visual: resourceVisualKey(ADDRESS),
      type: typeVisualKey('acme', 'acme:/items'),
      fallback: 'box',
    });
  });

  it('says what it was told and no more: each of the three is its own, and a target that names none is about nothing the store can know', () => {
    expect(subjectOfResource(undefined)).toBeUndefined();
    expect(subjectOfResource({})).toBeUndefined();
    expect(subjectOfResource({ icon: 'box' })).toEqual({ fallback: 'box' });
    expect(subjectOfResource({ addressKey: ADDRESS })).toEqual({
      visual: resourceVisualKey(ADDRESS),
    });
    expect(subjectOfResource({ type: TYPE })).toEqual({
      type: typeVisualKey('acme', 'acme:/items'),
    });
  });

  it('drops what a plugin gave empty and what it gave half (a type of a provider and no type), and keeps the rest', () => {
    expect(
      subjectOfResource({ addressKey: '', type: { provider: 'acme', type: '' }, icon: 'box' }),
    ).toEqual({ fallback: 'box' });
    expect(
      subjectOfResource({ addressKey: ADDRESS, type: { provider: '', type: 'acme:/items' } }),
    ).toEqual({ visual: resourceVisualKey(ADDRESS) });
  });
});
