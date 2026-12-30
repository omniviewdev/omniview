import { Button, Markdown, Notice, Status } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import type {
  FixOffer,
  FixRun,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { previewLabel } from '../actions/project/face';
import { ActionPreviewResult, previewBlock } from '../actions/ActionPreview';
import styles from './FindingDetail.module.css';
import type { FindingSnapshot, FindingView, FixesRead, FixPreview, Said } from './store';
import {
  effectWords,
  offerReasonWords,
  PREVIEW_STALE,
  runWords,
  timeWords,
  unprovenWords,
} from '../../../shell/checks/words';

// What may be done to mend a finding, in its sheet: each fix the host offers, with what it does and why it cannot be run; a preview of what it would change before it is run; and what became of the runs. The host asks
// the person in its consent window before anything runs, and an apply names the offer that was previewed and nothing else. Every value is drawn as text.

/** The answer to a press, where the press was: it takes the focus, which brings it into view however long what stands above it is. */
function Answer({ said, words = said.words }: { readonly said: Said; readonly words?: string }) {
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    box.current?.focus();
  }, [said]);

  return (
    <div ref={box} tabIndex={-1}>
      <Notice tone={said.tone} live="alert">
        {words}
      </Notice>
    </div>
  );
}

/** What a run is called: its fix, and whether it undoes it. */
const runName = (run: FixRun): string => {
  // A check need not title a fix, and a run that is being asked for has not read it yet.
  const title = run.title === undefined || run.title === '' ? 'Fix' : run.title;
  return run.ofRun === undefined || run.ofRun === '' ? title : `Rollback of ${title}`;
};

/** The latest run in words, or nothing: what a screen reader is told of as it changes. */
export function latestRun(fixes: FixesRead | undefined): string {
  const run = fixes?.runs.at(-1);
  return run === undefined ? '' : `${runName(run)}: ${runWords(run)}`;
}

/** What the host projects of a previewed change, under the preview: nothing where it projects nothing. */
function Projected({ projected }: { readonly projected: NonNullable<FixPreview['projected']> }) {
  const { outcome, opens } = projected;
  return (
    <>
      {outcome === 'clears' ? (
        <p>
          <Status role="info">Projected to clear</Status>
        </p>
      ) : null}
      {outcome === 'still-fires' ? (
        <p>
          <Status role="attention">Projected to still fire</Status>
        </p>
      ) : null}
      {opens.length === 0 ? null : <p>{`Would open: ${opens.join(', ')}`}</p>}
    </>
  );
}

/** What a button of a change shows while this one, or another, is out. */
const out = (running: string | undefined, key: string) => ({
  busy: running === key,
  disabledReason:
    running !== undefined && running !== key ? 'Another change is being asked.' : undefined,
});

function Offer({
  offer,
  snapshot,
  view,
}: {
  readonly offer: FixOffer;
  readonly snapshot: FindingSnapshot;
  readonly view: FindingView;
}) {
  const { preview, running, pluginName, said } = snapshot;
  const manual = offer.kind === 'manual';
  const shown = preview?.fix === offer.id ? preview : undefined;
  const seen = shown?.offer;
  // The hash of the offer that the preview answered is the one an apply names: an offer that reads otherwise now is another.
  // An offer that says why it cannot be run now says nothing of having changed.
  const listed = offer.offer ?? '';
  const changed =
    seen !== undefined &&
    (seen.reason ?? '') === '' &&
    running === undefined &&
    listed !== '' &&
    seen.offer !== listed;
  const unrunnable = running === undefined && (offer.reason ?? '') !== '';
  const block = shown === undefined ? undefined : previewBlock(shown.step);
  const key = `apply:${offer.id}`;
  const all = `all:${offer.id}`;
  // How many findings of the check one question would take, where more than one fires and the action runs on several.
  const { several = 0, firing = 0 } = offer;
  const effect = effectWords(offer);
  return (
    <li className={styles.fix}>
      <strong>{offer.title}</strong>
      {manual ? (
        <>
          <p>To be done by hand.</p>
          {offer.steps === undefined || offer.steps === '' ? null : (
            <Markdown
              source={offer.steps}
              label={`Steps of ${offer.title}`}
              onOpenLink={view.openLink}
            />
          )}
        </>
      ) : (
        <p>
          {effect.words}
          {effect.quoted === undefined ? null : <q>{effect.quoted}</q>}
        </p>
      )}
      {manual ? null : (offer.reason ?? '') !== '' ? (
        <p>{offerReasonWords(offer.reason ?? '', offer.detail)}</p>
      ) : (
        <div>
          <Button
            size="compact"
            onClick={() => {
              void view.preview(offer.id);
            }}
          >
            {previewLabel(offer.title)}
          </Button>
        </div>
      )}
      {shown === undefined ? null : (
        <ActionPreviewResult step={shown.step} pluginName={pluginName} />
      )}
      {shown?.projected === undefined || changed ? null : <Projected projected={shown.projected} />}
      {(seen?.reason ?? '') === '' ? null : (
        <p role="status">{offerReasonWords(seen?.reason ?? '', seen?.detail)}</p>
      )}
      {changed ? <p role="status">{PREVIEW_STALE}</p> : null}
      {shown?.step.status !== 'ready' ||
      seen === undefined ||
      (seen.reason ?? '') !== '' ||
      changed ||
      unrunnable ? null : (
        <div>
          <Button
            size="compact"
            variant="primary"
            {...out(running, key)}
            {...(block === undefined ? {} : { disabledReason: block })}
            onClick={() => {
              void view.apply(offer.id, seen.offer ?? '');
            }}
          >
            {`Apply ${offer.title}`}
          </Button>
        </div>
      )}
      {several < 2 || (offer.reason ?? '') !== '' || running === all ? null : (
        <div>
          <Button
            size="compact"
            description="Every finding of this check on the whole connection"
            {...out(running, all)}
            onClick={() => {
              void view.applyAll(offer.id);
            }}
          >
            {firing > several
              ? `Fix ${String(several)} of ${String(firing)}`
              : `Fix all ${String(several)}`}
          </Button>
        </div>
      )}
      {said?.at === key || said?.at === all ? <Answer said={said} /> : null}
    </li>
  );
}

/**
 * `live` says that the finding is read and not resolved: only then is anything offered. `undoable` says that the finding is read and its object is there: only then is a run undone, a finding that cleared among them.
 */
export function FixSection({
  snapshot,
  view,
  live,
  undoable,
}: {
  readonly snapshot: FindingSnapshot;
  readonly view: FindingView;
  readonly live: boolean;
  readonly undoable: boolean;
}) {
  const { fixes, running, said, writing } = snapshot;
  if (fixes === undefined) {
    return null;
  }

  const { offers, runs, unread, retry } = fixes;
  // With nothing to offer, what the host judges of the finding says why.
  const judged =
    !live || offers === undefined || offers.fixes.length > 0
      ? undefined
      : offers.state === 'unproven'
        ? `Whether the finding still holds can't be told: ${unprovenWords(offers.unproven ?? '')}.`
        : offers.state === 'clear'
          ? 'The check does not fire on the object now.'
          : offers.state === 'gone'
            ? 'The object is gone.'
            : 'No fix is offered.';
  const offered = live ? (offers?.fixes ?? []) : [];
  // An answer to an apply whose offer is listed no more has no button to stand beside.
  const unplaced =
    said !== undefined &&
    /^(apply|all):/.test(said.at) &&
    !offered.some((offer) => said.at === `apply:${offer.id}` || said.at === `all:${offer.id}`)
      ? said
      : undefined;
  // A run of several stands apart from the offers: its own writes take them away, and it can still be stopped.
  const fixingSeveral = running?.startsWith('all:') === true;
  if (
    !fixingSeveral &&
    unread === undefined &&
    judged === undefined &&
    unplaced === undefined &&
    offered.length === 0 &&
    runs.length === 0
  ) {
    return null;
  }

  return (
    <section>
      <h3>Fixes</h3>
      {unread === undefined ? null : (
        <Notice
          tone="error"
          live="status"
          actions={
            retry ? (
              <Button size="compact" onClick={view.retry}>
                Retry
              </Button>
            ) : undefined
          }
        >
          {unread}
        </Notice>
      )}
      {unplaced === undefined ? null : (
        <Answer
          said={unplaced}
          {...(!live && unplaced.notRun ? { words: 'The fix did not run.' } : {})}
        />
      )}
      {judged === undefined ? null : <p>{judged}</p>}
      {!fixingSeveral ? null : (
        <div className={styles.several}>
          {writing === undefined ? (
            <Button size="compact" busy>
              Fix all
            </Button>
          ) : (
            <span role="status">{`Fixing ${String(writing.at)} of ${String(writing.of)}`}</span>
          )}
          <Button size="compact" onClick={view.stopAll}>
            Stop
          </Button>
        </div>
      )}
      {offered.length === 0 ? null : (
        <ul className={styles.list}>
          {offered.map((offer) => (
            <Offer key={offer.id} offer={offer} snapshot={snapshot} view={view} />
          ))}
        </ul>
      )}
      {runs.length === 0 ? null : <h4>Runs</h4>}
      {runs.length === 0 ? null : (
        <ul className={styles.list} aria-label="Runs">
          {runs.map((run) => (
            <li key={run.record} className={styles.run}>
              <span>{`${runName(run)}: ${runWords(run)}${run.startedAt === undefined || run.startedAt === null ? '' : `, ${timeWords(run.startedAt) ?? ''}`}`}</span>
              {!undoable || !run.canRollBack ? null : (
                <Button
                  size="compact"
                  {...out(running, `rollback:${run.record}`)}
                  onClick={() => {
                    void view.rollback(run.record);
                  }}
                >
                  {`Roll back ${runName(run)}`}
                </Button>
              )}
              {said?.at === `rollback:${run.record}` ? <Answer said={said} /> : null}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
