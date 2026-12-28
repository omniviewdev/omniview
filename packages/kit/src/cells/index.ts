// `@omniviewdev/kit/cells`: the cells of a table on a shared axis. An entry of its own, so that a window loads them when a page asks for
// them and never before. They draw with the same parts as the root entry, which a build shares between the two. A plugin imports from
// here by this name (`host/kit-cells@0`).
import '../styles/layers.css';
export * from '../components/AxisHead';
export * from '../components/DayStrip';
export * from '../components/LaneCell';
export * from '../components/OutcomeStrip';
export {
  count,
  groupBy,
  max,
  min,
  sum,
  worst,
  type Aggregate,
  type Aggregated,
  type Group,
} from '../shared/groupBy';
