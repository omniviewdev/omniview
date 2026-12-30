import { Button } from '@omniviewdev/kit';
import { useLongStart } from '../pages/longStart';

/** The button of a connection whose start takes long. */
export function Cancel({
  name,
  onCancel,
}: {
  readonly name: string;
  readonly onCancel: () => void;
}) {
  return useLongStart(true) ? (
    <Button size="row" description={name} onClick={onCancel}>
      Cancel
    </Button>
  ) : null;
}
