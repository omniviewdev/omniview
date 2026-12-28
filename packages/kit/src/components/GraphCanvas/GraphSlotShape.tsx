import { memo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { GraphSceneSlot } from './engine';
import styles from './GraphShapes.module.css';

export type GraphSlotShapeProps = { readonly slot: GraphSceneSlot } & DataAttributes;

function Slot({ slot, ...rest }: GraphSlotShapeProps) {
  return (
    <g
      {...dataAttributes(rest)}
      data-ov-slot={slot.id}
      transform={`translate(${String(slot.x)} ${String(slot.y)})`}
    >
      <rect
        className={styles.slotBg}
        x={-slot.width / 2}
        y={-12}
        width={slot.width}
        height={24}
        rx={12}
      />
      <text className={styles.slotText} x={0} y={0.5}>
        {slot.label}
      </text>
    </g>
  );
}

/**
 * The pill that says a node has no connections on one side ("No dependants"): a dashed outline with the caller's words, drawn in the units of an svg scene. It is placed by the scene (`GraphSceneSlot`). Props are closed:
 * no `className`, no `style`; `data-*` passes through.
 */
export const GraphSlotShape = memo(Slot);
