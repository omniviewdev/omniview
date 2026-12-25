import { Button, Icon, IconButton, tip } from '@omniviewdev/kit';
import type { MouseEvent } from 'react';
import { ANSWER } from '../../panel/operations/words';
import { CLASS_GLYPHS } from '../model';
import { lineOf, type RunNotice } from './model';
import styles from './RunNoticeView.module.css';

export type RunNoticeActions = {
  /** Opens the run, or the list where the notice is of several. */
  readonly open: (notice: RunNotice, event: MouseEvent) => void;
  readonly answer: (notice: RunNotice) => void;
  readonly close: (notice: RunNotice) => void;
  /** The pointer is on it, or the focus is in it: it does not go by itself. */
  readonly hold?: ((on: boolean) => void) | undefined;
};

/** The one line that tells of runs which ended, or wait for an answer, while the person looks elsewhere. The layer it is in announces it. */
export function RunNoticeView({ notice, first, actions }: { readonly notice: RunNotice; readonly first: boolean; readonly actions: RunNoticeActions }) {
  const { title, place, word, cause, raw } = notice;
  const line = lineOf(notice);
  return (
    <div className={styles.notice} role="status" tabIndex={-1} data-notices-part="toast" data-notices-run={notice.class} data-shell-focus={first ? '' : undefined} onPointerEnter={() => {
      actions.hold?.(true);
    }} onPointerLeave={() => {
      actions.hold?.(false);
    }} onKeyDown={(event) => {
      if (event.key === 'Escape' && !event.defaultPrevented && !event.nativeEvent.isComposing) {
        event.preventDefault();
        actions.close(notice);
      }
    }}>
      <button type="button" tabIndex={0} className={styles.face} aria-label={line} {...tip(raw ?? line)} onClick={(event) => {
        actions.open(notice, event);
      }}>
        <Icon name={CLASS_GLYPHS[notice.class]} />
        <span className={styles.line}>
          <span className={styles.title} dir="auto">{title}</span>{' '}
          {place === undefined ? null : <><span className={styles.place} data-long={place.length > 10 ? '' : undefined}>{place}</span>{' '}</>}
          {word === undefined ? null : <><span className={styles.word}>{word}</span>{' '}</>}
          {cause === undefined ? null : <span aria-hidden="true">·</span>}
          {cause === undefined ? null : <span className={styles.cause} data-long={cause.length > 20 ? '' : undefined} dir="auto">{cause}</span>}
        </span>
      </button>
      {notice.class === 'asks' && notice.rows.length === 1 ? (
        <Button size="row" onClick={() => {
          actions.answer(notice);
        }}>{ANSWER}</Button>
      ) : null}
      <IconButton icon="close" variant="ghost" size="row" label={`Dismiss: ${title}`} {...tip('Dismiss')} onClick={() => {
        actions.close(notice);
      }} />
    </div>
  );
}
