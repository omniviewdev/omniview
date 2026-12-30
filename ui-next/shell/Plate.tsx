import type { Environment } from './organization/types';
import { doubtTip } from './doubt';
import styles from './Plate.module.css';

/** A plugin that keeps the word may not say what it means: the word alone says it then. */
const isProduction = ({ word, production }: Environment): boolean =>
  production ?? /^prod(uction)?$/i.test(word.trim());

/** The word of a connection's environment, beside its name: in capitals on a plate where the environment is production, with an edge alone where nobody says that it is and its word is another. Any other word is not drawn. */
export function Plate({ environment }: { readonly environment: Environment | undefined }) {
  if (environment === undefined || environment.production === false) {
    return null;
  }

  return (
    <span
      className={styles.plate}
      data-shell-part="plate"
      data-production={isProduction(environment) ? '' : undefined}
      data-ov-clip=""
      {...doubtTip(environment)}
    >
      {environment.word}
    </span>
  );
}
