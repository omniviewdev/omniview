import {
  Badge,
  ColumnChooser,
  IconButton,
  menuTrigger,
  Pending,
  SegmentedControl,
  Status,
  tip,
  useMenu,
  WorkspaceToolbar,
} from '@omniviewdev/kit';
import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react';
import { useMaybeNotices } from '../../shell/notices/context';
import { copyToClipboard } from '../../shell/panel/logs/clipboard';
import type { GraphModel, GraphSnapshot } from '../core/model';
import type { Say } from '../core/present';
import { cellText, type Reading, type ResultRow } from '../core/results';
import { defaultToGraph, graphAvailable, rowFor, targetOf } from '../core/resultSelection';
import type { StatementAnswer } from '../core/statement';
import { STATEMENT } from '../words';
import styles from './Page.module.css';
import { chooserColumnsOf, Results, type ResultLayout } from './Results';

const GraphResult = lazy(async () => import('./ResultGraph'));
const Plan = lazy(async () => import('./Plan'));
const Raw = lazy(async () => import('./Raw'));

/** A field with a delimiter or a quote stays one field when pasted into a spreadsheet. */
const field = (text: string): string =>
  /[\t\n\r"]/u.test(text) ? `"${text.replaceAll('"', '""')}"` : text;

function tsvOf({ envelope }: StatementAnswer, read: Reading): string {
  const lines = [envelope.columns.map(({ name }) => field(name)).join('\t')];
  for (const row of envelope.rows) {
    lines.push(row.map((cell) => field(cellText(cell, read))).join('\t'));
  }

  return lines.join('\n');
}

/** Formatting is paid only for the format chosen, and only on the person's command. */
function Copy({ answer, read }: { readonly answer: StatementAnswer; readonly read: Reading }) {
  const announce = useMaybeNotices()?.announcer.polite.announce;
  const [failed, setFailed] = useState(false);
  const copy = (text: string) => {
    void copyToClipboard(text).then((copied) => {
      setFailed(!copied);
      announce?.(copied ? STATEMENT.copied : STATEMENT.copyFailed);
    });
  };

  const menu = useMenu(
    [
      {
        kind: 'action',
        id: 'tsv',
        label: STATEMENT.copyTSV,
        metadata: STATEMENT.copyScope,
        onSelect: () => {
          copy(tsvOf(answer, read));
        },
      },
      {
        kind: 'action',
        id: 'json',
        label: STATEMENT.copyJSON,
        onSelect: () => {
          copy(JSON.stringify(answer.result.envelope));
        },
      },
    ],
    answer,
  );
  return (
    <>
      {failed ? <Badge icon="ban" tone="warning" label={STATEMENT.copyFailed} /> : null}
      <IconButton
        icon="copy"
        label={STATEMENT.copy}
        variant="ghost"
        {...tip(STATEMENT.copy)}
        {...menuTrigger(menu)}
      />
    </>
  );
}

type Props = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly answer: StatementAnswer;
  readonly grid: ResultLayout;
  readonly empty: ReactNode;
};

type ResultTab = 'table' | 'graph' | 'plan' | 'raw';

/** Raw is the envelope of the selected result. A plan by itself never runs a statement, even when switching views. */
export function Answer({ model, state, say, answer, grid, empty }: Props) {
  const { query } = state;
  const { envelope, result } = answer;
  const { meta } = envelope;
  const read = { kindName: state.kindName, say };
  const { walk, setWalk, picked: held, setPicked, ...layout } = grid;
  const table = {
    envelope,
    read,
    link: { asOf: meta.live || meta.asOf === '' ? undefined : meta.asOf },
    ...layout,
  };
  // A fast read can finish before React paints the running state. Raw belongs only to the answer it was opened for.
  const [rawFor, setRawFor] = useState<number>();
  const raw = rawFor === query.resultId;
  const plan = query.sent?.explain === true;
  const run = plan ? query.paired?.envelope : envelope;
  const available = run !== undefined && graphAvailable(run);
  const preference = state.ui.resultView;
  const graph = useMemo(
    () =>
      available && (preference === 'graph' || (preference === 'auto' && defaultToGraph(envelope))),
    [available, preference, envelope],
  );
  const tab = raw ? 'raw' : plan ? 'plan' : graph ? 'graph' : 'table';
  const columns = useMemo(
    () =>
      tab === 'raw' || tab === 'graph' || envelope.rows.length === 0
        ? undefined
        : chooserColumnsOf(envelope.columns),
    [tab, envelope],
  );

  const picked = held?.of === envelope ? held : undefined;
  const row = useMemo(
    () =>
      tab === 'table' && picked?.target !== undefined
        ? rowFor(envelope, picked.target, picked.row)
        : picked?.row,
    [tab, envelope, picked],
  );
  const selectRow = (next: ResultRow | undefined): void => {
    setPicked(
      next === undefined
        ? undefined
        : { of: envelope, row: next.key, target: targetOf(envelope, next.cells) },
    );
  };

  const select = (kind: 'node' | 'edge', id: string | undefined): void => {
    // Selecting a node also asks to clear the edge, and vice versa. Clear only the requested kind.
    setPicked((last) =>
      id === undefined
        ? last?.target?.kind === kind
          ? undefined
          : last
        : { of: envelope, row: last?.of === envelope ? last.row : undefined, target: { kind, id } },
    );
  };

  let body: ReactNode;
  switch (tab) {
    case 'raw':
      body = <Raw envelope={result.envelope} />;
      break;
    case 'plan':
      body = <Plan {...table} cost={result.cost} budget={result.budget} />;
      break;
    case 'graph':
      body = (
        <GraphResult
          envelope={envelope}
          kindName={state.kindName}
          read={model.readResultNeighbours}
          at={query.sent?.at ?? ''}
          selection={picked?.target}
          onSelect={select}
          expanded={walk?.of === envelope ? walk.graph : undefined}
          onExpand={(next) => {
            setWalk(next === undefined ? undefined : { of: envelope, graph: next });
          }}
        />
      );
      break;
    case 'table':
      body = empty ?? (
        <Results {...table} selectedRow={row} onSelectRow={available ? selectRow : undefined} />
      );
      break;
  }

  return (
    <>
      <div className={styles.answerMarks}>
        <WorkspaceToolbar
          label={STATEMENT.tools}
          end={
            <>
              {columns === undefined ? null : (
                <ColumnChooser
                  label={STATEMENT.columns}
                  columns={columns}
                  layout={grid.layout}
                  onLayoutChange={grid.onLayoutChange}
                />
              )}
              <Copy answer={answer} read={read} />
            </>
          }
        >
          <SegmentedControl<ResultTab>
            label={STATEMENT.view.label}
            value={tab}
            options={[
              {
                value: 'table',
                icon: 'table',
                label: STATEMENT.view.table,
                disabledReason: run === undefined ? STATEMENT.view.notRun : undefined,
              },
              {
                value: 'graph',
                icon: 'waypoints',
                label: STATEMENT.view.graph,
                disabledReason: available ? undefined : STATEMENT.view.noResources,
              },
              {
                value: 'plan',
                icon: 'list-ordered',
                label: STATEMENT.view.plan,
                disabledReason: !plan && query.again ? STATEMENT.loading : undefined,
              },
              { value: 'raw', icon: 'code', label: STATEMENT.view.raw },
            ]}
            onValueChange={(value) => {
              setRawFor(value === 'raw' ? query.resultId : undefined);
              if (value !== 'raw') {
                model.showStatementResult(value === 'plan', value === 'graph' ? 'graph' : 'table');
              }
            }}
          />
        </WorkspaceToolbar>
      </div>
      <Suspense
        fallback={
          <Pending>
            <Status role="progress">{STATEMENT.loading}</Status>
          </Pending>
        }
      >
        {body}
      </Suspense>
    </>
  );
}
