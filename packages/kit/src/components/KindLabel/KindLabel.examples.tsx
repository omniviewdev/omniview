import { KindLabel, Stack } from '@omniviewdev/kit';
import styles from './KindLabel.examples.module.css';

/** A glyph and one compact word: the kind of a thing. */
export const Plain = () => <KindLabel icon="folder">Dir</KindLabel>;

/** The word is short for a longer name, which is the tip: hover it. */
export const WithName = () => (
  <KindLabel icon="folder" name="Directory">
    Dir
  </KindLabel>
);

/** The kinds of a table of open files, one under the other: the glyphs share a left axis and the words start together. */
export const InColumn = () => (
  <Stack gap={4}>
    <KindLabel icon="scroll-text" name="Regular file">
      File
    </KindLabel>
    <KindLabel icon="folder" name="Directory">
      Dir
    </KindLabel>
    <KindLabel icon="split" name="Pipe">
      Pipe
    </KindLabel>
    <KindLabel icon="network" name="Socket">
      Sock
    </KindLabel>
  </Stack>
);

/** A box narrower than the word: the word gives way with an ellipsis and the glyph stays. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <KindLabel icon="layers" name="Shared memory segment">
      Shared memory segment
    </KindLabel>
  </div>
);
