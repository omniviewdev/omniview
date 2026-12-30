import { FailureFacts } from './FailureFacts';
import {
  Button,
  Chip,
  CodeEditor,
  Disclosure,
  EmptyState,
  IconButton,
  menuTrigger,
  Notice,
  runChord,
  Select,
  Status,
  StatusSummary,
  TabPanel,
  Tabs,
  Text,
  TextInput,
  tip,
  useMenu,
  WorkspaceToolbar,
  type CodeEditorSelection,
  type MenuItem,
  type TabsItem,
} from '@omniviewdev/kit';
import { useEffect, useId, useMemo, useState } from 'react';
import {
  failureRowsOf,
  isEdited,
  replacesUnrun,
  runIsPrimary,
  statementNotesOf,
  titleOf,
  type StatementNote,
} from '../core/query';
import { asOfOf, completionOf, limitOf, STATEMENT_LANGUAGE } from '../core/language';
import { rawOffset } from '../core/diagnostic';
import { createCheck } from '../core/language/check';
import { partOf } from '../core/language/split';
import { ownTimeOf, statementFooterOf, type StatementFooter } from '../core/language/display';
import { formatStatement } from '../core/language/format';
import { hoverOf, signatureOf } from '../core/language/help';
import { problemFor } from '../core/language/problems';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { draftOf } from '../core/parameters';
import { connectionName, ignoredBanners, type Say } from '../core/present';
import type { StatementView } from '../core/statement';
import { FAILURE, LANGUAGE, STATEMENT } from '../words';
import { Answer } from './Answer';
import { Banners } from './Banners';
import { PageMenu } from './Legend';
import { Marks } from './Marks';
import styles from './Page.module.css';
import { useResultLayout, type ResultLayout } from './Results';
import { Screen } from './States';
import { Question } from '../../shell/Question';

// The Query view: a statement over what the history recorded, run on the person's word, and what came of it. The toolbar runs (and cancels while it runs) and says which time the statement reads as of; the editor takes the text (a refusal marks where the text is
// wrong); the result is the answer's table, or the state that is not one (running, cancelled, denied, failed, refused, an answer this version cannot read, no history for the time, no rows), each a glyph and a title. Under the result is the footer of a grid: the count with what
// the answer leaves out as marks, the statement's own LIMIT as a token that selects the clause, the page size and Load more, and the time it read and how long it took. A statement that was edited after it ran dims its answer and shows a pencil, and Run is the main command.
// A tip is a name: no sentence stands on the view, and what a mark means beyond its name is in the Legend, behind the overflow menu. A choice is a call on the model.

type PanelProps = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say };
type NotedProps = PanelProps & {
  readonly notes: readonly StatementNote[];
  readonly grid: ResultLayout;
};

/** The statements that were run in this window: each opens in the tab that is open, or in a new one. The text of a statement is the person's own and is drawn as text. Replacing a statement that has not run asks first, as an example does. */
function RecentMenu({ model, state }: Pick<PanelProps, 'model' | 'state'>) {
  const { recent, tabsFull } = state.query;
  const [pending, setPending] = useState<string | undefined>();
  const items = useMemo<readonly MenuItem[]>(
    () =>
      recent.length === 0
        ? [
            {
              kind: 'action',
              id: 'none',
              label: STATEMENT.recent.none,
              disabled: true,
              onSelect: () => undefined,
            },
          ]
        : [
            ...recent.map((text, index): MenuItem => ({
              kind: 'submenu',
              id: `recent-${index}`,
              label: titleOf(text) || STATEMENT.tabs.untitled,
              items: [
                {
                  kind: 'action',
                  id: 'here',
                  label: STATEMENT.recent.here,
                  onSelect: () => {
                    if (replacesUnrun(state.query)) {
                      setPending(text);
                    } else {
                      model.openRecent(text, 'here');
                    }
                  },
                },
                {
                  kind: 'action',
                  id: 'new',
                  label: STATEMENT.recent.elsewhere,
                  disabled: tabsFull ? STATEMENT.tabs.full : undefined,
                  onSelect: () => {
                    model.openRecent(text, 'new');
                  },
                },
              ],
            })),
            { kind: 'separator', id: 'rule' },
            {
              kind: 'action',
              id: 'clear',
              label: STATEMENT.recent.clear,
              destructive: true,
              onSelect: model.clearRecent,
            },
          ],
    [recent, tabsFull, model, state.query],
  );
  const menu = useMenu(items);
  return (
    <>
      <IconButton
        icon="history"
        label={STATEMENT.recent.label}
        variant="ghost"
        {...tip(STATEMENT.recent.label)}
        {...menuTrigger(menu)}
      />
      {pending === undefined ? null : (
        <Question
          of="query text"
          title={STATEMENT.replace.title}
          icon="code"
          message={STATEMENT.replace.message}
          confirmLabel={STATEMENT.replace.confirm}
          onConfirm={() => {
            model.openRecent(pending, 'here');
            setPending(undefined);
          }}
          onCancel={() => {
            setPending(undefined);
          }}
        />
      )}
    </>
  );
}

/** The strip of the statements of this Graph tab, with the commands that open one and close the one that is open. A tab is named by the first words of its statement; one whose statement names its own time says so with a clock. */
function StatementTabs({
  id,
  model,
  state,
}: Pick<PanelProps, 'model' | 'state'> & { readonly id: string }) {
  const { tabs, activeTab, tabsFull } = state.query;
  const faces = useMemo<readonly TabsItem[]>(
    () =>
      tabs.map(({ id: tab, text }) => ({
        id: tab,
        label: titleOf(text) || STATEMENT.tabs.untitled,
        icon: asOfOf(text) === undefined ? undefined : 'clock',
      })),
    [tabs],
  );
  const open = faces.find((face) => face.id === activeTab);
  return (
    <div className={styles.statementTabs} data-graph-part="statement-tabs">
      <Tabs
        id={id}
        label={STATEMENT.tabs.label}
        tabs={faces}
        selected={activeTab}
        onSelect={model.selectStatementTab}
      />
      <IconButton
        icon="close"
        label={STATEMENT.tabs.close(open?.label ?? STATEMENT.tabs.untitled)}
        variant="ghost"
        onClick={() => {
          model.closeStatementTab(activeTab);
        }}
      />
      <IconButton
        icon="plus"
        label={STATEMENT.tabs.add}
        variant="ghost"
        disabledReason={tabsFull ? STATEMENT.tabs.full : undefined}
        onClick={model.openStatementTab}
      />
    </div>
  );
}

/** The statement that a run would send now, as the text of it and where it starts in the editor's text: the part at the caret or the selection, else all of it. Its time and its limit are its own, not those of the others in the text. */
function runningOf({ text, part }: GraphSnapshot['query']): {
  readonly text: string;
  readonly offset: number;
} {
  return part === undefined || part.start === part.end
    ? { text, offset: 0 }
    : { text: text.slice(part.start, part.end), offset: part.start };
}

/** The statement that ran, found in the text as it is now while the text is the one that ran; the one that would run now when it was edited since. */
function ranOf(query: GraphSnapshot['query']): { readonly text: string; readonly offset: number } {
  const { sent, text, changed } = query;
  if (sent === undefined || changed) {
    return runningOf(query);
  }

  if (sent.within === undefined) {
    return { text, offset: 0 };
  }

  const start = rawOffset(text, sent.within.start);
  return {
    text: text.slice(start, rawOffset(text, sent.within.start + sent.text.length)),
    offset: start,
  };
}

function Toolbar({ model, state, say }: PanelProps) {
  const { query, request, ui } = state;
  const running = query.view.kind === 'running';
  const empty = query.text.trim() === '';
  // A statement that names its own time (AS OF) reads that one: the time shown does not apply, so the toolbar says which time it is, and there is nothing to choose.
  const own = ownTimeOf(runningOf(query).text, say);
  // The chord that runs it, written by the editor's own rule (the one that decides the key it answers to): the one second line of the tip of Run.
  const [chord] = useState(() => runChord());
  return (
    <WorkspaceToolbar
      label={STATEMENT.landmark}
      end={
        <>
          <Marks marks={isEdited(query) ? [{ icon: 'pencil', ...STATEMENT.marks.edited }] : []} />
          <Chip tone="neutral" icon="eye">
            {STATEMENT.readOnly}
          </Chip>
          <RecentMenu model={model} state={state} />
          <PageMenu
            actions={[
              {
                kind: 'action',
                id: 'explain',
                label: STATEMENT.explain,
                icon: 'list-ordered',
                shortcut: STATEMENT.explainChord(chord),
                disabled: empty ? STATEMENT.emptyReason : undefined,
                onSelect: model.explainStatement,
              },
              {
                kind: 'action',
                id: 'format',
                label: LANGUAGE.format,
                disabled: empty ? STATEMENT.emptyReason : undefined,
                onSelect: () => {
                  model.setStatement(formatStatement(query.text));
                },
              },
            ]}
          />
        </>
      }
    >
      <Button
        variant={runIsPrimary(query) ? 'primary' : 'secondary'}
        icon="play"
        busy={running}
        disabledReason={empty ? STATEMENT.emptyReason : undefined}
        {...tip(STATEMENT.run, { shortcut: chord })}
        onClick={model.runStatement}
      >
        {STATEMENT.run}
      </Button>
      {running ? <Button onClick={model.cancelStatement}>{STATEMENT.cancel}</Button> : null}
      {own !== undefined ? (
        <Chip tone="neutral" icon="clock" mono={own.written} tip={STATEMENT.at.own}>
          {own.text}
        </Chip>
      ) : request.at === undefined ? (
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
  const place =
    view.line < 1
      ? ''
      : view.column < 1
        ? STATEMENT.refused.placeLine(view.line)
        : STATEMENT.refused.place(view.line, view.column);
  return place === '' ? view.message : `${place} ${view.message}`;
}

function Result({ model, state, say, notes, grid }: NotedProps) {
  const { view, sent } = state.query;
  const retry = model.retryStatement;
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
          <Status role="progress">
            {sent?.explain ? STATEMENT.explaining : STATEMENT.running}
          </Status>
        </Screen>
      );
    case 'cancelled':
      return (
        <Screen description={STATEMENT.cancelled.description}>
          <EmptyState
            icon={STATEMENT.cancelled.icon}
            title={STATEMENT.cancelled.title}
            action={{
              label: sent?.explain ? STATEMENT.explainAgain : STATEMENT.cancelled.again,
              onSelect: retry,
            }}
          />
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
            title={sent?.explain ? STATEMENT.planFailed.title : STATEMENT.failed.title}
            live="alert"
            actions={
              <Button size="row" onClick={retry}>
                {sent?.explain ? STATEMENT.explainAgain : STATEMENT.failed.retry}
              </Button>
            }
          />
          <Disclosure title={FAILURE.title}>
            <FailureFacts
              state={state}
              rows={failureRowsOf(view.problem, connectionName(state), sent?.explain)}
            />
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
      const words = STATEMENT.version;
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
              label: sent?.explain ? STATEMENT.explainNow : words.action,
              onSelect: () => {
                model.setStatementAt('live');
                retry();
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
      let empty = null;
      if (envelope.rows.length === 0 && !sent?.explain) {
        // The history names a kind by its token: when the statement says it as the page does, that is the one thing to offer, and its title is the tip of the button.
        const kind = notes.find((note) => note.id.startsWith('kind:'));
        const words = envelope.meta.complete
          ? STATEMENT.noRows.complete
          : STATEMENT.noRows.incomplete;
        const said = [words.description, kind?.message]
          .filter((sentence) => sentence !== undefined)
          .join(' ');
        empty = (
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

      return (
        <Answer answer={view} model={model} state={state} say={say} grid={grid} empty={empty} />
      );
    }
  }
}

type FooterProps = {
  readonly model: GraphModel;
  readonly footer: StatementFooter;
  readonly again: boolean;
  readonly onLimit: (() => void) | undefined;
};

/**
 * The line under the result, as the footer of a database tool's grid is: the count and the marks of what the answer may get wrong, the statement's own LIMIT as a token (it selects the clause in the editor while the editor still has one), the page size and
 * Load more, and at the other end the time it read and how long it took. Load more is there only while the rows are what cut the answer, and says why it does nothing once the steps are used up.
 */
function Footer({ model, footer, again, onLimit }: FooterProps) {
  const { more } = footer;
  return (
    <div className={styles.status} data-graph-part="result-footer">
      <div className={styles.footerStart}>
        <StatusSummary label={STATEMENT.footer} items={footer.start} />
        {footer.limit === undefined ? null : onLimit === undefined ? (
          <Chip tone="neutral" mono>
            {footer.limit}
          </Chip>
        ) : (
          <Chip tone="neutral" mono tip={STATEMENT.limit} onClick={onLimit}>
            {footer.limit}
          </Chip>
        )}
        <span className={styles.pageSize}>
          <Select
            label={STATEMENT.pageSize.label}
            value={footer.size}
            options={footer.sizes}
            onValueChange={(value) => {
              model.setStatementRows(Number(value));
            }}
          />
        </span>
        {more === undefined ? null : (
          <Button
            size="row"
            icon="plus"
            busy={again}
            disabledReason={more.kind === 'maximum' ? STATEMENT.more.maximum : undefined}
            onClick={model.loadMoreRows}
          >
            {STATEMENT.more.label}
          </Button>
        )}
      </div>
      <StatusSummary label={STATEMENT.footerEnd} items={footer.end} />
    </div>
  );
}

function Problems({
  model,
  state,
  select,
}: Pick<PanelProps, 'model' | 'state'> & {
  readonly select: (range: CodeEditorSelection) => void;
}) {
  const { text, checked, catalog } = state.query;
  if (checked === undefined) {
    return null;
  }

  const kinds =
    checked === null && catalog.kind === 'ready'
      ? catalog.catalog.types.map(({ name }) => ({ token: name, name: state.kindName(name) }))
      : [];
  const problem = problemFor(
    text,
    checked,
    kinds,
    state.query.part === undefined || state.query.part.start === state.query.part.end
      ? undefined
      : state.query.part,
  );
  if (problem === undefined) {
    return null;
  }

  const { line, column, code, offset, fixes } = problem;
  const label = LANGUAGE.problem(line, column, code);
  return (
    <div className={styles.problems} role="group" aria-label={LANGUAGE.problems}>
      <Text tone="muted">{LANGUAGE.problems}</Text>
      {offset === undefined ? (
        <Text>{label}</Text>
      ) : (
        <Button
          size="row"
          variant="ghost"
          onClick={() => {
            select({ start: offset, end: offset });
          }}
        >
          {label}
        </Button>
      )}
      {fixes.map((fix) => (
        <Button
          key={fix.label}
          size="row"
          onClick={() => {
            model.setStatement(fix.apply());
          }}
        >
          {fix.label}
        </Button>
      ))}
    </div>
  );
}

export function QueryPanel({ model, state, say }: PanelProps) {
  const id = useId();
  useEffect(() => model.attachChecks(createCheck), [model]);
  useEffect(() => model.attachParts(partOf), [model]);
  const { query } = state;
  const notes = statementNotesOf(state);
  const footer = statementFooterOf(state, say);
  const ignored = ignoredBanners(state);
  // What the editor is asked to select: each press of the LIMIT is a new request, and the same one is never asked twice. The range is read from the text as it is now, so a statement that was edited since it ran still finds its clause, and one that has none now selects nothing.
  const [selected, setSelected] = useState<CodeEditorSelection | undefined>();
  const ran = ranOf(query);
  const found = footer?.limit === undefined ? undefined : limitOf(ran.text);
  const limit =
    found === undefined
      ? undefined
      : { start: found.start + ran.offset, end: found.end + ran.offset };
  // Keep column choices through another run of the same statement.
  const grid = useResultLayout(query.sent, query.resultId);
  const strip = `${id}-statements`;
  return (
    <>
      <StatementTabs id={strip} model={model} state={state} />
      <TabPanel id={strip} selected={query.activeTab} data-graph-statements="">
        <div className={styles.toolbar}>
          <Toolbar model={model} state={state} say={say} />
        </div>
        <Banners banners={ignored} run={() => undefined} />
        <div
          className={styles.editor}
          onKeyDownCapture={(event) => {
            if (
              event.key !== 'Enter' ||
              !event.shiftKey ||
              !(event.metaKey || event.ctrlKey) ||
              event.altKey ||
              event.defaultPrevented ||
              event.nativeEvent.isComposing
            ) {
              return;
            }

            // Find and Replace are also textareas. Only the statement has the accessible label we give the editor.
            const target = event.target;
            if (
              !(target instanceof HTMLElement) ||
              target.getAttribute('aria-label') !== STATEMENT.editor
            ) {
              return;
            }

            event.preventDefault();
            event.stopPropagation();
            if (!event.repeat) {
              model.explainStatement();
            }
          }}
        >
          <CodeEditor
            uri={`statement-${id.replaceAll(/[^A-Za-z0-9_-]/gu, '')}-${query.activeTab.replaceAll(/[^A-Za-z0-9_-]/gu, '')}`}
            language={STATEMENT_LANGUAGE}
            completion={completionOf(state)}
            hover={(request) =>
              hoverOf(
                {
                  kindName: state.kindName,
                  catalog: query.catalog.kind === 'ready' ? query.catalog.catalog : undefined,
                  recording: state.access.kind === 'ready' ? state.access.recording : undefined,
                  joins: query.joins,
                },
                request,
              )
            }
            signature={signatureOf}
            accessibleLabel={STATEMENT.editor}
            autoFocus
            value={query.text}
            onChange={model.setStatement}
            markers={query.markers}
            select={selected}
            onRun={model.runStatement}
            onSelectionChange={model.setStatementSelection}
            openAt={query.caret}
            wrap
          />
        </div>
        <Problems model={model} state={state} select={setSelected} />
        {query.parameters.length === 0 ? null : (
          <div className={styles.parameters} role="group" aria-label={STATEMENT.parameters.label}>
            {query.parameters.map(({ name }) => {
              const label = STATEMENT.parameters.name(name);
              return (
                <div className={styles.parameter} key={name}>
                  <Text tone="muted">{label}</Text>
                  <TextInput
                    mono
                    label={label}
                    placeholder={STATEMENT.parameters.json}
                    invalid={
                      !query.changed &&
                      query.view.kind === 'refused' &&
                      query.view.parameter === name
                    }
                    value={draftOf(query.params, name)}
                    onValueChange={(json) => {
                      model.setStatementParam(name, json);
                    }}
                  />
                </div>
              );
            })}
          </div>
        )}
        <div
          className={styles.results}
          role="region"
          aria-label={STATEMENT.results}
          aria-busy={query.again ? 'true' : undefined}
          data-graph-stale={isEdited(query) ? 'true' : undefined}
        >
          {query.paired &&
          query.sent?.explain &&
          query.view.kind !== 'ready' &&
          query.view.kind !== 'running' ? (
            <div className={styles.answerMarks}>
              <Button
                size="row"
                icon="table"
                onClick={() => {
                  model.showStatementResult(false);
                }}
              >
                {STATEMENT.view.table}
              </Button>
            </div>
          ) : null}
          <Result model={model} state={state} say={say} notes={notes} grid={grid} />
        </div>
        {footer === undefined ? null : (
          <Footer
            model={model}
            footer={footer}
            again={query.again}
            onLimit={
              limit === undefined
                ? undefined
                : () => {
                    setSelected({ start: limit.start, end: limit.end });
                  }
            }
          />
        )}
      </TabPanel>
    </>
  );
}
