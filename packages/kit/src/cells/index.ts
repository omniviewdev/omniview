// `@omniviewdev/kit/cells`: the cells of a table on a shared axis. An entry of its own, so that a window loads them when a page asks for
// them and never before. They draw with the same parts as the root entry, which a build shares between the two. A plugin imports from
// here by this name (`host/kit-cells@0`).
import '../styles/layers.css';
export { AxisHead, type AxisHeadProps } from '../components/AxisCursor/AxisHead';
export { useAxisCursor, type AxisCursor } from '../components/AxisCursor/useAxisCursor';
export { DayStrip, type DayItem, type DayStripProps } from '../components/DayStrip/DayStrip';
export { LaneCell, SpanCell, type LaneCellProps, type LaneSpan, type SpanCellProps } from '../components/LaneCell/LaneCell';
export { OutcomeStrip, type OutcomeStripProps } from '../components/OutcomeStrip/OutcomeStrip';
export type { OutcomeItem } from '../components/OutcomeStrip/paths';
export { count, groupBy, max, min, sum, worst, type Aggregate, type Aggregated, type Group } from '../shared/groupBy';
