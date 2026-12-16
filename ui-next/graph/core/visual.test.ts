import { visualOf } from '@omniviewdev/runtime/api';
import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { addressKeyOf } from '../route';
import { address, resource } from '../testing';

describe('what a resource of the graph draws', () => {
  it('is the visual the host assigns to this very resource, found by the address key the history gives it, then the visual of its kind, then the box', () => {
    const found = resource('widgets', 'w1', [['region', 'checkout']]);
    const key = addressKeyOf(address('widgets', 'w1', [['region', 'checkout']]));

    expect(found.addressKey).toBe(key);
    expect(visualOf(found)).toEqual({ visual: resourceVisualKey(key), type: typeVisualKey('acme', 'widgets'), fallback: 'box' });
  });
});
