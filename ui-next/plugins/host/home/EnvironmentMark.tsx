import { Chip } from '@omniviewdev/kit';
import { saidOf } from '../../../shell/doubt';
import type { Environment } from '../../../shell/organization/types';
import { Plate } from '../../../shell/Plate';

/** The word of a connection's environment: production, and what may not hold or nobody can say, as everywhere in the window and never less than whole, and any other word quietly. `isNarrow`: that one is its first letter, and its word when pointed at. */
export function EnvironmentMark({
  environment,
  isNarrow = false,
}: {
  readonly environment: Environment;
  readonly isNarrow?: boolean;
}) {
  const { word, whole } = environment;
  if (saidOf(environment) !== undefined) {
    return <Plate environment={environment} />;
  }

  return isNarrow ? (
    <span role="img" aria-label={whole ?? word}>
      <Chip size="small" data-home-part="mark" tip={whole ?? word}>
        {[...word.trim()][0]?.toUpperCase() ?? ''}
      </Chip>
    </span>
  ) : (
    <Chip size="small" data-home-part="mark" {...(whole === undefined ? {} : { tip: whole })}>
      {word}
    </Chip>
  );
}
