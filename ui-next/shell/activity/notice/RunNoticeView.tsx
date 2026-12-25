import { Button, Icon, IconButton, tip } from '@omniviewdev/kit';
import { useEffect, type MouseEvent } from 'react';
import { ANSWER } from '../../panel/operations/words';
import { CLASS_GLYPHS } from '../model';
import { fit, lineOf, type RunNotice } from './model';
import styles from './RunNoticeView.module.css';

export type RunNoticeActions = {
  /** Opens the run, or the list where the notice is of several. */
  readonly open: (notice: RunNotice, event: MouseEvent) => void;
  readonly answer: (notice: RunNotice) => void;
  readonly close: (notice: RunNotice) => void;
  /** The pointer is on it, or the focus is in it: it does not go by itself. */
  readonly hold?: ((by: 'pointer' | 'focus', on: boolean) => void) | undefined;
};

/** The one line that tells of runs which ended, or wait for an answer, while the person looks elsewhere. The layer it is in announces it. */
export function RunNoticeView({ notice, first, late = false, actions }: { readonly notice: RunNotice; readonly first: boolean; /** It came while the pointer was in the stack (`useStill`). */ readonly late?: boolean; readonly actions: RunNoticeActions }) {
  // An element that goes away, also under a dialog, does not say that the pointer or the focus has left it.
  useEffect(() => () => {
    actions.hold?.('pointer', false);
    actions.hold?.('focus', false);
  }, [actions]);
  const { title, raw } = notice;
  const { before, object, after, place, word, cause } = fit(notice);
  const line = lineOf(notice);
  return (
    <div className={styles.notice} role="status" tabIndex={-1} data-notices-part="toast" data-notices-run={notice.class} data-late={late ? '' : undefined} data-shell-focus={first ? '' : undefined} onPointerEnter={() => {
      actions.hold?.('pointer', true);
    }} onPointerLeave={() => {
      actions.hold?.('pointer', false);
    }} onFocus={() => {
      actions.hold?.('focus', true);
    }} onBlur={(event) => {
      if (!event.currentTarget.contains(event.relatedTarget)) {
        actions.hold?.('focus', false);
      }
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
          <span className={styles.name}>
            <span className={styles.verb} dir="auto">{before}</span>
            {object === '' ? null : <span className={styles.object} dir="auto">{object}</span>}
            {after === '' ? null : <span className={styles.verb} dir="auto">{after}</span>}
          </span>
          {place === '' ? null : <span className={styles.place} dir="auto">{place}</span>}
          {word === '' ? null : <span className={styles.word}>{word}</span>}
          {cause === '' ? null : <span aria-hidden="true">·</span>}
          {cause === '' ? null : <span className={styles.cause} dir="auto">{cause}</span>}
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
