import type { GraphChip } from '@omniviewdev/kit';
import {
  useGraphSignalDemand,
  useMetricCatalog,
  useMetricObservation,
  type GraphSignalSubject,
} from '@omniviewdev/runtime/api';
import { useCallback, useEffectEvent, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  bySignalId,
  graphSignalGroups,
  graphSignalPlan,
  graphSignalValues,
  NO_VALUES,
  sameSignalSubject,
  signalChipId,
  visibleSignalSubjects,
  type GraphSignalChoice,
  type GraphSignalThresholds,
  type GraphSignalValues,
  type SignalBatch,
  type SignalGroup,
} from './graphSignalValues';
import { compareText } from '../../shell/core/values';

export type { GraphSignalChoice, GraphSignalThresholds } from './graphSignalValues';

const NO_CHOICES: readonly GraphSignalChoice[] = [];
const MAX_CHOICES = 32;
const REFRESH_MS = 30_000;

type Props = {
  readonly subjects: readonly GraphSignalSubject[];
  /** Explicit metric IDs, or the first two current measures of each catalog. An empty array disables discovery too. */
  readonly measures: readonly string[] | 'catalog';
  /** Resolved plugin declarations affect only chip paint, never the observation request. */
  readonly thresholds?: GraphSignalThresholds | undefined;
  readonly enabled: boolean;
  readonly onValues: (values: GraphSignalValues) => void;
  readonly onChoices?: (choices: readonly GraphSignalChoice[]) => void;
};

type Submit<K, V> = (key: K, report: V | undefined) => void;

/** Each mounted observation replaces just its own answer. Dropping one never clears a sibling's answer. */
function useReports<K, V>() {
  const [reports, setReports] = useState<ReadonlyMap<K, V>>(() => new Map());
  const submit = useCallback<Submit<K, V>>((key, report) => {
    setReports((previous) => {
      if (previous.get(key) === report) {
        return previous;
      }

      const next = new Map(previous);
      if (report === undefined) {
        next.delete(key);
      } else {
        next.set(key, report);
      }

      return next;
    });
  }, []);
  return [reports, submit] as const;
}

function useReport<K, V>(submit: Submit<K, V> | undefined, key: K, report: V | undefined) {
  useLayoutEffect(() => {
    submit?.(key, report);
  }, [submit, key, report]);
  useLayoutEffect(
    () => () => {
      submit?.(key, undefined);
    },
    [submit, key],
  );
}

type BatchProps = {
  readonly group: SignalGroup;
  readonly batch: SignalBatch;
  readonly thresholds: Props['thresholds'];
  readonly submit: Submit<SignalBatch, GraphSignalValues>;
};

function ObserveBatch({ group, batch, thresholds, submit }: BatchProps) {
  const { results, catalog, error } = useMetricObservation({
    ...group.owner,
    targets: batch.targets,
    metricIDs: batch.metricIDs,
    shape: 'current',
    intervalMs: REFRESH_MS,
  });
  const values = useMemo(
    () => graphSignalValues(batch, { results, catalog, error }, thresholds),
    [batch, results, catalog, error, thresholds],
  );
  useReport(submit, batch, values.size ? values : undefined);
  return null;
}

type GroupProps = {
  readonly group: SignalGroup;
  readonly measures: readonly string[];
  readonly thresholds: Props['thresholds'];
  readonly visible: ReadonlyMap<string, GraphSignalSubject>;
  readonly selected: ReadonlySet<string> | undefined;
  readonly submit: BatchProps['submit'];
  readonly choices: Submit<string, readonly GraphSignalChoice[]> | undefined;
};

function ObserveGroup({
  group,
  measures,
  thresholds,
  visible,
  selected,
  submit,
  choices,
}: GroupProps) {
  const { data, isSuccess } = useMetricCatalog(group.owner);
  const plan = useMemo(
    () => graphSignalPlan(group, isSuccess ? data : null, measures),
    [group, isSuccess, data, measures],
  );
  useReport(choices, group.key, plan.choices.length ? plan.choices : undefined);
  return plan.batches.map((batch, index) => {
    if (selected && !batch.metricIDs.some((id) => selected.has(signalChipId(id)))) {
      return null;
    }

    for (const { id } of batch.byToken.values()) {
      if (visible.has(id)) {
        return (
          <ObserveBatch
            key={index}
            group={group}
            batch={batch}
            thresholds={thresholds}
            submit={submit}
          />
        );
      }
    }

    return null;
  });
}

/** Mask departures immediately without reopening a batch on each pan. Keep rows whose rendered values did not change. */
function shownValues(
  previous: GraphSignalValues,
  reports: ReadonlyMap<SignalBatch, GraphSignalValues>,
  visible: ReadonlyMap<string, GraphSignalSubject>,
  selected: ReadonlySet<string> | undefined,
): GraphSignalValues {
  if (!reports.size || !visible.size) {
    return NO_VALUES;
  }

  const rows: Array<[string, readonly GraphChip[]]> = [];
  let hasChanges = false;
  for (const [batch, values] of reports) {
    for (const subject of batch.byToken.values()) {
      const active = visible.get(subject.id);
      const row = values.get(subject.id);
      if (!active || !row || !sameSignalSubject(subject, active)) {
        continue;
      }

      const chips =
        selected && !row.every(({ id }) => selected.has(id))
          ? row.filter(({ id }) => selected.has(id))
          : row;
      if (!chips.length) {
        continue;
      }

      const old = previous.get(subject.id);
      if (
        old?.length === chips.length &&
        chips.every((chip, index) => {
          const before = old[index];
          return (
            before?.id === chip.id &&
            before.text === chip.text &&
            before.tip === chip.tip &&
            before.tone === chip.tone
          );
        })
      ) {
        rows.push([subject.id, old]);
      } else {
        rows.push([subject.id, chips]);
        hasChanges = true;
      }
    }
  }

  if (!hasChanges && previous.size === rows.length) {
    return previous;
  }

  return rows.length ? new Map(rows.sort(([a], [b]) => compareText(a, b))) : NO_VALUES;
}

/** Headless: only the runtime owns collection, sample expiry and lease cleanup. The caller supplies live, on-screen nodes. */
export function GraphSignalObserver({
  subjects,
  measures,
  thresholds,
  enabled,
  onValues,
  onChoices,
}: Props) {
  const demand = useGraphSignalDemand(subjects, measures, enabled);
  const groups = useMemo(() => graphSignalGroups(demand.subjects), [demand.subjects]);
  const visible = useMemo(
    () => visibleSignalSubjects(demand.subjects, subjects),
    [demand.subjects, subjects],
  );
  const selected = useMemo(
    () => (measures === 'catalog' ? undefined : new Set(measures.map(signalChipId))),
    [measures],
  );
  const active = useMemo(
    () => groups.filter((group) => group.subjects.some(({ id }) => visible.has(id))),
    [groups, visible],
  );
  const [reports, submit] = useReports<SignalBatch, GraphSignalValues>();
  const [catalogs, choices] = useReports<string, readonly GraphSignalChoice[]>();
  const delivered = useRef(NO_VALUES);
  const offered = useRef(NO_CHOICES);

  useLayoutEffect(() => {
    const next = shownValues(delivered.current, reports, visible, selected);
    if (next !== delivered.current) {
      delivered.current = next;
      onValues(next);
    }
  }, [reports, visible, selected, onValues]);

  useLayoutEffect(() => {
    if (!onChoices) {
      offered.current = NO_CHOICES;
      return;
    }

    const all = new Map<string, GraphSignalChoice>();
    for (const group of active) {
      for (const choice of catalogs.get(group.key) ?? NO_CHOICES) {
        if (!all.has(choice.id)) {
          all.set(choice.id, choice);
        }
      }
    }

    const next = [...all.values()].sort(bySignalId).slice(0, MAX_CHOICES);
    const old = offered.current;
    if (
      old.length !== next.length ||
      next.some(({ id, name }, index) => id !== old[index]?.id || name !== old[index]?.name)
    ) {
      offered.current = next;
      onChoices(next);
    }
  }, [active, catalogs, onChoices]);

  const release = useEffectEvent(() => {
    if (delivered.current.size) {
      delivered.current = NO_VALUES;
      onValues(NO_VALUES);
    }

    if (offered.current.length) {
      offered.current = NO_CHOICES;
      onChoices?.(NO_CHOICES);
    }
  });
  useLayoutEffect(
    () => () => {
      release();
    },
    [],
  );

  return active.length
    ? active.map((group) => (
        <ObserveGroup
          key={group.key}
          group={group}
          measures={demand.measures}
          thresholds={thresholds}
          visible={visible}
          selected={selected}
          submit={submit}
          choices={onChoices ? choices : undefined}
        />
      ))
    : null;
}
