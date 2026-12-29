import { Icon, Picture } from '@omniviewdev/kit';
import { useState } from 'react';
import type { Change } from './core/types';
import { iconOf, Keys, Metric, OpenButton, pictureOf, Prose, type ChangeTools } from './parts';
import styles from './whatsNew.module.css';

/** The room every highlight has: the proportions of a window's screenshot. A picture of another shape stands at the top of it. */
const FRAME = 1500 / 956;

function Shot({
  change,
  onEnlarge,
}: {
  readonly change: Change;
  readonly onEnlarge: ChangeTools['onEnlarge'];
}) {
  const { media, alt = '', callouts = [], metric } = change;
  const [pin, setPin] = useState<number | undefined>(undefined);
  if (media === undefined) {
    return (
      <div className={styles.big}>
        {metric === undefined ? <Keys keys={change.keys} /> : <Metric metric={metric} />}
      </div>
    );
  }

  const wide = Math.min(1, media.width / media.height / FRAME);
  const open = pin === undefined ? undefined : callouts[pin];
  return (
    <div className={styles.fit} style={{ '--_wide': wide }}>
      <Picture
        src={pictureOf(media)}
        alt={alt}
        width={media.width}
        height={media.height}
        onOpen={
          onEnlarge === undefined
            ? undefined
            : () => {
                onEnlarge(change);
              }
        }
      >
        {callouts.map(({ x, y, text }, index) => (
          <button
            key={text}
            type="button"
            className={styles.pin}
            style={{ '--_x': x, '--_y': y }}
            aria-expanded={index === pin}
            aria-label={text}
            onClick={() => {
              setPin(index === pin ? undefined : index);
            }}
          >
            {index + 1}
          </button>
        ))}
        {open === undefined ? null : (
          <span
            className={styles.tip}
            data-ov-area="floating"
            data-end={open.x > 55 ? '' : undefined}
            data-above={open.y > 60 ? '' : undefined}
            style={{ '--_x': open.x, '--_y': open.y }}
          >
            {open.text}
          </span>
        )}
      </Picture>
    </div>
  );
}

function Commands({
  change,
  opener,
}: {
  readonly change: Change;
  readonly opener: ChangeTools['opener'];
}) {
  return (
    <div className={styles.commands}>
      <Keys keys={change.keys} />
      <OpenButton change={change} opener={opener} />
    </div>
  );
}

/** One highlight: its picture beside its words. */
export function Solo({ change, opener, onEnlarge }: ChangeTools & { readonly change: Change }) {
  return (
    <section className={styles.solo} aria-label="Highlight">
      <Shot change={change} onEnlarge={onEnlarge} />
      <div>
        <h3 className={styles.title}>{change.title}</h3>
        <Prose text={change.text} />
        <Commands change={change} opener={opener} />
      </div>
    </section>
  );
}

/** What is shown first: one large picture with its words, and the others beside it. The words of all of them stand in one cell, so the longest makes the room and nothing under it moves. */
export function Highlights({
  changes,
  icons,
  opener,
  onEnlarge,
}: ChangeTools & {
  readonly changes: readonly Change[];
  /** The icon of an area, for a highlight without a picture. */
  readonly icons: (area: string) => string | undefined;
}) {
  const [picked, setPicked] = useState(0);
  const shown = changes[picked] ?? changes[0];
  if (shown === undefined) {
    return null;
  }

  if (changes.length === 1) {
    return <Solo change={shown} opener={opener} onEnlarge={onEnlarge} />;
  }

  return (
    <section
      className={styles.stage}
      aria-label="Highlights"
      // With a picture in none of them, the room is that of numbers and keys.
      data-plain={changes.every(({ media }) => media === undefined) ? '' : undefined}
    >
      <div className={styles.shot}>
        <Shot key={shown.id} change={shown} onEnlarge={onEnlarge} />
      </div>
      <div className={styles.captions}>
        {changes.map((change) => (
          <div
            key={change.id}
            className={styles.caption}
            inert={change !== shown}
            data-on={change === shown ? '' : undefined}
          >
            <div>
              <h3 className={styles.title}>{change.title}</h3>
              <Prose text={change.text} />
            </div>
            <Commands change={change} opener={opener} />
          </div>
        ))}
      </div>
      <div className={styles.reel}>
        <ul>
          {changes.map((change, index) => (
            <li key={change.id}>
              <button
                type="button"
                aria-pressed={change === shown}
                onClick={() => {
                  setPicked(index);
                }}
              >
                <span className={styles.thumb}>
                  {change.media === undefined ? (
                    <Icon name={iconOf(icons(change.area))} size={20} />
                  ) : (
                    <Picture
                      crop="wide"
                      src={pictureOf(change.media)}
                      alt=""
                      width={change.media.width}
                      height={change.media.height}
                    />
                  )}
                </span>
                <span className={styles.label}>{change.title}</span>
              </button>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
