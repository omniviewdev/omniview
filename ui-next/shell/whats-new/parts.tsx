import {
  BarList,
  Button,
  Chip,
  Icon,
  isIconName,
  KeyHint,
  Picture,
  SectionCard,
  Sheet,
  StackBar,
  Text,
  ValueChange,
  type IconName,
} from '@omniviewdev/kit';
import { Fragment, type ReactNode } from 'react';
import type { Change, Maintenance, Media, Release } from './core/types';
import { countsOf, inOrder } from './core/view';
import { amount, KIND, PLATFORM, platformHere, TONE } from './words';
import styles from './whatsNew.module.css';

// What a change is drawn with, wherever it is told: the page, and the dialog before an update.

/** Where the host answers for a picture of a release, by its bytes. One it does not have is drawn as its description. */
// A name that is no hash names no picture: it would be an address of its own.
export const pictureOf = ({ sha256 }: Media): string =>
  /^[0-9a-f]{64}$/u.test(sha256) ? `/release-media/${sha256}.webp` : '';

/** The icon of an area. A document from elsewhere can name one that this build does not have. */
export const iconOf = (name: string | undefined): IconName =>
  name !== undefined && isIconName(name) ? name : 'puzzle';

export type Opener = (name: string) => (() => void) | undefined;

function Inline({ text }: { readonly text: string }) {
  return text.split(/(\*\*[^*]+\*\*|`[^`]+`)/u).map((part, index) => {
    const key = `${index}:${part}`;
    return index % 2 === 0 ? (
      <Fragment key={key}>{part}</Fragment>
    ) : part.startsWith('**') ? (
      <strong key={key}>{part.slice(2, -2)}</strong>
    ) : (
      <code key={key}>{part.slice(1, -1)}</code>
    );
  });
}

/** The words of a change: paragraphs, with names in bold and code. Nothing else of Markdown is read. */
export function Prose({ text }: { readonly text: string }) {
  return text === '' ? null : (
    <div className={styles.prose}>
      {text.split(/\n\s*\n/u).map((paragraph, index) => (
        <p key={`${index}:${paragraph}`}>
          <Inline text={paragraph} />
        </p>
      ))}
    </div>
  );
}

/** The changes by kind. The key wraps: on one line, seven kinds need more room than the update dialog has, and their words were cut away. */
export function KindBar({
  changes,
  pending,
  selected,
  onSelect,
}: {
  readonly changes: readonly Change[];
  readonly pending?: boolean;
  readonly selected?: string | null;
  readonly onSelect?: (kind: string) => void;
}) {
  return (
    <StackBar
      label="Changes"
      legend="row"
      pending={pending}
      parts={countsOf(changes).map(([kind, count]) => ({
        id: kind,
        label: kind === 'known' && count > 1 ? 'Known issues' : KIND[kind],
        value: count,
        tone: TONE[kind],
      }))}
      selected={selected}
      onSelect={onSelect}
    />
  );
}

export function Metric({ metric }: { readonly metric: NonNullable<Change['metric']> }) {
  const { label, before, after, unit } = metric;
  return (
    <div className={styles.metric}>
      <Text variant="caption" tone="muted">
        {label}
      </Text>
      <BarList
        label={label}
        rows={[
          { label: 'Before', value: before, valueText: amount(before, unit), tone: 'neutral' },
          { label: 'Now', value: after, valueText: amount(after, unit), tone: 'blue' },
        ]}
      />
    </div>
  );
}

export function Keys({ keys }: { readonly keys: Change['keys'] }) {
  return keys === undefined ? null : (
    <KeyHint variant="caps" keys={platformHere() === 'macos' ? keys.mac : keys.other} />
  );
}

export function OpenButton({
  change,
  opener,
  size,
}: {
  readonly change: Change;
  readonly opener: Opener | undefined;
  readonly size?: 'row';
}) {
  const open = change.open === undefined ? undefined : opener?.(change.open);
  return open === undefined ? null : (
    <Button size={size} onClick={open} description={change.open}>
      Open
    </Button>
  );
}

const capital = (word: string): string => `${word.charAt(0).toUpperCase()}${word.slice(1)}`;

/** The heading a list of changes stands under. */
type Level = 3 | 4;

function Row({
  change,
  area,
  under,
  opener,
  onEnlarge,
}: {
  readonly under: Level;
  readonly change: Change;
  readonly area: string | undefined;
  readonly opener: Opener | undefined;
  readonly onEnlarge: ((change: Change) => void) | undefined;
}) {
  const {
    kind,
    title,
    text,
    severity,
    breaking,
    platforms,
    instead,
    action,
    when,
    metric,
    media,
    alt,
  } = change;
  const Name = under === 3 ? 'h4' : 'h5';
  return (
    <li className={styles.row} data-kind={kind}>
      <span className={styles.kind}>
        <i className={styles.dot} data-tone={TONE[kind]} />
        {KIND[kind]}
      </span>
      <div className={styles.what}>
        <Name className={styles.name}>
          {title}
          {area === undefined ? null : <span className={styles.area}>{` ${area}`}</span>}
          {severity === undefined ? null : <Chip size="small">{capital(severity)}</Chip>}
          {breaking === true ? (
            <Chip size="small" tone="warning">
              Breaking
            </Chip>
          ) : null}
          {platforms?.map((platform) => (
            <Chip key={platform} size="small">
              {PLATFORM[platform]}
            </Chip>
          ))}
        </Name>
        <Prose text={text} />
        {instead === undefined || instead === 'None' ? null : (
          <p className={styles.line}>
            <Icon name="arrow-right" size={12} />
            <span>
              <span className={styles.spoken}>Alternative: </span>
              <Inline text={instead} />
            </span>
          </p>
        )}
        {action === undefined ? null : (
          <p className={styles.line}>
            <Icon name="status-warning" />
            <span>
              {when === 'before' ? (
                <strong>Before you update: </strong>
              ) : (
                <span className={styles.spoken}>To do: </span>
              )}
              <Inline text={action} />
            </span>
          </p>
        )}
        {metric === undefined ? null : <Metric metric={metric} />}
      </div>
      <div className={styles.side}>
        {media === undefined ? null : (
          <div className={styles.small}>
            <Picture
              crop="wide"
              src={pictureOf(media)}
              alt={alt ?? ''}
              width={media.width}
              height={media.height}
              onOpen={
                onEnlarge === undefined
                  ? undefined
                  : () => {
                      onEnlarge(change);
                    }
              }
            />
          </div>
        )}
        <Keys keys={change.keys} />
        <OpenButton change={change} opener={opener} size="row" />
      </div>
    </li>
  );
}

export type ChangeTools = {
  readonly opener?: Opener | undefined;
  /** Shows the picture of a change larger. */
  readonly onEnlarge?: ((change: Change) => void) | undefined;
};

export function ChangeRows({
  changes,
  under = 3,
  areas,
  opener,
  onEnlarge,
}: ChangeTools & {
  readonly changes: readonly Change[];
  readonly under?: Level;
  /** Where the list is of several areas and no heading says which: their names. */
  readonly areas?: Release['areas'] | undefined;
}) {
  return (
    <ul className={styles.rows}>
      {inOrder(changes).map((change) => (
        <Row
          key={change.id}
          change={change}
          area={areas && (areas[change.area]?.label ?? change.area)}
          under={under}
          opener={opener}
          onEnlarge={onEnlarge}
        />
      ))}
    </ul>
  );
}

export function MaintenanceCard({
  upkeep: { changes, dependencies = [] },
  why,
  level = 3,
}: {
  readonly level?: Level;
  readonly upkeep: Maintenance;
  readonly why: readonly string[];
}) {
  // A number alone says nothing.
  return dependencies.length === 0 && why.length === 0 ? null : (
    <SectionCard title="Maintenance" level={level} count={changes === 0 ? undefined : changes} pad>
      <Prose text={why.join('\n\n')} />
      {dependencies.length === 0 ? null : (
        <ul className={styles.libraries}>
          {dependencies.map(({ name, from, to }) => (
            <li key={name}>
              <Text tone="muted">{name}</Text>
              <ValueChange from={from} to={to} />
            </li>
          ))}
        </ul>
      )}
    </SectionCard>
  );
}

/** The picture of a change in a sheet of its own. */
export function LargePicture({
  change,
  onClose,
}: {
  readonly change: Change | undefined;
  readonly onClose: () => void;
}) {
  return change?.media === undefined ? null : (
    <Sheet title={change.title} size="settings" onClose={onClose}>
      <div className={styles.large}>
        <div style={{ '--_ratio': change.media.width / change.media.height }}>
          <Picture
            src={pictureOf(change.media)}
            alt={change.alt ?? ''}
            width={change.media.width}
            height={change.media.height}
          />
        </div>
      </div>
    </Sheet>
  );
}

/** An update that nobody notices: that it is one, and what was maintained. */
export function NothingVisible({ children }: { readonly children: ReactNode }) {
  return (
    <div className={styles.stack}>
      <p className={styles.same}>
        <Icon name="status-success" />
        No visible changes
      </p>
      {children}
    </div>
  );
}
