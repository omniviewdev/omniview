import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Badge } from '../Badge';
import type { IconName } from '../Icon';
import { Link, useOpens, type LinkTarget } from '../Link/Link';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { ResourceGlyph } from '../ResourceGlyph';
import styles from './ResourceRef.module.css';

/**
 * How a reference is not a plain link. `stub`: the caller may not read the resource, so the reference says the kind of thing and nothing else. `removed`: the thing is gone. `unavailable`: no page of the window shows it. A reference with no state is a link when it has a target
 * the host can open, and text when it has none.
 */
export type ResourceRefState = 'stub' | 'removed' | 'unavailable';

export type ResourceRefProps = {
  /** What the thing is, in words ("Deployment"): drawn before the name, and all that a stub says of it. */
  readonly kind: string;
  /** The key of this resource's own visual in the window's store: the mark a person or a plugin gave it. It wins over `type`. */
  readonly visual?: string | undefined;
  /** The key of its type's visual in the window's store: the mark of the plugin's kind of thing, which a stub has to go by. */
  readonly type?: string | undefined;
  /** The glyph when neither key resolves. Default: `box`. */
  readonly fallback?: IconName | undefined;
} & DataAttributes &
  (
    | {
        /** `removed` and `unavailable` leave the name in sight and take the link away. */
        readonly state?: 'removed' | 'unavailable' | undefined;
        /** The name of the thing. It gives way in the middle when the room is short, and its end stays: the part that tells siblings apart. */
        readonly name: string;
        /**
         * Where the reference goes, in the host's words: a page of the plugin it is in, or a resource of any plugin. With it the reference is a link (it needs a `LinkProvider`); a resource that the host has no page for is drawn as `unavailable`, and a reference with no target
         * is text, so a thing with no page looks it.
         */
        readonly target?: LinkTarget | undefined;
        /** The name is an identifier or a path: the code face. */
        readonly mono?: boolean | undefined;
        /** How many trailing characters of the name stay whole when it is cut (`MiddleEllipsis`). */
        readonly tail?: number | undefined;
        /** What the mark of an `unavailable` reference says (for example, that no page shows it): its accessible name and tip. Without it no mark is drawn. */
        readonly unavailable?: string | undefined;
      }
    | {
        /** A stub has no name to draw and no page to go to. */
        readonly state: 'stub';
        readonly name?: undefined;
        readonly target?: undefined;
        readonly mono?: undefined;
        readonly tail?: undefined;
        readonly unavailable?: undefined;
      }
  );

/**
 * A reference to a resource, as one line of a list or a sentence: the mark of its plugin's kind of thing (the window's visual for it), its kind in words, and its name, in the link colour and as a link when the host has a page that shows it (`Link`, with its address and its
 * modifier clicks). A reference the host has no page for says so with a mark and is not a link, and a name that is gone is struck. A stub, which is what a window is told of a resource it may not read, draws the mark and the kind and nothing else: it has no name to draw and
 * no page to go to, whatever it is given. The glyph is the one the window's store holds for the key (`visual`, then `type`), else `fallback`. Props are closed: no `className`, no `style`; `data-*` passes through, to the reference.
 * It draws no word of its own besides the kind and the name it is given: the words of a mark are the caller's.
 * @category Chips & badges
 * @icon link
 */
export function ResourceRef(props: ResourceRefProps) {
  const {
    kind,
    visual,
    type,
    fallback = 'box',
    state,
    target,
    mono,
    tail,
    unavailable: says,
    ...rest
  } = props;
  // A stub has no name to draw and no page to go to, whatever a caller that the types do not reach gives it.
  const name = state === 'stub' ? undefined : props.name;
  const linkable = state === undefined ? target : undefined;
  const opens = useOpens(linkable);
  const shown: ResourceRefState | undefined =
    state === 'unavailable' || (linkable !== undefined && !opens) ? 'unavailable' : state;
  const face = (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="resource-ref"
      data-ov-state={shown}
      data-ov-linked={opens ? 'true' : undefined}
    >
      <ResourceGlyph visual={visual} type={type} fallback={fallback} size={16} label={kind} />
      <span className={styles.kind} data-ov-part="kind">
        {kind}
      </span>
      {name === undefined ? null : (
        <span
          className={styles.name}
          data-ov-part="name"
          data-ov-mono={mono === true ? 'true' : undefined}
        >
          <MiddleEllipsis tail={tail}>{name}</MiddleEllipsis>
        </span>
      )}
      {shown === 'unavailable' && says !== undefined ? (
        <Badge icon="ban" label={says} focusable={false} />
      ) : null}
    </span>
  );
  return opens && linkable !== undefined ? (
    <Link to={linkable} label={name === undefined ? kind : `${kind} ${name}`}>
      {face}
    </Link>
  ) : (
    face
  );
}
