import { Text } from '@omniviewdev/kit';
import type { Environment } from './organization/types';
import { doubtTip, saidOf } from './doubt';
import styles from './Plate.module.css';

/** A plugin that keeps the word may not say what it means: the word alone says it then. */
const isProduction = ({ word, production }: Environment): boolean =>
  production ?? /^prod(uction)?$/i.test(word.trim());

type PlateProps = { readonly environment: Environment | undefined };

type OfSome = {
  /** Of how many it is said, where that is not all of them ("2 of 3"). */
  readonly of?: string | undefined;
};

/** The word of a connection's environment, beside its name: in capitals on a plate where the environment is production, with an edge alone where nobody says that it is and its word is another. A word that is certainly harmless is not drawn. */
export function Plate({ environment, of }: PlateProps & OfSome) {
  const said = saidOf(environment);
  if (environment === undefined || said === undefined) {
    return null;
  }

  const word = of === undefined ? said.word : `${said.word} ${of}`;
  return (
    <span
      className={styles.plate}
      data-shell-part="plate"
      data-production={isProduction(environment) ? '' : undefined}
      data-ov-clip=""
      {...doubtTip({ ...said, word })}
    >
      {word}
    </span>
  );
}

/** The plate in a question, with why its word may not hold in words: nobody has to point at it. */
export function PlateInWords({ environment }: PlateProps) {
  const doubt = saidOf(environment)?.doubt;
  return doubt === undefined ? (
    <Plate environment={environment} />
  ) : (
    <span className={styles.words}>
      <Plate environment={environment} />{' '}
      <Text variant="caption" tone="muted">
        {doubt}
      </Text>
    </span>
  );
}
