import { Chip, Picture } from '@omniviewdev/kit';
import styles from './Picture.examples.module.css';

const drawn = (width: number, height: number, hue: string) =>
  `data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}"><rect width="100%" height="100%" fill="hsl(${hue} 25% 18%)"/><rect x="6%" y="10%" width="40%" height="8%" rx="4" fill="hsl(${hue} 70% 70%)"/><rect x="6%" y="28%" width="88%" height="60%" rx="6" fill="hsl(${hue} 30% 28%)"/></svg>`)}`;

/** The whole picture in its own proportions, as wide as its box. */
export const Default = () => (
  <div className={styles.frame}>
    <Picture
      src={drawn(1500, 940, '220')}
      alt="A page with a heading and a table"
      width={1500}
      height={940}
    />
  </div>
);

/** Pictures of three proportions in one row: each box is 16 by 10 and shows its picture from the top left. */
export const Cropped = () => (
  <div className={styles.row}>
    <Picture
      crop="wide"
      src={drawn(1500, 940, '220')}
      alt="A page in blue"
      width={1500}
      height={940}
    />
    <Picture
      crop="wide"
      src={drawn(900, 1200, '160')}
      alt="A tall page in green"
      width={900}
      height={1200}
    />
    <Picture
      crop="wide"
      src={drawn(1600, 500, '20')}
      alt="A wide page in orange"
      width={1600}
      height={500}
    />
  </div>
);

/** A picture that opens larger, with a mark on it. */
export const WithMark = () => (
  <div className={styles.frame}>
    <Picture
      src={drawn(1500, 940, '260')}
      alt="A page with a heading and a table"
      width={1500}
      height={940}
      onOpen={() => undefined}
    >
      <span className={styles.marker}>
        <Chip>New</Chip>
      </span>
    </Picture>
  </div>
);

/** A picture that cannot be loaded keeps its box and says what it would have shown. */
export const Missing = () => (
  <div className={styles.frame}>
    <Picture
      src="https://elsewhere.example/page.png"
      alt="A page with a heading and a table"
      width={1500}
      height={940}
    />
  </div>
);
