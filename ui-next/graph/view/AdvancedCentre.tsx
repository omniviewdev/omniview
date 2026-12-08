import { Button, Chip, CodeEditor, EmptyState, KeyValue, Notice, Select, Status, StatusSummary, WorkspaceToolbar } from '@omniviewdev/kit';
import { useId, type ReactNode } from 'react';
import { failureRowsOf, statementFooterOf, statementNotesOf } from '../core/advanced';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { connectionName, ignoredBanners, problemLine, type Say } from '../core/present';
import type { StatementView } from '../core/statement';
import { STATEMENT } from '../words';
import { Banners } from './Banners';
import styles from './Page.module.css';
import { Results } from './Results';

// The Advanced view: a statement over what the history recorded, run on the person's word, and what came of it. The toolbar runs and cancels and says which time the statement reads as of; the editor takes the text (a refusal marks where the text is
// wrong); the notes say what the answer leaves out; the result is the answer's table, or the state that is not one, each said in its own words (running, cancelled, denied, failed, refused, an answer this version cannot read, no history for the time,
// no rows). The sentences are `present.ts`'s and `advanced.ts`'s; a choice is a call on the model.

type PanelProps = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say };

function Screen({ children }: { readonly children: ReactNode }) {
  return <div className={styles.screen}>{children}</div>;
}

function Toolbar({ model, state, say }: PanelProps) {
  const { advanced, request, ui } = state;
  const running = advanced.view.kind === 'running';
  const empty = advanced.text.trim() === '';
  return (
    <WorkspaceToolbar
      label={STATEMENT.landmark}
      end={
        <Chip tone="neutral" icon="eye" tip={STATEMENT.readOnlyTip}>
          {STATEMENT.readOnly}
        </Chip>
      }
    >
      <Button variant="primary" icon="play" busy={running} disabledReason={empty ? STATEMENT.emptyReason : undefined} onClick={model.runStatement}>
        {STATEMENT.run}
      </Button>
      <Button disabledReason={running ? undefined : STATEMENT.nothingRunning} onClick={model.cancelStatement}>
        {STATEMENT.cancel}
      </Button>
      {request.at === undefined ? (
        <Chip tone="neutral">{STATEMENT.at.now}</Chip>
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

/** The refusal of a statement in words: where it is wrong when the host says, and what is wrong with it. */
function refusalLine(view: Extract<StatementView, { readonly kind: 'refused' }>): string {
  const place = view.line < 1 ? '' : view.column < 1 ? STATEMENT.refused.placeLine(view.line) : STATEMENT.refused.place(view.line, view.column);
  return place === '' ? view.message : `${place} ${view.message}`;
}

function Result({ model, state, say }: PanelProps) {
  const { view } = state.advanced;
  switch (view.kind) {
    case 'idle':
      return (
        <Screen>
          <EmptyState icon={STATEMENT.idle.icon} title={STATEMENT.idle.title} hint={STATEMENT.idle.hint} />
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
        <Screen>
          <EmptyState icon={STATEMENT.cancelled.icon} title={STATEMENT.cancelled.title} hint={STATEMENT.cancelled.hint} action={{ label: STATEMENT.cancelled.again, onSelect: model.runStatement }} />
        </Screen>
      );
    case 'denied':
      return (
        <Screen>
          <EmptyState icon={STATEMENT.denied.icon} title={STATEMENT.denied.title} hint={STATEMENT.denied.hint} />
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
          >
            {problemLine(view.problem)}
          </Notice>
          <KeyValue rows={failureRowsOf(view.problem, connectionName(state)).map((row) => ({ label: row.label, value: row.value, mono: row.mono }))} />
        </Screen>
      );
    case 'unreadable':
      return (
        <Screen>
          <EmptyState icon={STATEMENT.unreadable.icon} title={STATEMENT.unreadable.title} hint={STATEMENT.unreadable.hint} />
        </Screen>
      );
    case 'version': {
      const words = STATEMENT.version(view.version);
      return (
        <Screen>
          <EmptyState icon={words.icon} title={words.title} hint={words.hint} />
        </Screen>
      );
    }

    case 'before-start': {
      const words = STATEMENT.beforeStart(say.moment(view.start));
      return (
        <Screen>
          <EmptyState
            icon={words.icon}
            title={words.title}
            hint={words.hint}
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
        return (
          <Screen>
            <EmptyState icon={STATEMENT.noRows.icon} title={STATEMENT.noRows.title} hint={envelope.meta.complete ? STATEMENT.noRows.complete : STATEMENT.noRows.incomplete} />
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
        <Toolbar model={model} state={state} say={say} />
      </div>
      <Banners banners={ignored} run={() => undefined} />
      <div className={styles.editor}>
        <CodeEditor uri={`statement-${id.replaceAll(/[^A-Za-z0-9_-]/gu, '')}`} language="text" accessibleLabel={STATEMENT.editor} value={advanced.text} onChange={model.setStatement} markers={advanced.markers} onRun={model.runStatement} wrap />
      </div>
      {notes.length === 0 ? null : (
        <div className={styles.banners}>
          {notes.map((note) => (
            <Notice
              key={note.id}
              tone={note.tone}
              title={note.title}
              actions={note.offers?.map((offer) => (
                <Button
                  key={offer.label}
                  size="row"
                  onClick={() => {
                    model.setStatement(offer.text);
                  }}
                >
                  {offer.label}
                </Button>
              ))}
            >
              {note.message}
            </Notice>
          ))}
        </div>
      )}
      <div className={styles.results} role="region" aria-label={STATEMENT.results}>
        <Result model={model} state={state} say={say} />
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
