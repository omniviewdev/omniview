import { UsageMeter, type UsageReference } from '@omniviewdev/kit';

const mebibytes = (value: number) => `${String(value)} MiB`;
const bounds: readonly UsageReference[] = [
  { role: 'target', name: 'Request', value: 128 },
  { role: 'ceiling', name: 'Limit', value: 512 },
];
const request: readonly UsageReference[] = [{ role: 'target', name: 'Request', value: 128 }];

/** Against a ceiling and a target: the bar is scaled to the ceiling and both are marked. From 70% it is a warning, from 90% an error. */
export const Default = () => <UsageMeter label="Memory" value={214} format={mebibytes} references={bounds} />;

/** Beyond the ceiling: the bar is full, a hatched end stands past it, and the marks have not moved. */
export const OverCeiling = () => <UsageMeter label="Memory" value={640} format={mebibytes} references={bounds} />;

/** A target and no ceiling: an open track scaled to the target, and an arrow past it once the usage is over. */
export const TargetOnly = () => <UsageMeter label="Memory" value={180} format={mebibytes} references={request} />;

/** Nothing to read it against: a dashed track. */
export const NoReference = () => <UsageMeter label="Memory" value={72} format={mebibytes} />;

/** A value that may no longer be true is muted, with a clock and its age. */
export const Old = () => <UsageMeter label="Memory" value={214} format={mebibytes} references={bounds} age="2 min ago" />;

/** Still being read: the shape of a value. */
export const Reading = () => <UsageMeter label="Memory" format={mebibytes} />;

/** No value, and why: a dash, never a zero. */
export const Missing = () => <UsageMeter label="Memory" format={mebibytes} missing="No metrics server." />;
