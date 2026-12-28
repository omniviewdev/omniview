import { lazy, useState, type ComponentType } from 'react';
import { lazyPart } from '../pages/lazyPart';
import type { SchemaListProps } from './list';

// The list of a custom type is a part of its own, asked for ahead of the first one: a part that suspends is revealed late, as React holds a reveal back, and a list that is asked for when it is drawn suspends.

const load = lazyPart(async () => import('./list'));
let loaded: ComponentType<SchemaListProps> | undefined;
const Deferred = lazy(async () => ({ default: (await load()).SchemaList }));

/** Loads the list where nothing waits for it: a load that failed is asked for again by the list that needs it. */
export function preloadSchemaList(): void {
  load().then(
    ({ SchemaList }) => {
      loaded = SchemaList;
    },
    () => undefined,
  );
}

/** The list, at once where its part is here. One that is mounted keeps what it was mounted with. */
export function SchemaListPart(props: SchemaListProps) {
  const [List] = useState(() => loaded ?? Deferred);
  return <List {...props} />;
}
