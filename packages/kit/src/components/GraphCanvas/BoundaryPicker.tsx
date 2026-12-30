import { useMemo } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Checkbox } from '../Checkbox';
import { Icon } from '../Icon';
import { Popover } from '../Popover';
import { Text } from '../Text';
import { tip } from '../TooltipHost';
import styles from './BoundaryPicker.module.css';
import type { FrameDecoration } from './frameDecoration';
import { WORDS } from './words';

const LIMIT = 3;

type Choices = Pick<FrameDecoration, 'choices' | 'runs'> & {
  readonly onChange: (visible: ReadonlySet<string>) => void;
};

// Count the outlines actually drawn, not requested ids: a fold can hide every member of a choice.
// The open panel always reads the current projection, never a snapshot saved on the first click.
function BoundaryChoices({ choices, runs, onChange }: Choices) {
  const shown = useMemo(() => {
    const parts = new Map<string, number>();
    for (const run of runs) {
      if (run.part === 1) {
        parts.set(run.id, run.parts);
      }
    }

    return parts;
  }, [runs]);
  const full = shown.size === LIMIT;
  return (
    <div className={styles.choices}>
      {full && choices.length > LIMIT ? (
        <Text variant="caption" tone="muted">
          {WORDS.boundaryLimit}
        </Text>
      ) : null}
      {choices.map(({ id, label }) => {
        const parts = shown.get(id);
        return (
          <Checkbox
            key={id}
            label={WORDS.boundaryTag(label, parts ?? 1)}
            checked={parts !== undefined}
            disabledReason={full && parts === undefined ? WORDS.boundaryLimit : undefined}
            onCheckedChange={(checked) => {
              const next = new Set(shown.keys());
              if (checked) {
                next.add(id);
              } else {
                next.delete(id);
              }

              onChange(next);
            }}
          />
        );
      })}
    </div>
  );
}

/** A multi-choice panel stays open while one outline is hidden and another is shown. */
export function BoundaryPicker({
  compact,
  choices,
  runs,
  onChange,
}: Choices & { readonly compact: boolean }) {
  return (
    <Popover
      {...dataAttributes(tip(compact ? WORDS.boundaries : undefined))}
      label={WORDS.boundaries}
      face={
        compact ? (
          <Icon name="layers" />
        ) : (
          <>
            {WORDS.boundaries}
            <Icon name="chevron-down" size={12} />
          </>
        )
      }
      iconOnly={compact}
      align="end"
      width="narrow"
    >
      <BoundaryChoices choices={choices} runs={runs} onChange={onChange} />
    </Popover>
  );
}
