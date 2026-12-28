import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { SegmentedControl } from '../SegmentedControl';
import { WORDS } from './words';
import type { TimeZoneMode } from './zone';

export type ZoneToggleProps = {
  /** Which wall clock is in force. The caller owns it. */
  readonly zone: TimeZoneMode;
  /** Called with the clock the person chose. */
  readonly onZoneChange: (zone: TimeZoneMode) => void;
  /** The short name of the viewer's own zone at the time shown, as the caller words it: `CST`. The zone is always named, so it is required. */
  readonly localName: string;
  /** The name of the control for assistive technology. `Time zone` when left out. */
  readonly label?: string | undefined;
} & DataAttributes;

/**
 * The choice between the viewer's local time and UTC, as two joined buttons that each name their zone (`Local (CST)` and `UTC`), so the
 * zone is never hidden behind a menu. Built from the kit's `SegmentedControl`. Props are closed: no `className`, no `style`; `data-*`
 * passes through.
 */
export function ZoneToggle({
  zone,
  onZoneChange,
  localName,
  label = WORDS.timeZone,
  ...rest
}: ZoneToggleProps) {
  return (
    <SegmentedControl
      {...dataAttributes(rest)}
      label={label}
      value={zone}
      options={[
        { value: 'local', label: `${WORDS.local} (${localName})` },
        { value: 'utc', label: WORDS.utc },
      ]}
      onValueChange={onZoneChange}
    />
  );
}
