import { Button, Notice } from '@omniviewdev/kit';
import type { FixOffer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { ActionPreviewResult, previewBlock } from '../actions/ActionPreview';
import styles from './FindingDetail.module.css';
import type { FindingSnapshot, FindingView } from './store';
import { effectWords, offerReasonWords, PREVIEW_STALE, runWords, timeWords, unprovenWords } from './words';

// What may be done to mend a finding, in its sheet: each fix the host offers, with what it does and why it cannot be run; a preview of what it would change before it is run; and what became of the runs. The host asks
// the person in its consent window before anything runs, and an apply names the offer that was previewed and nothing else. Every value is drawn as text.

/** What a button of a change shows while this one, or another, is out. */
const out = (running: string | undefined, key: string) => ({ busy: running === key, disabledReason: running !== undefined && running !== key ? 'Another change is being asked.' : undefined });

function Offer({ offer, snapshot, view }: { readonly offer: FixOffer; readonly snapshot: FindingSnapshot; readonly view: FindingView }) {
  const { preview, running, pluginName } = snapshot;
  const manual = offer.kind === 'manual';
  const shown = preview?.fix === offer.id ? preview : undefined;
  const seen = shown?.offer;
  // The hash of the offer that the preview answered is the one an apply names: an offer that reads otherwise now is another.
  const changed = seen !== undefined && (seen.reason ?? '') === '' && running === undefined && seen.offer !== offer.offer;
  const block = shown === undefined ? undefined : previewBlock(shown.step);
  const key = `apply:${offer.id}`;
  return (
    <li className={styles.fix}>
      <strong>{offer.title}</strong>
      {manual ? <p>To be done by hand.</p> : <p>{effectWords(offer)}</p>}
      {manual ? null : (offer.reason ?? '') !== '' ? <p>{offerReasonWords(offer.reason ?? '', offer.detail)}</p> : (
        <div>
          <Button size="compact" onClick={() => {
            void view.preview(offer.id);
          }}>
            {`Preview ${offer.title}`}
          </Button>
        </div>
      )}
      {shown === undefined ? null : <ActionPreviewResult step={shown.step} pluginName={pluginName} />}
      {(seen?.reason ?? '') === '' ? null : <p role="status">{offerReasonWords(seen?.reason ?? '', seen?.detail)}</p>}
      {changed ? <p role="status">{PREVIEW_STALE}</p> : null}
      {shown?.step.status !== 'ready' || seen === undefined || (seen.reason ?? '') !== '' || changed ? null : (
        <div>
          <Button size="compact" variant="primary" {...out(running, key)} {...(block === undefined ? {} : { disabledReason: block })} onClick={() => {
            void view.apply(offer.id, seen.offer ?? '');
          }}>
            {`Apply ${offer.title}`}
          </Button>
        </div>
      )}
    </li>
  );
}

/** `live` says that the finding is read and not resolved: only then is anything offered or undone. */
export function FixSection({ snapshot, view, live }: { readonly snapshot: FindingSnapshot; readonly view: FindingView; readonly live: boolean }) {
  const { fixes, fixNote, running } = snapshot;
  if (fixes === undefined) {
    return null;
  }

  const { offers, runs, unread } = fixes;
  const titleOf = (fix: string): string => offers?.fixes.find((one) => one.id === fix)?.title ?? fix;
  // With nothing to offer, what the host judges of the finding says why.
  const judged = !live || offers === undefined || offers.fixes.length > 0 ? undefined
    : offers.state === 'unproven' ? `Whether the finding still holds can't be told: ${unprovenWords(offers.unproven ?? '')}.`
      : offers.state === 'clear' ? 'The check does not fire on the object now.' : offers.state === 'gone' ? 'The object is gone.' : 'No fix is offered.';

  return (
    <section>
      <h3>Fixes</h3>
      {unread === undefined ? null : <Notice tone="error" live="status" actions={<Button size="compact" onClick={view.retry}>Retry</Button>}>{unread}</Notice>}
      {fixNote === undefined ? null : <Notice tone="warning" live="status">{fixNote}</Notice>}
      {judged === undefined ? null : <p>{judged}</p>}
      {!live || offers === undefined ? null : (
        <ul className={styles.list}>
          {offers.fixes.map((offer) => <Offer key={offer.id} offer={offer} snapshot={snapshot} view={view} />)}
        </ul>
      )}
      {runs.length === 0 ? null : <h4>Runs</h4>}
      {runs.length === 0 ? null : (
        <ul className={styles.list} aria-label="Runs">
          {runs.map((run) => (
            <li key={run.record} className={styles.run}>
              <span>{`${titleOf(run.fix)}: ${runWords(run.state)}${run.startedAt === undefined || run.startedAt === null ? '' : `, ${timeWords(run.startedAt) ?? ''}`}`}</span>
              {!live || !run.canRollBack ? null : (
                <Button size="compact" {...out(running, `rollback:${run.record}`)} onClick={() => {
                  void view.rollback(run.record);
                }}>
                  {`Roll back ${titleOf(run.fix)}`}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
