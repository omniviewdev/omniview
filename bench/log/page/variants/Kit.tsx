// K, the kit's LogView, as ui-next mounts it: the built package, its stylesheet and a ThemeProvider. The toolbar shares the window's menu host. The feed is the bench's source.
import '@omniviewdev/kit/styles.css';
import { LogView, MenuHost, ThemeProvider, type LogFeed } from '@omniviewdev/kit';
import { Activity, useEffect, useState } from 'react';
import '../toolbar.css';
import { LogSession } from '../../../../ui-next/shell/panel/logs/LogSession';
import logs from '../../../../ui-next/shell/panel/logs/LogsBody.module.css';
import type { Probe } from '../harness';

export const probe: Probe = {
  scroller: () => document.querySelector<HTMLElement>('#stage [role="grid"]'),
  headerHeight: () =>
    document.querySelector('#stage [role="row"][aria-rowindex="1"]')?.getBoundingClientRect()
      .height ?? 0,
  input: () => document.querySelector<HTMLInputElement>('#stage input[type="search"]'),
  lane: () => document.querySelector<HTMLElement>('#stage [data-ov-lane]'),
  following: () =>
    (document.querySelector('#stage [aria-label="Session status"]')?.textContent ?? '').includes(
      'Following',
    ),
};

/** No source is hidden: one set, so that the view is handed the same value on every render. */
const NO_SOURCES: ReadonlySet<string> = new Set();

/**
 * The host's side of the cells of several sources (backlog, toggle): the view that is hidden and shown again, as a tab that is not the one in front is (React's `Activity` releases the effects of what it hides, so the model lets go of the
 * feed, which goes on holding), and the sources the reader hides. The harness drives both through `window.__benchHost`.
 */
function Hosted({ feed, wrap }: { readonly feed: LogFeed; readonly wrap: boolean }) {
  const [visible, setVisible] = useState(true);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(NO_SOURCES);
  useEffect(() => {
    window.__benchHost = { setVisible, setHidden };
    return () => {
      window.__benchHost = undefined;
    };
  }, []);
  return (
    <Activity mode={visible ? 'visible' : 'hidden'}>
      <LogView label="bench · app" feed={feed} hiddenSources={hidden} wrap={wrap} />
    </Activity>
  );
}

export default function KitVariant({
  feed,
  toolbar,
  host,
  wrap,
}: {
  readonly feed: LogFeed;
  readonly toolbar: boolean;
  readonly host: boolean;
  readonly wrap: boolean;
}) {
  return (
    <ThemeProvider>
      {host ? (
        <Hosted feed={feed} wrap={wrap} />
      ) : toolbar ? (
        <MenuHost>
          <div className={`${logs.log} bench-log-box`}>
            <LogSession label="bench · app" feed={feed} session="bench" />
          </div>
        </MenuHost>
      ) : (
        <LogView label="bench · app" feed={feed} wrap={wrap} />
      )}
    </ThemeProvider>
  );
}
