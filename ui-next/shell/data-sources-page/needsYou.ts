import { datasourcesClient } from './service';
import type { DatasourcesClient } from './types';

/** Tells how many sources fail or give no answer, by what the host has heard of them: it reads no source. Answers what stops it. */
export function followNeeds(tell: (count: number) => void, client: Pick<DatasourcesClient, 'health' | 'onHealth'> = datasourcesClient): () => void {
  let asked = 0;
  const read = () => {
    asked += 1;
    const mine = asked;
    void client.health().then((health) => {
      // An answer that was overtaken says nothing of what is so now.
      if (mine === asked) {
        tell(health.filter(({ since, unansweredSince }) => since !== 0 || unansweredSince !== 0).length);
      }
    }, (error: unknown) => {
      console.warn('[data-sources] the health of the sources could not be read', error);
    });
  };

  const stop = client.onHealth(read);
  read();
  return () => {
    asked += 1;
    stop();
  };
}
