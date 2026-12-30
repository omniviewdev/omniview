import { Button, SectionCard } from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useRef, useSyncExternalStore, type MouseEvent } from 'react';
import type { LeftOpenRowData } from '../../../shell/activity/leftopen/types';
import { LeftOpenRow } from '../../../shell/activity/leftopen/LeftOpenRow';
import type { LeftOpenEntry } from '../../../shell/activity/leftopen/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { HomeLeft } from '../../../shell/panel/problems/hostProblems';
import styles from './HomeLeftOpen.module.css';

// Home's section of what was left open, loaded when something is. The rows are Activity's own.

/** The most rows Home lists, those left longest; all of them are in Activity. */
const ROWS = 5;

type ItemProps = Pick<HomeLeft['list'], 'look'> & {
  readonly row: LeftOpenRowData;
  readonly dismiss: (entry: LeftOpenEntry) => void;
  readonly onOpen: (entry: LeftOpenEntry, event: MouseEvent) => void;
};

function Item({ row: { entry, offReason, run }, look, dismiss, onOpen }: ItemProps) {
  // What the person may do is asked for the rows that are drawn alone.
  useLayoutEffect(() => look(entry.id), [look, entry.id]);
  return (
    <li data-row={entry.id}>
      <LeftOpenRow
        entry={entry}
        offReason={offReason}
        onRun={run}
        onDismiss={dismiss}
        onOpen={onOpen}
      />
    </li>
  );
}

/** Puts the keys in the field of Home: something that stays when the card goes. */
function toField(from: Element | null | undefined): void {
  const page = from?.closest('[data-home-part="page"]');
  // A window without connections has no field.
  (
    page?.querySelector<HTMLElement>('[data-page-entry]') ?? page?.querySelector<HTMLElement>('h1')
  )?.focus();
}

export default function HomeLeftOpen({
  list,
  showActivity,
  open,
}: HomeLeft & { readonly open: OpenSubject }) {
  const rows = useSyncExternalStore(list.subscribe, list.getSnapshot);
  const oldest = useMemo(
    () => [...rows].sort((a, b) => Date.parse(a.entry.at) - Date.parse(b.entry.at)).slice(0, ROWS),
    [rows],
  );
  const section = useRef<HTMLElement>(null);
  /** The row that has the keys. */
  const held = useRef<string>(undefined);
  /** The row whose dismiss this person asked for, while that has not failed. */
  const dismissing = useRef<string>(undefined);
  const drawn = useRef<readonly string[]>([]);
  useLayoutEffect(() => {
    const before = drawn.current;
    const now = oldest.map(({ entry }) => entry.id);
    drawn.current = now;
    const gone = held.current;
    if (gone === undefined || now.includes(gone)) {
      return;
    }

    held.current = undefined;
    // Only keys that the row took with it are put somewhere: not those the person has in another place.
    if (document.activeElement !== document.body) {
      return;
    }

    const at = before.indexOf(gone);
    const next = [...before.slice(at + 1), ...before.slice(0, at).reverse()].find((id) =>
      now.includes(id),
    );
    const row = [...(section.current?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].find(
      (one) => one.dataset.row === next,
    );
    // To a Dismiss only from the Dismiss that was pressed: the next Enter must not end an entry that nobody chose.
    const target = row?.querySelector<HTMLElement>(
      dismissing.current === gone ? '[data-dismiss]' : 'button:not([data-dismiss]), [tabindex="0"]',
    );
    if (target) {
      target.focus();
    } else {
      toField(section.current);
    }
  }, [oldest]);
  // The card goes with its last row.
  useLayoutEffect(() => {
    const card = section.current;
    const around = card?.closest('[data-home-part="page"]');
    return () => {
      const had =
        card?.contains(document.activeElement) === true ||
        (held.current !== undefined && document.activeElement === document.body);
      if (had && list.getSnapshot().length === 0) {
        toField(around);
      }
    };
  }, [list]);

  const dismiss = (entry: LeftOpenEntry): void => {
    dismissing.current = entry.id;
    void list.dismiss(entry).then((gone) => {
      if (!gone && dismissing.current === entry.id) {
        dismissing.current = undefined;
      }
    });
  };

  const openObject = ({ plugin, target }: LeftOpenEntry, event: MouseEvent): void => {
    if (target !== undefined) {
      const { provider, type, id, scope } = target.reference.address;
      open(
        {
          kind: 'resource',
          plugin,
          connection: target.route.connection,
          address: { provider, type, id, scope },
        },
        event,
      );
    }
  };

  return (
    <section
      ref={section}
      aria-label="Left open"
      onFocus={(event) => {
        held.current = event.target.closest<HTMLElement>('[data-row]')?.dataset.row;
      }}
      onBlur={(event) => {
        // The keys went elsewhere by the person's own doing: a row that goes later moves nothing.
        if (
          event.target.isConnected &&
          !(
            event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)
          )
        ) {
          held.current = undefined;
        }
      }}
    >
      <SectionCard
        title="Left open"
        count={rows.length}
        actions={
          <Button
            size="compact"
            variant="ghost"
            onClick={() => {
              list.choose(true);
              showActivity();
            }}
          >
            Show all
          </Button>
        }
      >
        <ul className={styles.rows}>
          {oldest.map((row) => (
            <Item
              key={row.entry.id}
              row={row}
              look={list.look}
              dismiss={dismiss}
              onOpen={openObject}
            />
          ))}
        </ul>
      </SectionCard>
    </section>
  );
}
