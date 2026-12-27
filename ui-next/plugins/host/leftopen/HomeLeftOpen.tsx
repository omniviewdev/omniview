import { Button, SectionCard } from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useRef, useSyncExternalStore, type MouseEvent } from 'react';
import type { LeftOpenRowData } from '../../../shell/activity/leftopen/model';
import { LeftOpenRow } from '../../../shell/activity/leftopen/LeftOpenRow';
import type { LeftOpenEntry } from '../../../shell/activity/leftopen/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { HomeLeft } from '../homePage';
import styles from './HomeLeftOpen.module.css';

// Home's section of what was left open, loaded when something is. The rows are Activity's own.

/** The most rows Home lists, those left longest; all of them are in Activity. */
const ROWS = 5;

type ItemProps = Pick<HomeLeft['list'], 'look' | 'dismiss'> & {
  readonly row: LeftOpenRowData;
  readonly onOpen: (entry: LeftOpenEntry, event: MouseEvent) => void;
};

function Item({ row: { entry, offReason, run }, look, dismiss, onOpen }: ItemProps) {
  // What the person may do is asked for the rows that are drawn alone.
  useLayoutEffect(() => look(entry.id), [look, entry.id]);
  return (
    <li>
      <LeftOpenRow entry={entry} offReason={offReason} onRun={run} onDismiss={dismiss} onOpen={onOpen} />
    </li>
  );
}

export default function HomeLeftOpen({ list, showActivity, open }: HomeLeft & { readonly open: OpenSubject }) {
  const rows = useSyncExternalStore(list.subscribe, list.getSnapshot);
  const oldest = useMemo(() => [...rows].sort((a, b) => Date.parse(a.entry.at) - Date.parse(b.entry.at)).slice(0, ROWS), [rows]);
  const section = useRef<HTMLElement>(null);
  // The row whose button had the keys when it was dismissed, and the one that stood after it.
  const leaving = useRef<{ readonly gone: string; readonly next: string | undefined }>(undefined);
  useLayoutEffect(() => {
    const pending = leaving.current;
    if (pending === undefined || oldest.some(({ entry }) => entry.id === pending.gone)) {
      return;
    }

    leaving.current = undefined;
    const buttons = [...section.current?.querySelectorAll<HTMLElement>('[data-dismiss]') ?? []];
    (buttons.find((button) => button.dataset.dismiss === pending.next) ?? buttons.at(-1))?.focus();
  }, [oldest]);
  if (rows.length === 0) {
    return null;
  }

  const dismiss = (entry: LeftOpenEntry): void => {
    const at = oldest.findIndex((row) => row.entry.id === entry.id);
    leaving.current = { gone: entry.id, next: (oldest[at + 1] ?? oldest[at - 1])?.entry.id };
    list.dismiss(entry);
  };

  const openObject = ({ plugin, target }: LeftOpenEntry, event: MouseEvent): void => {
    if (target !== undefined) {
      const { provider, type, id, scope } = target.reference.address;
      open({ kind: 'resource', plugin, connection: target.route.connection, address: { provider, type, id, scope } }, event);
    }
  };

  return (
    <section ref={section} aria-label="Left open">
      <SectionCard
        title="Left open"
        count={rows.length}
        actions={(
          <Button size="compact" variant="ghost" onClick={() => {
            list.choose(true);
            showActivity();
          }}>Show all</Button>
        )}
      >
        <ul className={styles.rows}>
          {oldest.map((row) => <Item key={row.entry.id} row={row} look={list.look} dismiss={dismiss} onOpen={openObject} />)}
        </ul>
      </SectionCard>
    </section>
  );
}
