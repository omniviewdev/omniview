import { Button, Chip, CodeEditor, Disclosure, EmptyState, KeyValue, Notice, runChord, Select, Status, StatusSummary, tip, WorkspaceToolbar } from '@omniviewdev/kit';
import { useId, useState } from 'react';
import { failureRowsOf, statementFooterOf, statementNotesOf, type StatementNote } from '../core/advanced';
import { completionOf, STATEMENT_LANGUAGE } from '../core/language';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { connectionName, ignoredBanners, type Say } from '../core/present';
import type { StatementView } from '../core/statement';
import { FAILURE, STATEMENT } from '../words';
import { Banners } from './Banners';
import { PageMenu } from './Legend';
import { Marks } from './Marks';
import styles from './Page.module.css';
import { Results } from './Results';
import { Screen } from './States';

// The Advanced view: a statement over what the history recorded, run on the person's word, and what came of it. The toolbar runs (and cancels while it runs) and says which time the statement reads as of; the editor takes the text (a refusal marks where the text is
// wrong); the result is the answer's table, or the state that is not one (running, cancelled, denied, failed, refused, an answer this version cannot read, no history for the time, no rows), each a glyph and a title. What the answer leaves out is a mark under it, beside
// the row count, and a tip is its name. No sentence stands on the view: what a mark means beyond its name is in the Legend, behind the overflow menu. A choice is a call on the model.

type PanelProps = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say };
type NotedProps = PanelProps & { readonly notes: readonly StatementNote[] };

function Toolbar({ model, state, say, notes }: NotedProps) {
  const { advanced, request, ui } = state;
  const running = advanced.view.kind === 'running';
  const empty = advanced.text.trim() === '';
  const changed = notes.find((note) => note.id === 'changed');
  // The chord that runs it, written by the editor's own rule (the one that decides the key it answers to): the one second line of the tip of Run.
  const [chord] = useState(() => runChord());
  return (
    <WorkspaceToolbar
      label={STATEMENT.landmark}
      end={
        <>
          <Marks marks={changed === undefined ? [] : [{ icon: 'clock', tone: 'warning', label: changed.title, description: changed.message }]} />
          <Chip tone="neutral" icon="eye">
            {STATEMENT.readOnly}
          </Chip>
          <PageMenu />
        </>
      }
    >
      <Button variant="primary" icon="play" busy={running} disabledReason={empty ? STATEMENT.emptyReason : undefined} {...tip(STATEMENT.run, { shortcut: chord })} onClick={model.runStatement}>
        {STATEMENT.run}
      </Button>
      {running ? <Button onClick={model.cancelStatement}>{STATEMENT.cancel}</Button> : null}
      {request.at === undefined ? (
        <Chip tone="neutral" icon="clock">
          {STATEMENT.at.live}
        </Chip>
      ) : (
        <Select
          label={STATEMENT.at.label}
          value={ui.statementAt}
          options={[
            { value: 'shown', label: STATEMENT.at.shown(say.moment(request.at)) },
            { value: 'live', label: STATEMENT.at.live },
          ]}
          onValueChange={(value) => {
            model.setStatementAt(value === 'live' ? 'live' : 'shown');
          }}
        />
      )}
    </WorkspaceToolbar>
  );
}

/** Where a statement is wrong when the host says, and what is wrong with it: the host's own words, which are a diagnostic and not the page's. */
function refusalLine(view: Extract<StatementView, { readonly kind: 'refused' }>): string {
  const place = view.line < 1 ? '' : view.column < 1 ? STATEMENT.refused.placeLine(view.line) : STATEMENT.refused.place(view.line, view.column);
  return place === '' ? view.message : `${place} ${view.message}`;
}

function Result({ model, state, say, notes }: NotedProps) {
  const { view } = state.advanced;
  switch (view.kind) {
    case 'idle':
      return (
        <Screen description={STATEMENT.idle.description}>
          <EmptyState icon={STATEMENT.idle.icon} title={STATEMENT.idle.title} />
        </Screen>
      );
    case 'running':
      return (
        <Screen>
          <Status role="progress">{STATEMENT.running}</Status>
        </Screen>
      );
    case 'cancelled':
      return (
        <Screen description={STATEMENT.cancelled.description}>
          <EmptyState icon={STATEMENT.cancelled.icon} title={STATEMENT.cancelled.title} action={{ label: STATEMENT.cancelled.again, onSelect: model.runStatement }} />
        </Screen>
      );
    case 'denied':
      return (
        <Screen description={STATEMENT.denied.description}>
          <EmptyState icon={STATEMENT.denied.icon} title={STATEMENT.denied.title} />
        </Screen>
      );
    case 'failed':
      return (
        <Screen>
          <Notice
            tone="error"
            title={STATEMENT.failed.title}
            live="alert"
            actions={
              <Button size="row" onClick={model.runStatement}>
                {STATEMENT.failed.retry}
              </Button>
            }
          />
          <Disclosure title={FAILURE.title}>
            <KeyValue rows={failureRowsOf(view.problem, connectionName(state)).map((row) => ({ label: row.label, value: row.value, mono: row.mono }))} />
          </Disclosure>
        </Screen>
      );
    case 'unreadable':
      return (
        <Screen description={STATEMENT.unreadable.description}>
          <EmptyState icon={STATEMENT.unreadable.icon} title={STATEMENT.unreadable.title} />
        </Screen>
      );
    case 'version': {
      const words = STATEMENT.version(view.version);
      return (
        <Screen description={words.description}>
          <EmptyState icon={words.icon} title={words.title} />
        </Screen>
      );
    }

    case 'before-start': {
      const words = STATEMENT.beforeStart(say.moment(view.start));
      return (
        <Screen description={words.description}>
          <EmptyState
            icon={words.icon}
            title={words.title}
            action={{
              label: words.action,
              onSelect: () => {
                model.setStatementAt('live');
                model.runStatement();
              },
            }}
          />
        </Screen>
      );
    }

    case 'refused':
      return (
        <Screen>
          <Notice tone="error" title={STATEMENT.refused.title} live="alert">
            {refusalLine(view)}
          </Notice>
        </Screen>
      );
    case 'ready': {
      const { envelope } = view;
      if (envelope.rows.length === 0) {
        // The history names a kind by its token: when the statement says it as the page does, that is the one thing to offer, and its title is the tip of the button.
        const kind = notes.find((note) => note.id.startsWith('kind:'));
        const words = envelope.meta.complete ? STATEMENT.noRows.complete : STATEMENT.noRows.incomplete;
        const said = [words.description, kind?.message].filter((sentence) => sentence !== undefined).join(' ');
        return (
          <Screen description={said}>
            <EmptyState icon={words.icon} title={words.title} />
            {kind?.offers === undefined ? null : (
              <div className={styles.actions}>
                {kind.offers.map((offer) => (
                  <Button
                    key={offer.label}
                    size="row"
                    {...tip(kind.title)}
                    onClick={() => {
                      model.setStatement(offer.text);
                    }}
                  >
                    {offer.label}
                  </Button>
                ))}
              </div>
            )}
          </Screen>
        );
      }

      const { meta } = envelope;
      return <Results envelope={envelope} read={{ kindName: state.kindName, say }} link={{ plugin: state.request.plugin, connection: state.request.connection, provider: state.advanced.provider, asOf: meta.live || meta.asOf === '' ? undefined : meta.asOf }} />;
    }
  }
}

export function AdvancedPanel({ model, state, say }: PanelProps) {
  const id = useId();
  const { advanced } = state;
  const notes = statementNotesOf(state, say);
  const footer = statementFooterOf(state, say);
  const ignored = ignoredBanners(state);
  return (
    <>
      <div className={styles.toolbar}>
        <Toolbar model={model} state={state} say={say} notes={notes} />
      </div>
      <Banners banners={ignored} run={() => undefined} />
      <div className={styles.editor}>
        <CodeEditor
          uri={`statement-${id.replaceAll(/[^A-Za-z0-9_-]/gu, '')}`}
          language={STATEMENT_LANGUAGE}
          completion={completionOf(state)}
          accessibleLabel={STATEMENT.editor}
          value={advanced.text}
          onChange={model.setStatement}
          markers={advanced.markers}
          onRun={model.runStatement}
          wrap
        />
      </div>
      <div className={styles.results} role="region" aria-label={STATEMENT.results} data-graph-stale={notes.some((note) => note.id === 'changed') ? 'true' : undefined}>
        <Result model={model} state={state} say={say} notes={notes} />
      </div>
      {footer.start.length === 0 ? null : (
        <div className={styles.status}>
          <StatusSummary label={STATEMENT.footer} items={footer.start} />
          <StatusSummary label={STATEMENT.footerEnd} items={footer.end} />
        </div>
      )}
    </>
  );
}
