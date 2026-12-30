import { useEffect, useRef } from 'react';
import type { Datasource, DatasourcesClient, Target, TestResult } from '../types';

/** What the host refused of a source as typed, and the values it was asked of. */
export type Refused = { readonly of: string; readonly result: TestResult | null };

/**
 * What a built-in would refuse of a source as it is typed, for its field to say it before any test. An address that passes the page's own checks can be refused only
 * where it is plain HTTP, so only then is the host asked: it asks no person and sends nothing. `address` is empty while it is not one.
 */
export function useRefusal(
  client: DatasourcesClient,
  target: Target | undefined,
  datasource: Datasource | undefined,
  address: string,
  held: Refused | undefined,
  keep: (refused: Refused) => void,
): TestResult | undefined {
  const of =
    target !== undefined && datasource !== undefined && address.toLowerCase().startsWith('http:')
      ? JSON.stringify([target, datasource])
      : undefined;
  const asked = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (of === undefined || held?.of === of || asked.current === of) {
      return;
    }

    asked.current = of;
    // Not answered: the test says it, as it always has.
    void client.refusal(target!, datasource!).then(
      (result) => {
        // An answer that was overtaken says nothing of what is typed now.
        if (asked.current === of) {
          keep({ of, result });
        }
      },
      (error: unknown) => {
        console.warn('[data-sources] the settings could not be checked', error);
      },
    );
  }, [of, held, client, target, datasource, keep]);
  return of !== undefined && held?.of === of ? (held.result ?? undefined) : undefined;
}
