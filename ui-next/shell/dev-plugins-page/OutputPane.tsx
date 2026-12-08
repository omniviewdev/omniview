import { LogView } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { Output } from './output';
import styles from './DevPluginsPage.module.css';
import { OUTPUT_LABEL } from './core/words';

// The development output of one plugin, drawn by the kit's log view over the feed `output.ts` keeps. It reads while it is mounted: the card mounts it only while its Output section is open, and a page that is hidden lets go of it (React releases the effects of what it hides), so
// a plugin's output costs the window nothing while nobody looks at it. The feed is read through the output's subscription, which is what starts and stops the reading; when the last reader goes the output makes a new feed, and the view that comes next reads that one.

export function OutputPane({ output, name }: { readonly output: Output; readonly name: string }) {
  const feed = useSyncExternalStore(output.subscribe, output.getFeed);
  return (
    <div className={styles.output} data-dp-part="output">
      <LogView label={OUTPUT_LABEL(name)} feed={feed} />
    </div>
  );
}
