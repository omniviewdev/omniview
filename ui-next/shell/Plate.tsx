import type { Environment } from './organization/types';
import { tip } from '@omniviewdev/kit';
import styles from './Plate.module.css';

const DOUBT = 'It may not be this system any more';
const UNREAD = 'Whether it is production cannot be read now';

/** The word of a connection's environment, beside its name: in capitals on a plate where the environment is production, with an edge alone where nobody can say whether it is. Any other word is not drawn. */
export function Plate({ environment }: { readonly environment: Environment | undefined }) {
  if (environment === undefined || environment.production === false) {
    return null;
  }

  return (
    <span
      className={styles.plate}
      data-shell-part="plate"
      data-production={environment.production === true ? '' : undefined}
      {...(environment.doubt === undefined
        ? {}
        : tip(environment.doubt === 'unread' ? UNREAD : DOUBT))}
    >
      {environment.word}
    </span>
  );
}
