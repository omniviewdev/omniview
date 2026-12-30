import { Button, tip } from '@omniviewdev/kit';
import type { Session } from '../../core/panel';
import { BesideButtons } from '../Beside';
import { FEWER_WORDS, MENU_ALONE, NO_WORDS, NONE_OF_THE_PAGE, SessionRow } from '../SessionRow';
import { TerminalToolbar, type TerminalToolbarProps } from './TerminalToolbar';
import styles from './TerminalBody.module.css';

type Props = Omit<TerminalToolbarProps, 'room'> & {
  readonly session: Session;
  /** What `useOtherPage` said. */
  readonly other: string | undefined;
  /** How it stands, and what that means; both empty while it runs. */
  readonly lane: { readonly words: string; readonly note: string };
  readonly onTakeBack: (() => void) | undefined;
  readonly onRestart: (() => void) | undefined;
  /** The connection of the session, where its page can be shown and another is. */
  readonly shows: string | undefined;
  readonly onShow: () => void;
};

/**
 * The row over a terminal. What gives way for lack of room, in this order: Copy, Rename and Split; then Find, Clear and the way to its log, all of which More actions has; then what an end means, and the words of the other page, which are read out all the same; the way to its page is in the menu too; and last the connection stands over
 * its environment. How it ended, what the person can do about it and More actions are there down to a pane of 240 px; under it the words go, and then all is in the menu.
 */
export function TerminalRow({
  session,
  other,
  lane,
  onTakeBack,
  onRestart,
  shows,
  onShow,
  ...tools
}: Props) {
  return (
    <SessionRow session={session} other={other} part="terminalRow">
      {(step) => (
        <>
          <div className={styles.lane} role="status" data-shell-part="terminalLane">
            {lane.words === '' ? null : (
              <>
                <span
                  className={styles.laneWords}
                  data-ov-clip=""
                  data-unseen={step >= NO_WORDS ? '' : undefined}
                >
                  {lane.words}
                </span>
                {lane.note === '' ? null : (
                  <>
                    {' '}
                    <span className={styles.laneNote} data-ov-clip="">
                      {lane.note}
                    </span>
                  </>
                )}
              </>
            )}
            {onTakeBack === undefined || step >= MENU_ALONE ? null : (
              <div className={styles.laneActions}>
                <Button size="row" data-shell-part="terminalTakeBack" onClick={onTakeBack}>
                  {step >= NONE_OF_THE_PAGE ? 'Take back' : 'Take it back'}
                </Button>
              </div>
            )}
            {onRestart === undefined || step >= MENU_ALONE ? null : (
              <div className={styles.laneActions}>
                <Button size="row" data-shell-part="terminalRestart" onClick={onRestart}>
                  Restart
                </Button>
              </div>
            )}
          </div>
          {shows === undefined || step >= NONE_OF_THE_PAGE ? null : (
            <Button
              size="row"
              data-shell-part="terminalShow"
              {...(step < FEWER_WORDS ? {} : tip(`Show ${shows}`))}
              onClick={onShow}
            >
              {step < FEWER_WORDS ? `Show ${shows}` : 'Show'}
            </Button>
          )}
          <BesideButtons id={session.id} spare={step >= 2} />
          <TerminalToolbar
            {...tools}
            room={step === 0 ? 'wide' : step === 1 ? 'narrow' : 'tight'}
          />
        </>
      )}
    </SessionRow>
  );
}
