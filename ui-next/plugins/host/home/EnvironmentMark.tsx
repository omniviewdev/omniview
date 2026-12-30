import { Chip } from '@omniviewdev/kit';
import { doubtTip } from '../../../shell/doubt';
import type { Environment } from '../../../shell/organization/types';
import { Plate } from '../../../shell/Plate';

/** The word of a connection's environment: production, and what nobody can say, as everywhere in the window, and any other word quietly. */
export const EnvironmentMark = ({ environment }: { readonly environment: Environment }) =>
  environment.production === false ? (
    <Chip
      size="small"
      tone={environment.doubt === undefined ? undefined : 'muted'}
      data-home-part="mark"
      {...doubtTip(environment)}
    >
      {environment.word}
    </Chip>
  ) : (
    <Plate environment={environment} />
  );
