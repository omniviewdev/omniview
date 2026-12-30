import { Chip } from '@omniviewdev/kit';
import { saidOf } from '../../../shell/doubt';
import type { Environment } from '../../../shell/organization/types';
import { Plate } from '../../../shell/Plate';

/** The word of a connection's environment: production, and what may not hold or nobody can say, as everywhere in the window, and any other word quietly. */
export const EnvironmentMark = ({ environment }: { readonly environment: Environment }) =>
  environment.production === false && saidOf(environment) === undefined ? (
    <Chip size="small" data-home-part="mark">
      {environment.word}
    </Chip>
  ) : (
    <Plate environment={environment} />
  );
