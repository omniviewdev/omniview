import { LoadingRegion } from '@omniviewdev/kit';
import { reloadable } from '../../../page/reloadable';

// The host's page of one object is loaded when a route names one.
export const SchemaObjectGate = reloadable(
  async () => (await import('./detail')).SchemaObject,
  <LoadingRegion label="the page" />,
);
