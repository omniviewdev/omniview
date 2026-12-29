import { formatUnit, UNITS, type GraphChip, type UnitId } from '@omniviewdev/kit';
import type {
  GraphSignalSubject,
  MetricCatalog,
  MetricObservation,
  MetricSource,
  MetricTarget,
  PreparedMetricUnit,
  UseMetricCatalogOptions,
} from '@omniviewdev/runtime/api';
import { addressKey, type GraphChipHint } from '@omniviewdev/runtime/ui/v2';
import { compareText } from '../../shell/core/values';

export type GraphSignalChoice = { readonly id: string; readonly name: string };
export type GraphSignalValues = ReadonlyMap<string, readonly GraphChip[]>;
/** Matched visual hints by node ID and metric ID. The subject fences a reused node ID against stale declarations. */
export type GraphSignalThresholds = ReadonlyMap<
  string,
  { readonly subject: GraphSignalSubject; readonly metrics: ReadonlyMap<string, GraphChipHint> }
>;
export const NO_VALUES: GraphSignalValues = new Map();

const CARD_MEASURES = 2;

type Owner = Pick<UseMetricCatalogOptions, 'ownerPluginID' | 'ownerConnectionID' | 'resourceKey'>;
export type SignalGroup = {
  readonly key: string;
  readonly owner: Owner;
  readonly subjects: readonly GraphSignalSubject[];
};

type Measure = GraphSignalChoice & { readonly unit: UnitId; readonly source: MetricSource };
export type SignalBatch = {
  readonly targets: readonly MetricTarget[];
  readonly byToken: ReadonlyMap<string, GraphSignalSubject>;
  readonly metricIDs: readonly string[];
  readonly metrics: ReadonlyMap<string, Measure>;
};

type Plan = {
  readonly choices: readonly GraphSignalChoice[];
  readonly batches: readonly SignalBatch[];
};
const NO_PLAN: Plan = { choices: [], batches: [] };

export const bySignalId = (a: { readonly id: string }, b: { readonly id: string }) =>
  compareText(a.id, b.id);
export const signalChipId = (id: string) => `signal:${id}`;

/** The publication is bounded and ordered by node ID. Neither a display name nor the address's provider chooses an owner. */
export function graphSignalGroups(subjects: readonly GraphSignalSubject[]): readonly SignalGroup[] {
  const groups = new Map<string, { key: string; owner: Owner; subjects: GraphSignalSubject[] }>();
  for (const subject of subjects) {
    const { pluginID: ownerPluginID, route, reference, addressKey: token } = subject.resource;
    const ownerConnectionID = route.connection;
    const resourceKey = reference.address.type;
    if (!token || !ownerPluginID || !ownerConnectionID || !resourceKey) {
      continue;
    }

    const key = JSON.stringify([ownerPluginID, ownerConnectionID, resourceKey]);
    let group = groups.get(key);
    if (!group) {
      group = { key, owner: { ownerPluginID, ownerConnectionID, resourceKey }, subjects: [] };
      groups.set(key, group);
    }

    group.subjects.push(subject);
  }

  return [...groups.values()];
}

/** The hub key covers the address, not the route or incarnation. */
export function sameSignalSubject(a: GraphSignalSubject, b: GraphSignalSubject): boolean {
  if (a === b) {
    return true;
  }

  const left = a.resource;
  const right = b.resource;
  return (
    a.id === b.id &&
    left.addressKey === right.addressKey &&
    left.pluginID === right.pluginID &&
    left.route.connection === right.route.connection &&
    (left.reference.incarnation ?? null) === (right.reference.incarnation ?? null)
  );
}

/** A pan can retire a card before the next scheduled publication. */
export function visibleSignalSubjects(
  published: readonly GraphSignalSubject[],
  current: readonly GraphSignalSubject[],
): ReadonlyMap<string, GraphSignalSubject> {
  const held = new Map(published.map((subject) => [subject.id, subject]));
  const visible = new Map<string, GraphSignalSubject>();
  for (const member of current) {
    if (visible.size === held.size) {
      break;
    }

    const subject = held.get(member.id);
    if (subject && sameSignalSubject(subject, member)) {
      visible.set(subject.id, subject);
    }
  }

  return visible;
}

/** With a nonempty publication, an empty selection means catalog mode. Explicit IDs never fall back to another measure. */
export function graphSignalPlan(
  group: SignalGroup,
  catalog: MetricCatalog | null | undefined,
  measures: readonly string[],
): Plan {
  if (!catalog?.metrics?.length || !(catalog.max_targets > 0)) {
    return NO_PLAN;
  }

  const available: Measure[] = [];
  for (const descriptor of catalog.metrics) {
    const source = descriptor.source ?? catalog.source;
    if (
      descriptor.resource_key !== group.owner.resourceKey ||
      !descriptor.shapes.includes('current') ||
      !source?.plugin_id ||
      !source.connection_id ||
      (source.native &&
        (source.plugin_id !== group.owner.ownerPluginID ||
          source.connection_id !== group.owner.ownerConnectionID))
    ) {
      continue;
    }

    const unit = UNITS.find((entry) => entry.id === descriptor.unit);
    if (unit) {
      available.push({
        id: descriptor.id,
        name: descriptor.name.trim() ? descriptor.name : descriptor.id,
        unit: unit.id,
        source,
      });
    }
  }

  available.sort(bySignalId);
  const choices = available.map(({ id, name }) => ({ id, name }));
  const selected = measures.length
    ? available.filter(({ id }) => measures.includes(id))
    : available.slice(0, CARD_MEASURES);
  if (!selected.length) {
    return { choices, batches: [] };
  }

  const metrics = new Map(selected.map((metric) => [metric.id, metric]));
  const metricIDs = selected.map(({ id }) => id);
  const batches: SignalBatch[] = [];
  for (let at = 0; at < group.subjects.length; at += catalog.max_targets) {
    const targets: MetricTarget[] = [];
    const byToken = new Map<string, GraphSignalSubject>();
    for (const subject of group.subjects.slice(at, at + catalog.max_targets)) {
      const { addressKey: token, reference, route } = subject.resource;
      targets.push({ token, reference, route });
      byToken.set(token, subject);
    }

    batches.push({ targets, byToken, metrics, metricIDs });
  }

  return { choices, batches };
}

function sameSource(source: MetricSource, other: MetricSource): boolean {
  return (
    source.plugin_id === other.plugin_id &&
    source.connection_id === other.connection_id &&
    source.datasource_uid === other.datasource_uid &&
    source.datasource_kind === other.datasource_kind &&
    (source.native ?? false) === (other.native ?? false)
  );
}

/** A retained sample may predate a catalog change. Never reinterpret its base unit. */
function inBaseUnit(sample: PreparedMetricUnit, unit: UnitId): boolean {
  switch (sample.kind) {
    case 'cpu':
    case 'duration':
      return sample.base === unit;
    case 'rate':
      return unit === (sample.numerator === 'bytes' ? 'bytes_per_second' : 'count_per_second');
    case 'number':
      return unit === 'none';
    case 'bytes':
    case 'count':
    case 'percent':
    case 'ratio':
      return sample.kind === unit;
  }
}

function aboveThreshold(
  thresholds: GraphSignalThresholds,
  subject: GraphSignalSubject,
  metric: Measure,
  value: number,
): boolean {
  const entry = thresholds.get(subject.id);
  if (!entry || !sameSignalSubject(entry.subject, subject)) {
    return false;
  }

  const hint = entry.metrics.get(metric.id);
  if (hint?.attentionAbove === undefined || !Number.isFinite(hint.attentionAbove)) {
    return false;
  }

  // A duration hint uses milliseconds. Otherwise an omitted format takes the catalog's base unit.
  return hint.format === 'duration'
    ? metric.unit === 'seconds' && value > hint.attentionAbove / 1000
    : (hint.format === undefined || hint.format === metric.unit) && value > hint.attentionAbove;
}

/** Discovery selects measures; only the delivered catalog and its own admitted samples can supply a value. */
export function graphSignalValues(
  batch: SignalBatch,
  observation: Pick<MetricObservation, 'results' | 'catalog' | 'error'>,
  thresholds?: GraphSignalThresholds,
): GraphSignalValues {
  const { catalog, results, error } = observation;
  if (error !== null || !catalog?.metrics?.length || !results.length) {
    return NO_VALUES;
  }

  const descriptors = new Map(catalog.metrics.map((descriptor) => [descriptor.id, descriptor]));
  const values = new Map<string, GraphChip[]>();
  for (const result of results) {
    if (
      result.status !== 'ok' ||
      result.freshness !== 'fresh' ||
      result.value === null ||
      !Number.isFinite(result.value) ||
      result.points.length ||
      !result.unit
    ) {
      continue;
    }

    const subject = batch.byToken.get(result.resourceToken);
    const metric = batch.metrics.get(result.metricID);
    const descriptor = descriptors.get(result.metricID);
    if (
      !subject ||
      !metric ||
      !descriptor ||
      !descriptor.shapes.includes('current') ||
      descriptor.unit !== metric.unit ||
      !inBaseUnit(result.unit, metric.unit)
    ) {
      continue;
    }

    const { reference, route } = subject.resource;
    if (
      descriptor.resource_key !== reference.address.type ||
      route.connection !== result.resourceRoute.connection ||
      (reference.incarnation ?? undefined) !== result.resourceReference.incarnation ||
      addressKey(result.resourceReference.address) !== addressKey(reference.address)
    ) {
      continue;
    }

    const source = descriptor.source ?? catalog.source;
    if (
      !result.source ||
      !sameSource(metric.source, source) ||
      !sameSource(source, result.source)
    ) {
      continue;
    }

    const warning = thresholds && aboveThreshold(thresholds, subject, metric, result.value);
    const text = formatUnit(result.value, metric.unit);
    if (!text) {
      continue;
    }

    const chip: GraphChip = {
      id: signalChipId(metric.id),
      text,
      tip: `${metric.name}: ${text}`,
      ...(warning && { tone: 'warning' }),
    };
    const row = values.get(subject.id);
    if (row) {
      row.push(chip);
    } else {
      values.set(subject.id, [chip]);
    }
  }

  for (const row of values.values()) {
    row.sort(bySignalId);
  }

  return values.size === 0 ? NO_VALUES : values;
}
