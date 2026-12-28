import { useId, useLayoutEffect, useRef } from 'react';
import { FacetLabel, type FacetVisual } from '../FacetLabel';
import { useHoverCard } from '../HoverCard';
import { hasStatusGlyph } from '../Status/roles';
import type { ListFilterBarField, ListFilterBarRule } from './ListFilterBar';
import styles from './ListFilterBar.module.css';

type Selection = ReturnType<NonNullable<ListFilterBarField['readSelection']>>;

export type RefreshSelections = (onWithheld?: () => void) => void;

const EMPTY = 'Empty string';
const LITERAL = 'Literal text';
const COMPACT_ESCAPE = {
  '\\': '\\\\',
  '\n': '\\n',
  '\r': '\\r',
  '\f': '\\f',
  '\v': '\\v',
  '\u0085': '\\u0085',
  '\u2028': '\\u2028',
  '\u2029': '\\u2029',
} as const;
const CONDITION: Record<ListFilterBarRule['op'], string> = {
  anyOf: 'Is any of',
  present: 'Present',
  missing: 'Missing',
};

function describeToken(label: string): string {
  return label === '' ? `${EMPTY} (zero characters)` : `${LITERAL}: ${label}`;
}

function sameVisual(left: FacetVisual | undefined, right: FacetVisual | undefined): boolean {
  if (left === right) {
    return true;
  }

  if (left === undefined || right === undefined) {
    return false;
  }

  if ('icon' in left) {
    return (
      'icon' in right &&
      left.icon === right.icon &&
      left.tone === right.tone &&
      left.image === right.image &&
      left.brand === right.brand
    );
  }

  if (!('role' in right) || left.role !== right.role || left.queued !== right.queued) {
    return false;
  }

  const { refinement: before } = left;
  const { refinement: after } = right;
  return (
    before === after ||
    (before !== undefined &&
      before.owner === after?.owner &&
      before.id === after.id &&
      before.refines === after.refines &&
      before.defaults?.dark === after.defaults?.dark &&
      before.defaults?.light === after.defaults?.light)
  );
}

/** Compare only the rendered rules and operands, without serializing or consulting suggestions. */
function sameSelection(left: Selection | undefined, right: Selection | undefined): boolean {
  if (left === right) {
    return true;
  }

  if (left === undefined || right === undefined) {
    return false;
  }

  if ('withheld' in left) {
    return 'withheld' in right && left.withheld === right.withheld;
  }

  if ('withheld' in right) {
    return false;
  }

  const { rules } = left;
  const other = right.rules;
  if (rules === other) {
    return true;
  }

  if (rules.length !== other.length) {
    return false;
  }

  let index = 0;
  for (const rule of rules) {
    const previous = other.at(index++);
    if (previous?.op !== rule.op || previous.key !== rule.key) {
      return false;
    }

    if (rule.op === 'anyOf' && previous.op === 'anyOf' && rule.values !== previous.values) {
      if (rule.values.length !== previous.values.length) {
        return false;
      }

      let valueIndex = 0;
      for (const value of rule.values) {
        const before = previous.values.at(valueIndex++);
        if (before?.label !== value.label || !sameVisual(value.visual, before.visual)) {
          return false;
        }
      }
    }
  }

  return true;
}

function withheldObserver(selection: Selection | undefined): (() => void) | undefined {
  return selection !== undefined && 'withheld' in selection ? selection.onWithheld : undefined;
}

function useGuardedSelection(readSelection: ListFilterBarField['readSelection']) {
  'use no memo';
  const selection = readSelection?.();
  const onWithheld = withheldObserver(selection);
  useLayoutEffect(() => {
    onWithheld?.();
  }, [onWithheld]);
  return selection;
}

function describeSelection(selection: Selection): string {
  if ('withheld' in selection) {
    const { withheld } = selection;
    return `${withheld} ${withheld === 1 ? 'selection' : 'selections'} withheld`;
  }

  const { rules } = selection;
  const text = rules
    .map((rule) => {
      const key = rule.key === undefined ? '' : `Key ${describeToken(rule.key)}. `;
      if (rule.op !== 'anyOf') {
        return `${key}${CONDITION[rule.op]}`;
      }

      const { values } = rule;
      return `${key}${values.length} ${values.length === 1 ? 'value' : 'values'}: ${values.map(({ label }) => describeToken(label)).join(', ')}`;
    })
    .join('; ');
  return rules.length > 1 ? `${rules.length} conditions: ${text}` : text;
}

function Operand({
  label,
  visual,
  preview = false,
}: {
  readonly label: string;
  readonly visual?: FacetVisual | undefined;
  readonly preview?: boolean;
}) {
  const empty = label === '';
  const display = empty
    ? EMPTY
    : preview
      ? label
      : label.replace(
          /[\\\n\r\f\v\u0085\u2028\u2029]/g,
          (character) => COMPACT_ESCAPE[character as keyof typeof COMPACT_ESCAPE],
        );
  // Escaping can hide whitespace that made the original word a bare boolean.
  const displayVisual =
    display !== label && visual !== undefined && 'role' in visual && !hasStatusGlyph(label)
      ? undefined
      : visual;
  return (
    <>
      {preview ? (
        <span className={styles.spoken}>{empty ? 'Zero characters:' : `${LITERAL}:`} </span>
      ) : null}
      <bdi data-ov-empty={empty ? '' : undefined}>
        <FacetLabel visual={displayVisual}>{display}</FacetLabel>
      </bdi>
    </>
  );
}

/** The leading rule and a count of additional conditions (or values when there is only one rule). */
function CompactSelection({ selection }: { readonly selection: Selection }) {
  if ('withheld' in selection) {
    return (
      <span className={styles.summary}>
        <span className={styles.summaryPill}>
          <span className={styles.operandClip}>{`${selection.withheld} hidden`}</span>
        </span>
      </span>
    );
  }

  const [first] = selection.rules;
  if (first === undefined) {
    return null;
  }

  const value = first.op === 'anyOf' ? first.values[0] : undefined;
  const more =
    selection.rules.length > 1
      ? selection.rules.length - 1
      : first.op === 'anyOf'
        ? first.values.length - 1
        : 0;
  return (
    <span className={styles.summary}>
      <span className={styles.summaryPill}>
        {first.op === 'anyOf' ? (
          value === undefined ? null : (
            <span className={styles.operandClip}>
              <Operand label={value.label} visual={value.visual} />
            </span>
          )
        ) : (
          <>
            <span className={`${styles.operandClip} ${styles.presence}`}>
              {CONDITION[first.op]}
            </span>{' '}
            <span className={`${styles.operandClip} ${styles.conditionKey}`}>
              <Operand label={first.key} />
            </span>
          </>
        )}
      </span>
      {more > 0 ? (
        <>
          {' '}
          <span className={styles.more}>{`+${more}`}</span>
        </>
      ) : null}
    </span>
  );
}

export function FieldFace({
  field,
  selection,
}: {
  readonly field: ListFilterBarField;
  readonly selection: Selection | undefined;
}) {
  return (
    <span className={styles.fieldFace}>
      <span
        className={styles.fieldLabel}
        data-ov-clip={
          field.readSelection === undefined && field.description === undefined ? '' : undefined
        }
      >
        <FacetLabel visual={field.visual}>{field.label}</FacetLabel>
      </span>
      {selection === undefined ? null : (
        <>
          {' '}
          <CompactSelection selection={selection} />
        </>
      )}
    </span>
  );
}

function FieldPreview({
  field,
  panelId,
  triggerSelection,
  refreshSelections,
}: {
  readonly field: ListFilterBarField;
  readonly panelId: string | undefined;
  readonly triggerSelection: Selection | undefined;
  readonly refreshSelections: () => void;
}) {
  'use no memo';
  // The host renders this later. Only a fresh read can supply the card's content.
  const selection = useGuardedSelection(field.readSelection);
  const refreshed = useRef<Selection | undefined | null>(null);
  useLayoutEffect(() => {
    if (sameSelection(selection, triggerSelection)) {
      refreshed.current = null;
    } else if (refreshed.current === null || !sameSelection(selection, refreshed.current)) {
      // A distinct preview read can retire stale trigger content before paint. Don't retry the same mismatch.
      refreshed.current = selection;
      refreshSelections();
    }
  }, [selection, triggerSelection, refreshSelections]);
  return (
    <div className={styles.preview} data-ov-filter-preview={panelId} data-ov-selectable="">
      <strong>
        <FacetLabel visual={field.visual}>{field.label}</FacetLabel>
      </strong>
      {field.description === undefined ? null : (
        <p className={styles.previewNote}>{field.description}</p>
      )}
      {selection === undefined ? null : 'withheld' in selection ? (
        <p className={styles.previewNote}>{describeSelection(selection)}</p>
      ) : (
        <ul className={styles.previewRules} role="list" aria-label="Applied conditions">
          {selection.rules.map((rule, index) => (
            <li key={index}>
              <dl className={styles.previewRule}>
                {rule.key === undefined ? null : (
                  <>
                    <dt>Key</dt>
                    <dd>
                      <span className={styles.previewPill}>
                        <Operand label={rule.key} preview />
                      </span>
                    </dd>
                  </>
                )}
                <dt>Condition</dt>
                <dd>
                  <span className={styles.previewPill}>{CONDITION[rule.op]}</span>
                </dd>
                {rule.op !== 'anyOf' ? null : (
                  <>
                    <dt>{rule.values.length === 1 ? 'Value' : 'Values'}</dt>
                    <dd>
                      <ul className={styles.previewValues} role="list" aria-label="Values">
                        {rule.values.map(({ label, visual }, valueIndex) => (
                          <li key={valueIndex} className={styles.previewPill}>
                            <Operand label={label} visual={visual} preview />
                          </li>
                        ))}
                      </ul>
                    </dd>
                  </>
                )}
              </dl>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function useFieldSummary(
  field: ListFilterBarField,
  preview: boolean,
  refreshSelections: RefreshSelections,
  panelId?: string,
) {
  'use no memo';
  const id = useId();
  const { readSelection } = field;
  const selection = useGuardedSelection(readSelection);
  const onWithheld = withheldObserver(selection);
  const summary = selection === undefined ? undefined : describeSelection(selection);
  const description =
    field.description === undefined
      ? summary
      : summary === undefined
        ? field.description
        : `${field.description} ${summary}`;
  return {
    selection,
    description,
    descriptionId: description === undefined ? undefined : id,
    // Read at entry, not after the hover delay, so the face and its description track local policy.
    recheck:
      readSelection === undefined
        ? undefined
        : () => {
            const latest = readSelection();
            const observed = withheldObserver(latest);
            if (!sameSelection(selection, latest) || observed !== onWithheld) {
              refreshSelections(observed);
            }
          },
    card: useHoverCard(
      preview && (field.readSelection !== undefined || field.description !== undefined)
        ? {
            label: `${field.label} details`,
            content: (
              <FieldPreview
                field={field}
                panelId={panelId}
                triggerSelection={selection}
                refreshSelections={refreshSelections}
              />
            ),
          }
        : undefined,
    ),
  };
}
