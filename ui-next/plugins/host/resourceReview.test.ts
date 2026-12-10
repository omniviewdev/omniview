import type { ResourceAddress } from '@omniviewdev/runtime/ui/v1';
import { expect, it } from 'vitest';
import { reviewAddressMatches } from './resourceReview';

it('requires the declared resource type and both directions of exact scope equality', () => {
  const address: ResourceAddress = { provider: 'acme', authority: 'items', type: 'acme:/items', scope: [{ dimension: 'zone', value: 'north' }], id: 'fixture' };
  const staticRoute = { type: 'acme:/items', identity: { name: 'name', facets: ['zone'] } };
  const dynamicRoute = { type: { param: 'type' }, identity: { name: 'name', facets: ['type', 'zone'] } };
  const params = { name: 'fixture', zone: 'north' };
  expect(reviewAddressMatches(address, staticRoute, params)).toBe(true);
  expect(reviewAddressMatches({ ...address, type: 'acme:/groups' }, staticRoute, params)).toBe(false);
  expect(reviewAddressMatches({ ...address, scope: [] }, staticRoute, params)).toBe(false);
  expect(reviewAddressMatches(address, staticRoute, { name: 'fixture' })).toBe(false);
  expect(reviewAddressMatches(address, dynamicRoute, { ...params, type: 'acme:/items' })).toBe(true);
  expect(reviewAddressMatches(address, dynamicRoute, { ...params, type: 'acme:/groups' })).toBe(false);
  expect(reviewAddressMatches(address, dynamicRoute, params)).toBe(false);
});
