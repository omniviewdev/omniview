import { describe, expect, it } from 'vitest';
import { address } from './testing';
import { addressKeyOf, addressOfKey, NO_REQUEST, paramsOf, requestOf, sameRequest, titleOf } from './route';

const WIDGET = address('widgets', 'checkout-api', [['region', 'checkout']]);

describe('the address key of a route', () => {
  it('is the host’s canonical tuple: the version, the provider, the authority, the type, the scope as pairs, and the id', () => {
    expect(addressKeyOf(WIDGET)).toBe('["omniview.address.v1","acme","north-authority","widgets",[["region","checkout"]],"checkout-api"]');
  });

  it('reads back to the same address, and writes the scope in order of dimension whatever order it came in', () => {
    const scrambled = address('widgets', 'w', [['zone', 'a'], ['region', 'b']]);
    expect(addressOfKey(addressKeyOf(scrambled))).toEqual({ ...scrambled, scope: [{ dimension: 'region', value: 'b' }, { dimension: 'zone', value: 'a' }] });
    expect(addressOfKey(addressKeyOf(WIDGET))).toEqual(WIDGET);
  });

  it('refuses text the host does not write: another version, the wrong shape, an empty part, a repeated dimension or one too long', () => {
    const refused = [
      '',
      'not json',
      '{}',
      '["omniview.address.v2","acme","a","widgets",[],"w"]',
      '["omniview.address.v1","acme","a","widgets",[]]',
      '["omniview.address.v1","","a","widgets",[],"w"]',
      '["omniview.address.v1","acme","a","","[]","w"]',
      '["omniview.address.v1","acme","a","widgets",[],""]',
      '["omniview.address.v1","acme","a","widgets",[["ns","1"],["ns","2"]],"w"]',
      '["omniview.address.v1","acme","a","widgets",[["ns"]],"w"]',
      '["omniview.address.v1","acme","a","widgets",[],"w"]'.replace('"w"', `"${'x'.repeat(600)}"`),
    ];
    for (const text of refused) {
      expect(addressOfKey(text), text.slice(0, 60)).toBeUndefined();
    }
  });
});

describe('what a route asks for', () => {
  const key = addressKeyOf(WIDGET);

  it('is nothing for a route with no parameters, and everything that is set for one that has them all', () => {
    expect(requestOf({})).toEqual({ request: NO_REQUEST, ignored: [] });
    expect(requestOf({ plugin: 'acme', connection: 'north', resource: key, at: '1764931338000000', depth: '3' })).toEqual({
      request: { plugin: 'acme', connection: 'north', resource: WIDGET, at: '1764931338000000', depth: 3, view: 'explore' },
      ignored: [],
    });
  });

  it('has a default for every field a route can set, so that a request made from it (a plugin showing a resource) never lacks one and writes nothing the person did not choose', () => {
    const all = requestOf({ plugin: 'acme', connection: 'north', resource: key, at: '1764931338000000', depth: '3', compare: 'live', view: 'history' }).request;
    expect(Object.keys(NO_REQUEST).sort()).toEqual(Object.keys(all).sort());
    expect(Object.keys(requestOf({}).request).sort()).toEqual(Object.keys(NO_REQUEST).sort());
    expect(paramsOf(NO_REQUEST)).toEqual({});
  });

  it('reads a depth that is a number as well as text, from 1 to 5', () => {
    expect(requestOf({ depth: 5 }).request.depth).toBe(5);
    expect(requestOf({ depth: '1' }).request.depth).toBe(1);
  });

  it('ignores a parameter it cannot read and says which, so a link never opens on now, or on another resource, without a word', () => {
    expect(requestOf({ resource: 'nonsense', at: '12.5', depth: '9', view: 'timeline' })).toEqual({ request: NO_REQUEST, ignored: ['resource', 'at', 'depth', 'view'] });
    expect(requestOf({ depth: '0' }).ignored).toEqual(['depth']);
    expect(requestOf({ depth: 2.5 }).ignored).toEqual(['depth']);
    expect(requestOf({ at: '-5' }).ignored).toEqual(['at']);
  });

  it('does not mistake an absent or empty parameter for one it could not read', () => {
    expect(requestOf({ resource: '', at: '', depth: '', view: '' }).ignored).toEqual([]);
  });

  it('is the same route when written again: only what is set, in text', () => {
    const request = { plugin: 'acme', connection: 'north', resource: WIDGET, at: '1764931338000000', depth: 3, compare: undefined, view: 'history' as const };
    expect(paramsOf(request)).toEqual({ plugin: 'acme', connection: 'north', resource: key, at: '1764931338000000', depth: '3', view: 'history' });
    expect(requestOf(paramsOf(request)).request).toEqual(request);
    expect(paramsOf(NO_REQUEST)).toEqual({});
  });

  it('opens on Explore, which it does not write: only another view is in the route', () => {
    expect(requestOf({ plugin: 'acme', connection: 'north' }).request.view).toBe('explore');
    expect(requestOf({ view: 'explore' }).request.view).toBe('explore');
    expect(requestOf({ view: 'history' }).request.view).toBe('history');
    expect(paramsOf({ ...NO_REQUEST, plugin: 'acme', connection: 'north', view: 'explore' })).toEqual({ plugin: 'acme', connection: 'north' });
  });

  it('names a comparison by its two ends, the earlier first, and says so when it cannot', () => {
    expect(requestOf({ at: '100', compare: '200' }).request).toMatchObject({ at: '100', compare: '200' });
    expect(requestOf({ at: '100', compare: 'live' }).request).toMatchObject({ at: '100', compare: 'live' });
    expect(requestOf({ at: '300', compare: '200' }).request).toMatchObject({ at: '200', compare: '300' });
    expect(requestOf({ compare: '200' })).toMatchObject({ request: { at: undefined, compare: undefined }, ignored: ['compare'] });
    expect(requestOf({ at: '100', compare: 'soon' })).toMatchObject({ request: { at: '100', compare: undefined }, ignored: ['compare'] });
    expect(paramsOf({ ...NO_REQUEST, at: '100', compare: 'live' })).toEqual({ at: '100', compare: 'live' });
  });
});

describe('two requests', () => {
  it('are the same when every part is, the resource by its address and not by its object', () => {
    const one = { ...NO_REQUEST, plugin: 'acme', connection: 'north', resource: address('widgets', 'w', [['a', '1']]) };
    expect(sameRequest(one, { ...one, resource: address('widgets', 'w', [['a', '1']]) })).toBe(true);
    expect(sameRequest(one, { ...one, resource: address('widgets', 'x', [['a', '1']]) })).toBe(false);
    expect(sameRequest(one, { ...one, resource: undefined })).toBe(false);
    expect(sameRequest(one, { ...one, at: '5' })).toBe(false);
    expect(sameRequest(one, { ...one, depth: 3 })).toBe(false);
    expect(sameRequest(one, { ...one, view: 'history' })).toBe(false);
    expect(sameRequest(one, { ...one, connection: 'south' })).toBe(false);
    expect(sameRequest(NO_REQUEST, NO_REQUEST)).toBe(true);
  });
});

describe('what the tab says', () => {
  it('is the page’s name, and the resource’s when the route names one it can read', () => {
    expect(titleOf({ params: {} })).toBe('Graph');
    expect(titleOf({ params: { resource: addressKeyOf(WIDGET) } })).toBe('Graph · checkout-api');
    expect(titleOf({ params: { resource: 'nonsense' } })).toBe('Graph');
  });
});
