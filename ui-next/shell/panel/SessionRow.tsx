import { useRef, useSyncExternalStore, type ComponentProps, type ReactNode } from 'react';
import { HOST, type Session } from '../core/panel';
import { BesideButtons } from './Beside';
import { PanelEmpty } from './PanelEmpty';
import { useOptionalPanel } from './context';
import { SessionPlace, useOtherPage } from './SessionPlace';
import { useGiveWay } from './useGiveWay';
import styles from './SessionRow.module.css';

/** The step at which the words that say more give way, and the one at which the name of the connection stands over its environment. */
export const FEWER_WORDS = 3;
export const LEAST = 4;
/** Under it: the ground of the row and a tip say that the page is of another connection. */
export const NONE_OF_THE_PAGE = 5;
/** In a pane of a split narrower than any other: the picture of the connection stands for its name, then the words of how it stands go, and then what can be done about it is in the menu alone. */
const TILE = 6;
export const NO_WORDS = 7;
export const MENU_ALONE = 8;

const nothing = () => () => undefined;

/** The name the tab of a shell of this computer has, for which `home` is; any other goes by its title. */
function useHomeName({ id, title }: Session, home: boolean): string {
  const store = useOptionalPanel()?.store;
  return useSyncExternalStore(store?.subscribe ?? nothing, () =>
    home ? (store?.selectors.sessionItem(store.getSnapshot(), id)?.name ?? title) : title,
  );
}

type Props = {
  readonly session: Session;
  /** What `useOtherPage` said. */
  readonly other: string | undefined;
  readonly part: string;
  /** What stands after whose session it is, at each step of the row giving way (`useGiveWay`). */
  readonly children: (step: number) => ReactNode;
};

/** The row over a session: whose it is, then what `children` give it. It gives way in steps, measured on itself, so nothing in it is covered or leaves it. */
export function SessionRow({ session, other, part, children }: Props) {
  const row = useRef<HTMLDivElement>(null);
  // Several shells of this computer have one title: their tabs tell them apart, and so does the row.
  const home = session.plugin === HOST && session.context === undefined;
  const title = useHomeName(session, home);
  const step = useGiveWay({ row: () => row.current, last: MENU_ALONE });
  return (
    <div
      ref={row}
      className={styles.row}
      data-shell-part={part}
      data-tone={other === undefined ? undefined : 'warning'}
      data-ov-room={
        step >= NONE_OF_THE_PAGE
          ? 'last'
          : step >= LEAST
            ? 'least'
            : step >= FEWER_WORDS
              ? 'tight'
              : undefined
      }
    >
      <SessionPlace
        session={{ ...session, title }}
        other={other}
        unsaid={step >= NONE_OF_THE_PAGE}
        tile={step >= TILE}
        home={home ? 'This computer' : undefined}
      />
      {children(step)}
    </div>
  );
}

/** A session that has nothing to show, a log or a terminal of the last run: its row stays, with whose it is and the way out of a pair, and says why under it. */
export function GoneSession({
  session,
  ...said
}: { readonly session: Session } & ComponentProps<typeof PanelEmpty>) {
  const other = useOtherPage(session.context);
  return (
    <div className={styles.gone}>
      <SessionRow session={session} other={other} part="goneRow">
        {() => (
          <>
            <span className={styles.rest} />
            <BesideButtons id={session.id} />
          </>
        )}
      </SessionRow>
      <PanelEmpty {...said} />
    </div>
  );
}
