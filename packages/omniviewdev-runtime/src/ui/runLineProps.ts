import type { ResourceReference } from '../resource/v2/domain';
import type { RunView } from './createObject';

/** What a page gives the line of a run. */
export type RunLineProps = {
  readonly run: RunView;
  /** Opens the page of the object that was made. Without it the line has no Open. */
  readonly onOpen?: ((reference: ResourceReference) => void) | undefined;
  /** Opens the form again. Give `after` to the next `createObject`: its question says that the first one can still exist. Without it the line has no Create again. */
  readonly onCreateAgain?: ((after: string) => void) | undefined;
};
