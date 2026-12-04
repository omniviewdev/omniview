import { Button, Count, FacetLabel, Icon, IconButton, ListFilterBar, Pending, SearchField, tip, type ListFilterBarField, type ListFilterBarRule } from '@omniviewdev/kit';
import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ListFilterCatalog, ListFilterField, ListFilterSource } from './definition';
import styles from './FilterListToolbar.module.css';
import { EMPTY_LIST_FILTER, listFilterValueLabel, startListFilterOptions, type AppliedListFilter, type CompiledListFilter, type ListFilterOptions } from './listFilters';
import { snapshotTime, type SnapshotRead } from './providerSnapshot';
import { useFilterSuggestionFocus } from './useFilterSuggestionFocus';
import { SEARCH_DELAY_MS, useSearchDraft } from './useSearchDraft';

const EMPTY: readonly never[] = [];

export type ListFilterHintFault<TRow> = {
  readonly source: Pick<ListFilterSource<TRow>, 'rows' | 'filtering'>;
  readonly plan: CompiledListFilter<TRow>;
  readonly fault: string;
  readonly faultKey?: string | undefined;
  readonly authorityRevoked?: true;
};

export type FilterListToolbarProps<TRow> = {
  readonly title: string;
  readonly catalog: ListFilterCatalog<TRow>;
  readonly publication: Pick<ListFilterSource<TRow>, 'rows' | 'filtering'>;
  /** The persisted scope, including the list owner. */
  readonly contextKey: string;
  readonly applied: AppliedListFilter;
  readonly plan: CompiledListFilter<TRow>;
  readonly faultReason: string | undefined;
  readonly onActiveHintFault: (fault: ListFilterHintFault<TRow>) => void;
  /** A reason on refusal. An accepted commit changes the applied view and its memory together. */
  readonly commit: (next: AppliedListFilter) => string | undefined;
  readonly pinned: readonly string[];
  readonly pin: (ids: readonly string[]) => string | undefined;
  /** The list has nothing to apply yet (it is loading): the lane is drawn and takes a draft, which is applied when the rows arrive. */
  readonly pending?: boolean | undefined;
  readonly localEnabled?: boolean | undefined;
  readonly snapshot?: SnapshotFacet | undefined;
};

type SnapshotFacet = {
  readonly field: string;
  readonly selected: readonly string[];
  readonly scopeLabel: string | undefined;
  readonly blocked: string | undefined;
  readonly view: SnapshotRead | undefined;
  readonly onDemand: (open: boolean) => void;
  readonly onSelect: (values: readonly string[]) => void;
  readonly retry: () => void;
};

type Clause = AppliedListFilter['clauses'][number];
type KeyClause = Extract<Clause, { readonly key: string }>;
type KeyField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'keyed' }>;
type HintContext<TRow> = Pick<FilterListToolbarProps<TRow>, 'catalog' | 'publication' | 'contextKey' | 'plan' | 'faultReason' | 'onActiveHintFault'>;
type ChangeSlot = (before: Clause | undefined, after: Clause | undefined) => string | undefined;
type ReportRevocation = (field: string, key: string) => void;

const isKeyClause = (clause: Clause): clause is KeyClause => 'key' in clause && typeof clause.key === 'string';

export function allowedKeyMode<TRow>(field: KeyField<TRow>, key: string): 'presence' | 'values' | undefined {
  try {
    const mode = field.keyMode(key);
    return mode === 'presence' || mode === 'values' ? mode : undefined;
  } catch {
    return undefined;
  }
}

function selectionReader<TRow>(
  field: ListFilterField<TRow>, clauses: readonly Clause[], faulted: boolean,
  reportRevocation: ReportRevocation,
): ListFilterBarField['readSelection'] {
  const [first] = clauses;
  if (first === undefined) {
    return undefined;
  }

  if (faulted) {
    const selection = { withheld: clauses.length };
    return () => selection;
  }

  if (field.kind === 'keyed') {
    const withheld = { withheld: clauses.length };
    if (!clauses.every(isKeyClause)) {
      return () => withheld;
    }

    const keyedClauses = clauses;
    let selection: { readonly rules: readonly ListFilterBarRule[] } | undefined;
    let denial: { readonly key: string; readonly result: { readonly withheld: number; readonly onWithheld: () => void } } | undefined;
    // The owner can revoke a key while a hover is waiting, without replacing the catalog or the query.
    return () => {
      for (const { key, op } of keyedClauses) {
        const mode = allowedKeyMode(field, key);
        if (mode === undefined || (mode === 'presence' && op === 'oneOf')) {
          selection = undefined;
          if (denial?.key !== key) {
            denial = { key, result: { ...withheld, onWithheld: () => {
              reportRevocation(field.id, key);
            } } };
          }

          return denial.result;
        }
      }

      selection ??= {
        rules: keyedClauses.map(({ key, op, values }): ListFilterBarRule => op === 'oneOf'
          ? { key, op: 'anyOf', values: values.map((label) => ({ label })) }
          : { key, op: op === 'exists' ? 'present' : 'missing' }),
      };
      return selection;
    };
  }

  const values: Array<Extract<ListFilterBarRule, { readonly op: 'anyOf' }>['values'][number]> = [];
  for (const value of first.values) {
    if (field.kind === 'choice' || field.kind === 'provider-choice') {
      const option = field.options.find((candidate) => candidate.value === value);
      if (option === undefined) {
        return () => ({ withheld: 1 });
      }

      const { label, visual } = option;
      values.push({ label, visual });
    } else {
      values.push({ label: value });
    }
  }

  const selection = { rules: [{ op: 'anyOf', values }] } as const;
  return () => selection;
}

function useReportPreviewRevocation<TRow>({ publication, plan, onActiveHintFault }: HintContext<TRow>): ReportRevocation {
  const scope = useMemo(() => ({ source: publication, plan }), [publication, plan]);
  const current = useRef<{ readonly scope: typeof scope; reported: boolean } | undefined>(undefined);
  useLayoutEffect(() => {
    current.current = { scope, reported: false };
    return () => {
      current.current = undefined;
    };
  }, [scope]);

  return useCallback<ReportRevocation>((fault, faultKey) => {
    // The kit reports in layout. Deliver only after the enclosing toolbar has committed its scope.
    queueMicrotask(() => {
      const active = current.current;
      if (active?.scope === scope && !active.reported) {
        active.reported = true;
        onActiveHintFault({ ...scope, fault, faultKey, authorityRevoked: true });
      }
    });
  }, [scope, onActiveHintFault]);
}

function useReportRevokedKey<TRow>(context: HintContext<TRow>, field: string, key: string | undefined, revoked: boolean) {
  const { publication, plan, onActiveHintFault } = context;
  useLayoutEffect(() => {
    if (revoked && key !== undefined) {
      onActiveHintFault({ source: publication, plan, fault: field, faultKey: key, authorityRevoked: true });
    }
  }, [publication, plan, onActiveHintFault, field, key, revoked]);
}

function useFilterHints<TRow>(context: HintContext<TRow>, field: ListFilterField<TRow>, draft: string, key?: string) {
  const { publication, plan, contextKey, faultReason, onActiveHintFault } = context;
  const request = useMemo(() => faultReason === undefined
    ? { source: publication, plan, contextKey, field, draft, ...(key === undefined ? {} : { key }) } : undefined,
  [publication, plan, contextKey, field, draft, key, faultReason]);
  const [answer, setAnswer] = useState<{ readonly request: NonNullable<typeof request>; readonly result: ListFilterOptions }>();
  // A previous publication, plan or draft must not be visible even before effect cleanup.
  const result = answer?.request === request ? answer?.result : undefined;

  useLayoutEffect(() => {
    if (request === undefined) {
      return;
    }

    const controller = new AbortController();
    const { signal } = controller;
    startListFilterOptions({ ...request, signal, onResult: (next) => {
      if (signal.aborted) {
        return;
      }

      const { fault, faultKey } = next;
      const failedSlot = fault === undefined || fault === '' ? undefined
        : request.plan.clauses.find(({ field: active, key: activeKey }) => active.id === fault && activeKey === faultKey);
      // Losing exact-value hints does not invalidate a still-authorized presence clause.
      const valuePolicyOnly = failedSlot?.key !== undefined && failedSlot.key === request.key && failedSlot.field === request.field
        && failedSlot.op !== 'oneOf' && allowedKeyMode(failedSlot.field, failedSlot.key) === 'presence';
      if (fault !== undefined && (fault === '' ? request.plan.text !== '' : failedSlot !== undefined && !valuePolicyOnly)) {
        onActiveHintFault({ source: request.source, plan: request.plan, fault, faultKey });
      } else {
        setAnswer({ request, result: next });
      }
    } });

    // Activity disconnects this effect when the tab is hidden.
    return () => {
      controller.abort();
      setAnswer(undefined);
    };
  }, [request, onActiveHintFault]);

  const fault = result?.fault;
  const faultLabel = fault === '' ? undefined : context.catalog.fields.find(({ id }) => id === fault)?.label;
  const noun = field.kind === 'keyed' && key === undefined ? 'keys' : 'values';
  const reason = faultReason ?? (fault === undefined ? undefined
    : fault === '' ? 'Search is unavailable.' : `${faultLabel ?? fault} filter ${noun} are unavailable.`);
  return { hints: reason === undefined ? result : undefined, reason, pending: request !== undefined && result === undefined };
}

function Problem({ message }: { readonly message: string | undefined }) {
  return message === undefined ? null : <p role="status" className={styles.problem}>{message}</p>;
}

function OptionCount({ id, count, partial }: {
  readonly id: string;
  readonly count: number | string | undefined;
  readonly partial: boolean | undefined;
}) {
  return count === undefined ? null : (
    <span className={styles.count} id={id} data-ov-part="option-count" aria-hidden="true"><Count value={count} />{partial ? ' loaded' : null}</span>
  );
}

/** Provider choices never go through a row reader or the local hint scanner. */
function SnapshotEditor({ field, snapshot }: {
  readonly field: Extract<ListFilterField<never>, { kind: 'provider-choice' }>;
  readonly snapshot: SnapshotFacet;
}) {
  const { selected, blocked, view, scopeLabel, onDemand, onSelect, retry } = snapshot;
  const id = useId();
  useLayoutEffect(() => {
    if (blocked === undefined) {
      onDemand(true);
      return () => {
        onDemand(false);
      };
    }
  }, [blocked, onDemand]);

  const counts = blocked === undefined && view?.kind === 'ready' ? view : undefined;
  let total: string | undefined;
  if (counts !== undefined) {
    let base = BigInt(counts.missingCount) + BigInt(counts.nullCount) + BigInt(counts.otherCount);
    for (const count of counts.buckets.values()) {
      base += BigInt(count);
    }

    total = String(base);
  }

  const failure = view?.kind === 'failed' ? view : undefined;
  const status = blocked ?? failure?.message ?? (counts === undefined
    ? 'Reading scoped snapshot…'
    : `Snapshot counts · ${scopeLabel} · observed ${snapshotTime(counts.observedAt)}`);
  const unavailable = blocked !== undefined || (failure !== undefined && !failure.retryable);
  return (
    <div className={styles.editor} role="group" aria-label={`${field.label} values`}>
      <p className={styles.status}>Choose values to open a snapshot, not a live filter.</p>
      <p role="status" className={styles.status}>{status}</p>
      <div className={styles.options}>
        <div className={styles.counted} data-ov-part="filter-option">
          <button type="button" className={styles.option} aria-pressed={selected.length === 0}
            aria-describedby={total === undefined ? undefined : id} onClick={() => {
              onSelect(EMPTY);
            }}>
            <span data-ov-part="option-label">{`Any ${field.label.toLowerCase()}`}</span>
          </button>
          <OptionCount id={id} count={total} partial={false} />
        </div>
        {field.options.map(({ value, label, visual, description }, index) => {
          const checked = selected.includes(value);
          const count = counts?.buckets.get(value);
          const optionId = `${id}-${index}`;
          return (
            <div key={value} className={styles.counted} data-ov-part="filter-option">
              <label className={styles.option}>
                <input type="checkbox" checked={checked} disabled={unavailable || (!checked && counts !== undefined && count === undefined)}
                  aria-describedby={count === undefined ? undefined : optionId} onChange={() => {
                    onSelect(checked ? selected.filter(item => item !== value) : [...selected, value]);
                  }} />
                <span className={styles.optionText}>
                  <span className={styles.label} data-ov-part="option-label"><FacetLabel visual={visual}>{label}</FacetLabel></span>
                  {description === undefined ? null : <span className={styles.description} aria-hidden="true">{description}</span>}
                </span>
              </label>
              <OptionCount id={optionId} count={count} partial={false} />
            </div>
          );
        })}
      </div>
      {counts !== undefined && (counts.missingCount !== '0' || counts.nullCount !== '0' || counts.otherCount !== '0') ? (
        <p className={styles.status}>{`Outside these choices: ${counts.missingCount} missing, ${counts.nullCount} null, ${counts.otherCount} other.`}</p>
      ) : null}
      {selected.length === 0 && blocked === undefined && failure?.retryable === true ? (
        <Button size="compact" variant="ghost" onClick={retry}>Retry snapshot counts</Button>
      ) : null}
    </div>
  );
}

function ValueEditor<TRow>({ context, field, slotKey, selected, onChange, onValuesWithheld }: {
  readonly context: HintContext<TRow>;
  readonly field: ListFilterField<TRow>;
  readonly slotKey?: string | undefined;
  readonly selected: readonly string[];
  readonly onChange: (values: readonly string[]) => string | undefined;
  readonly onValuesWithheld?: (() => void) | undefined;
}) {
  'use no memo';
  // A hint completion can observe a changed owner policy on the same field and key.
  const root = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const countId = useId();
  const [draft, setDraft] = useState('');
  const [problem, setProblem] = useState<string>();
  const { hints, reason, pending } = useFilterHints(context, field, draft, slotKey);
  const navigation = useFilterSuggestionFocus(root, list, 'filter-editor-search', pending);
  const chosen = useMemo(() => new Set(selected), [selected]);
  const options = useMemo<ListFilterOptions['options']>(() => {
    if (hints !== undefined) {
      return hints.options;
    }

    if (field.kind === 'choice') {
      return reason === undefined ? field.options : field.options.filter(({ value }) => chosen.has(value));
    }

    return selected.map((value) => ({ value, label: listFilterValueLabel(field, value) }));
  }, [hints, reason, field, selected, chosen]);
  const searchable = field.kind !== 'choice';
  const slotLabel = slotKey === undefined ? undefined : listFilterValueLabel(field, slotKey);
  const name = slotLabel === undefined ? `${field.label} values` : `Values for ${slotLabel}`;
  const searchLabel = slotLabel === undefined ? `Search ${field.label}` : `Search values for ${slotLabel}`;
  const any = `Any ${field.label.toLowerCase()}`;
  const canUseDraft = reason === undefined && searchable && draft !== '' && !chosen.has(draft);
  const canUseEmpty = slotKey !== undefined && reason === undefined && draft === '' && !options.some(({ value }) => value === '');
  const waiting = reason === undefined && pending && options.length === 0;
  const status = reason ?? (pending ? (options.length === 0 ? 'Loading values…' : undefined) : hints?.more ? 'More matches · keep typing'
    : options.length !== 0 ? undefined : hints?.partial ? 'No suggested values yet'
      : draft.trim() === '' ? 'No suggested values' : 'No matching suggestions');
  const valuePolicy = field.kind === 'keyed' && slotKey !== undefined ? allowedKeyMode(field, slotKey) : 'values';
  useReportRevokedKey(context, field.id, slotKey, valuePolicy === undefined || (valuePolicy === 'presence' && selected.length > 0));
  useLayoutEffect(() => {
    if (valuePolicy !== 'values') {
      onValuesWithheld?.();
    }
  }, [valuePolicy, onValuesWithheld]);

  const update = (values: readonly string[]) => {
    const nextProblem = onChange(values);
    setProblem(nextProblem);
    return nextProblem === undefined;
  };

  const applyDraft = () => {
    if (canUseDraft && update([...selected, draft])) {
      setDraft('');
      navigation.searchInput()?.focus({ preventScroll: true });
    }
  };

  if (valuePolicy !== 'values') {
    return <Problem message="This key no longer allows exact values." />;
  }

  return (
    <div ref={root} className={styles.editor} role="group" aria-label={name} onKeyDown={navigation.onKeyDown}
      onFocusCapture={navigation.onFocusCapture} onBlurCapture={navigation.onBlurCapture} onPointerDownCapture={navigation.onPointerDownCapture}>
      {searchable && reason === undefined ? (
        <SearchField label={searchLabel} placeholder={slotLabel === undefined ? undefined : 'Find or type a value'} data-ov-part="filter-editor-search" value={draft} onValueChange={(value) => {
          navigation.forget();
          setDraft(value);
          setProblem(undefined);
        }} onSubmit={() => {
          if (navigation.canSubmitLiteral()) {
            applyDraft();
          }
        }} />
      ) : null}
      <div ref={list} className={styles.options}>
        {slotKey === undefined && (reason === undefined || selected.length > 0) ? (
          <div className={styles.counted} data-ov-part="filter-option">
            <button type="button" className={styles.option} aria-pressed={selected.length === 0}
              aria-describedby={hints?.total === undefined ? undefined : countId} onClick={() => update(EMPTY)}>
              <span data-ov-part="option-label"><FacetLabel>{any}</FacetLabel></span>
            </button>
            <OptionCount id={countId} count={hints?.total} partial={hints?.partial} />
          </div>
        ) : null}
        {canUseDraft && !options.some(({ value }) => value === draft) ? (
          <button type="button" className={styles.option} data-ov-filter-suggestion={draft} data-ov-filter-literal="" onClick={applyDraft}>
            <span className={styles.label}>{`Use “${listFilterValueLabel(field, draft)}”`}</span>
          </button>
        ) : null}
        {canUseEmpty ? (
          <button type="button" className={styles.option} data-ov-filter-suggestion="" data-ov-filter-literal="" onClick={() => {
            if (update([...selected, ''])) {
              navigation.searchInput()?.focus({ preventScroll: true });
            }
          }}>Use empty string</button>
        ) : null}
        {options.map(({ value, label, visual, description, count }, index) => {
          const id = `${countId}-${index}`;
          const labelId = description === undefined ? undefined : `${id}-label`;
          const descriptionId = description === undefined ? undefined : `${id}-description`;
          const describedBy = count === undefined ? descriptionId : descriptionId === undefined ? id : `${descriptionId} ${id}`;
          const checked = chosen.has(value);
          return (
            <div key={value} className={styles.counted} data-ov-part="filter-option">
              <label className={styles.option}>
                <input type="checkbox" checked={checked} aria-labelledby={labelId} aria-describedby={describedBy}
                  data-ov-filter-suggestion={hints === undefined || (checked && draft !== '') ? undefined : value} onChange={() => {
                    const changed = update(checked ? selected.filter((item) => item !== value) : [...selected, value]);
                    if (changed && checked && searchable) {
                      navigation.searchInput()?.focus({ preventScroll: true });
                    }
                  }} />
                <span className={styles.optionText}>
                  <span className={styles.label} id={labelId} data-ov-part="option-label">
                    <FacetLabel visual={visual}>{label}</FacetLabel>
                  </span>
                  {description === undefined ? null : <span className={styles.description} id={descriptionId} data-ov-clip="">{description}</span>}
                </span>
              </label>
              <OptionCount id={id} count={count} partial={hints?.partial} />
            </div>
          );
        })}
      </div>
      {status === undefined ? null : <p role="status" className={styles.status}>{waiting ? <Pending>{status}</Pending> : status}</p>}
      <Problem message={problem} />
    </div>
  );
}

function KeyEditor<TRow>({ context, field, clause, changeSlot, onRemove }: {
  readonly context: HintContext<TRow>;
  readonly field: KeyField<TRow>;
  readonly clause: KeyClause;
  readonly changeSlot: ChangeSlot;
  readonly onRemove: () => string | undefined;
}) {
  'use no memo';
  // Local interaction must recheck owner policy even when the catalog is unchanged.
  const { key, op, values } = clause;
  const mode = allowedKeyMode(field, key);
  const revoked = mode === undefined || (mode === 'presence' && op === 'oneOf');
  useReportRevokedKey(context, field.id, key, revoked);
  const keyLabel = revoked ? 'Unavailable key' : listFilterValueLabel(field, key);
  const removeLabel = `Remove key ${keyLabel}`;
  const canUseValues = mode === 'values';
  const [showValues, setShowValues] = useState(false);
  const [problem, setProblem] = useState<string>();
  const valueId = useId();
  const open = canUseValues && showValues;
  const disabledReason = context.faultReason ?? (revoked ? 'This filter key is no longer available.' : undefined);
  const choose = (next: 'exists' | 'absent') => {
    const refusal = op === next ? undefined : changeSlot(clause, { ...clause, op: next, values: EMPTY });
    setProblem(refusal);
    if (refusal === undefined) {
      setShowValues(false);
    }
  };

  return (
    <div className={styles.key} role="group" aria-label={`${field.label}: ${keyLabel}`} data-ov-filter-key={revoked ? undefined : key}>
      <strong className={styles.keyName} data-ov-clip=""
        data-ov-full={keyLabel !== key && !revoked && key !== '' ? keyLabel : undefined}>
        {revoked || key === '' ? keyLabel : <bdi data-ov-selectable="">{key}</bdi>}
      </strong>
      <div className={styles.operators} onFocus={({ currentTarget, target }) => {
        if (currentTarget.scrollWidth > currentTarget.clientWidth) {
          target.scrollIntoView({ block: 'nearest', inline: 'nearest' });
        }
      }}>
        <Button size="row" pressed={op === 'exists'} icon={op === 'exists' ? 'check' : undefined}
          disabledReason={disabledReason} onClick={() => {
            choose('exists'); 
          }}>Present</Button>
        <Button size="row" pressed={op === 'absent'} icon={op === 'absent' ? 'check' : undefined}
          disabledReason={disabledReason} onClick={() => {
            choose('absent'); 
          }}>Missing</Button>
        {canUseValues ? (
          <Button size="row" aria-expanded={open} aria-controls={open ? valueId : undefined}
            description={op === 'oneOf' ? 'Applied' : undefined} icon={op === 'oneOf' ? 'check' : undefined}
            disabledReason={op === 'oneOf' ? undefined : disabledReason}
            onClick={() => {
              setShowValues(!showValues); 
            }}>Any of</Button>
        ) : null}
        <IconButton icon="close" size="row" variant="ghost" label={removeLabel} {...tip(removeLabel)} onClick={() => {
          setProblem(onRemove());
        }} />
      </div>
      {open ? (
        <div id={valueId}>
          <ValueEditor context={context} field={field} slotKey={key} selected={values}
            onValuesWithheld={() => {
              setShowValues(false);
            }}
            onChange={(next) => next.length === 0 ? onRemove() : changeSlot(clause, { ...clause, op: 'oneOf', values: next })} />
        </div>
      ) : op === 'oneOf' && canUseValues ? (
        <ul className={styles.applied} role="list" aria-label={`Applied values for ${keyLabel}`}>
          {values.map((value) => {
            const label = listFilterValueLabel(field, value);
            return (
              <li key={value} className={styles.operand} aria-label={label === value ? undefined : label}>
                {value === '' ? label : <bdi data-ov-selectable="">{value}</bdi>}
              </li>
            );
          })}
        </ul>
      ) : null}
      <Problem message={problem} />
    </div>
  );
}

function KeyedEditor<TRow>({ context, field, slots, changeSlot }: {
  readonly context: HintContext<TRow>;
  readonly field: KeyField<TRow>;
  readonly slots: readonly Clause[];
  readonly changeSlot: ChangeSlot;
}) {
  'use no memo';
  // Owner policy can change without replacing the hint response.
  const root = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const focus = useRef<{ readonly key?: string } | undefined>(undefined);
  const appliedId = useId();
  const [draft, setDraft] = useState('');
  const [problem, setProblem] = useState<{ readonly message: string }>();
  const { hints, reason, pending } = useFilterHints(context, field, draft);
  const navigation = useFilterSuggestionFocus(root, list, 'filter-key-search', pending);
  const { searchInput } = navigation;
  const clauses = useMemo(() => slots === EMPTY ? EMPTY : slots.filter(isKeyClause), [slots]);
  const keys = hints?.options.filter(({ value }) =>
    !clauses.some(({ key }) => key === value) && allowedKeyMode(field, value) !== undefined) ?? EMPTY;
  const canUseDraft = draft !== '' && reason === undefined && !clauses.some(({ key }) => key === draft) && allowedKeyMode(field, draft) !== undefined;
  const waiting = reason === undefined && pending && (clauses.length === 0 || draft !== '');
  const status = reason ?? (pending ? (clauses.length === 0 || draft !== '' ? 'Loading keys…' : undefined) : hints?.more ? 'More matches · keep typing'
    : keys.length !== 0 ? undefined : hints?.partial ? 'No suggested keys yet'
      : draft === '' ? 'No suggested keys' : 'No matching keys');

  useLayoutEffect(() => {
    const target = focus.current;
    if (target === undefined) {
      return;
    }

    focus.current = undefined;
    if (target.key !== undefined) {
      for (const group of root.current?.querySelectorAll('[data-ov-filter-key]') ?? EMPTY) {
        if (group.getAttribute('data-ov-filter-key') === target.key) {
          group.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus();
          return;
        }
      }
    }

    searchInput()?.focus();
  }, [clauses, root, searchInput]);

  const choose = (key: string) => {
    if (allowedKeyMode(field, key) === undefined) {
      // Each refusal must refresh the visible suggestions, even if its message repeats.
      setProblem({ message: 'This filter key is unavailable.' });
      return;
    }

    const refusal = changeSlot(undefined, { field: field.id, key, op: 'exists', values: EMPTY });
    setProblem(refusal === undefined ? undefined : { message: refusal });
    if (refusal === undefined) {
      focus.current = { key };
      setDraft('');
    }
  };

  return (
    <div className={styles.editor} ref={root} onKeyDown={navigation.onKeyDown}
      onFocusCapture={navigation.onFocusCapture} onBlurCapture={navigation.onBlurCapture} onPointerDownCapture={navigation.onPointerDownCapture}>
      {clauses.length > 0 ? (
        <div className={styles.appliedKeys} role="group" aria-labelledby={appliedId}>
          <p className={styles.appliedCaption} id={appliedId}>Applied</p>
          {clauses.map((clause) => (
            <KeyEditor key={clause.key} context={context} field={field} clause={clause} changeSlot={changeSlot} onRemove={() => {
              const refusal = changeSlot(clause, undefined);
              if (refusal === undefined) {
                focus.current = {};
              }

              return refusal;
            }} />
          ))}
        </div>
      ) : null}
      {reason === undefined ? (
        <>
          <SearchField label={`Search ${field.label} keys`} placeholder="Find or type a key" data-ov-part="filter-key-search"
            value={draft} onValueChange={(value) => {
              navigation.forget();
              setDraft(value);
              setProblem(undefined);
            }} onSubmit={() => {
              if (canUseDraft && navigation.canSubmitLiteral()) {
                choose(draft);
              }
            }} />
          <div ref={list} className={styles.options} role="group" aria-label={`${field.label} keys`}>
            {canUseDraft && !keys.some(({ value }) => value === draft) ? (
              <button type="button" className={`${styles.option} ${styles.addKey}`} data-ov-filter-suggestion={draft} data-ov-filter-literal="" onClick={() => {
                choose(draft);
              }}>
                <Icon name="plus" size={12} />
                <span className={styles.label}>{`Use key “${listFilterValueLabel(field, draft)}”`}</span>
              </button>
            ) : null}
            {keys.map(({ value, label }) => {
              const leafStart = label.lastIndexOf('/') + 1;
              return (
                <button key={value} type="button" className={`${styles.option} ${styles.addKey}`} aria-label={label}
                  data-ov-filter-suggestion={value} onClick={() => {
                    choose(value);
                  }}>
                  <Icon name="plus" size={12} />
                  <span className={styles.keyName}>
                    {leafStart > 0 && leafStart < label.length ? (
                      <><span className={styles.keyPrefix}>{label.slice(0, leafStart)}</span>{label.slice(leafStart)}</>
                    ) : label}
                  </span>
                </button>
              );
            })}
          </div>
        </>
      ) : null}
      {status === undefined ? null : <p role="status" className={styles.status}>{waiting ? <Pending>{status}</Pending> : status}</p>}
      <Problem message={problem?.message} />
    </div>
  );
}

/** Drafts live below the collection so typing, opening and browsing cannot rerender its table. */
export function FilterListToolbar<TRow>(props: FilterListToolbarProps<TRow>) {
  const { title, catalog, applied, commit, pinned, pin, faultReason, localEnabled = true, snapshot } = props;
  const pending = props.pending === true;
  const typed = useRef(false);
  const paused = pending || !localEnabled;
  const wasPaused = useRef(paused);
  const [searchProblem, setSearchProblem] = useState<string>();
  const [pinProblem, setPinProblem] = useState<string>();
  const [changeProblem, setChangeProblem] = useState<string>();
  const search = useSearchDraft(SEARCH_DELAY_MS, {
    initial: applied.text,
    accept: (text) => {
      if (paused) {
        return false;
      }

      const problem = commit({ ...applied, text });
      setSearchProblem(problem);
      return problem === undefined;
    },
  });
  // What was typed while the list loaded is applied when it can be; a saved search the person did not touch is put in the field. Every transition out of pending is seen, whichever way the toolbar came to it. The draft hook is told
  // what the list really applies first, and applies the draft through its own path, so a later clear is a change like any other.
  useLayoutEffect(() => {
    const resumed = wasPaused.current && !paused;
    wasPaused.current = paused;
    if (!resumed) {
      return;
    }

    if (typed.current) {
      typed.current = false;
      search.adopt(applied.text, true);
      search.flush();
    } else {
      search.adopt(applied.text);
    }
  });
  const snapshotField = snapshot?.field;
  const snapshotValues = snapshot?.selected;
  const liveClauses = localEnabled ? applied.clauses : EMPTY;
  const byField = useMemo(() => {
    const clauses = new Map<string, Clause[]>();
    for (const clause of liveClauses) {
      const fieldClauses = clauses.get(clause.field);
      if (fieldClauses === undefined) {
        clauses.set(clause.field, [clause]);
      } else {
        fieldClauses.push(clause);
      }
    }

    if (snapshotField !== undefined && snapshotValues !== undefined && snapshotValues.length !== 0) {
      clauses.set(snapshotField, [{ field: snapshotField, values: snapshotValues }]);
    }

    return clauses;
  }, [liveClauses, snapshotField, snapshotValues]);
  const reportRevocation = useReportPreviewRevocation(props);
  const appliedOrder = useMemo(() => byField.size === 0 ? EMPTY : [...byField.keys()], [byField]);
  const faulted = faultReason !== undefined;
  const fields = useMemo(() => catalog.fields.map((entry): ListFilterBarField => {
    const { id, label, aliases, visual, description } = entry;
    return { id, label, aliases, visual, description, readSelection: selectionReader(entry, byField.get(id) ?? EMPTY, faulted && entry.kind !== 'provider-choice', reportRevocation) };
  }), [catalog, byField, faulted, reportRevocation]);

  const changeSlot: ChangeSlot = (before, after) => {
    if (before === undefined && after === undefined) {
      return undefined;
    }

    const clauses = applied.clauses.slice();
    if (before === undefined) {
      if (after !== undefined) {
        clauses.push(after);
      }
    } else {
      const index = clauses.indexOf(before);
      if (after === undefined) {
        clauses.splice(index, 1);
      } else {
        clauses[index] = after;
      }
    }

    return commit({ ...applied, clauses });
  };

  return (
    <>
      <ListFilterBar
        label={`Search and filter ${title}`}
        search={!localEnabled && !pending ? null : <SearchField label={`Search ${title}`} value={search.draft} invalid={searchProblem !== undefined} onValueChange={(value) => {
          typed.current = true;
          if (value === applied.text) {
            setSearchProblem(undefined);
          }

          search.change(value);
        }} onSubmit={search.flush} />}
        pending={snapshot !== undefined && snapshot.blocked === undefined ? false : undefined}
        fields={fields}
        pinned={pinned}
        appliedOrder={appliedOrder}
        primary={catalog.primary}
        panelMessage={pinProblem}
        onPinnedChange={(ids) => {
          setPinProblem(pin(ids));
        }}
        renderEditor={(id) => {
          const field = catalog.fields.find((entry) => entry.id === id);
          if (field === undefined) {
            return null;
          }

          if (field.kind === 'provider-choice') {
            return snapshot?.field === id ? <SnapshotEditor field={field} snapshot={snapshot} /> : null;
          }

          if (!localEnabled) {
            return <Problem message="Live filters are unavailable here. Use the live list to edit them." />;
          }

          const clauses = byField.get(id) ?? EMPTY;
          if (field.kind === 'keyed') {
            return <KeyedEditor context={props} field={field} slots={clauses} changeSlot={changeSlot} />;
          }

          const [clause] = clauses;
          return <ValueEditor context={props} field={field} selected={clause?.values ?? EMPTY}
            onChange={(values) => changeSlot(clause, values.length === 0 ? undefined : { field: id, values })} />;
        }}
        onRemoveField={(id) => {
          if (id === snapshotField) {
            snapshot?.onSelect(EMPTY);
            return;
          }

          setChangeProblem(commit({ ...applied, clauses: applied.clauses.filter(({ field }) => field !== id) }));
        }}
        onClear={() => {
          if (snapshotValues !== undefined && snapshotValues.length !== 0) {
            snapshot?.onSelect(EMPTY);
            return;
          }

          const problem = commit(EMPTY_LIST_FILTER);
          setChangeProblem(problem);
          if (problem === undefined) {
            setSearchProblem(undefined);
            search.reset();
          }
        }}
      />
      <Problem message={searchProblem} />
      <Problem message={changeProblem} />
    </>
  );
}
