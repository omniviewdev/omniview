import { LoadingRegion } from '@omniviewdev/kit';
import { lazy, Suspense, useState } from 'react';
import type { SchemaObjectProps } from './detail';

// The host's page of one object is loaded when a route names one. A load that failed is not kept: the page that is drawn next, as by the Retry of its boundary, loads it anew.
const load = () => lazy(async () => import('./detail').then(({ SchemaObject: page }) => ({ default: page })).catch((error: unknown) => {
  Page = load();
  throw error;
}));
let Page = load();

export function SchemaObjectGate(props: SchemaObjectProps) {
  // The one this page began with, which a failure of it does not change under it.
  const [Held] = useState(() => Page);
  return <Suspense fallback={<LoadingRegion label="the page" />}><Held {...props} /></Suspense>;
}
