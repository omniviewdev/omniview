import { StatusSummary, type StatusSummaryItem } from '@omniviewdev/kit';
import type { GraphStatementBudget, GraphStatementCost } from '@omniviewdev/runtime/models';
import type { ComponentProps } from 'react';
import { grouped, STATEMENT } from '../words';
import styles from './Page.module.css';
import { Results } from './Results';

const DIMENSIONS = ['rounds', 'operations', 'anchors', 'rows'] as const;

/** A zero ceiling is a real limit. An unbounded caller has no denominator. */
function marksOf(
  cost: GraphStatementCost,
  budget: GraphStatementBudget | undefined,
): readonly StatusSummaryItem[] {
  return DIMENSIONS.map((key) => {
    const limit = budget === undefined || budget.unbounded ? undefined : budget[key];
    const used = grouped(cost[key]);
    return {
      value: limit === undefined ? used : `${used}/${grouped(limit)}`,
      label: STATEMENT.cost[key],
      tone: limit !== undefined && cost[key] > limit ? 'warning' : undefined,
    };
  });
}

type Props = ComponentProps<typeof Results> & {
  readonly cost: GraphStatementCost | undefined;
  readonly budget: GraphStatementBudget | undefined;
};

/** The same grid as a run, with the four bounds beside the plan that produced them. */
export default function Plan({ cost, budget, ...table }: Props) {
  return (
    <>
      {cost === undefined ? null : (
        <div className={styles.answerMarks}>
          <StatusSummary label={STATEMENT.cost.label} items={marksOf(cost, budget)} />
        </div>
      )}
      <Results {...table} />
    </>
  );
}
