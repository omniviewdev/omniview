import { EASINGS } from '../../generated/tokenNames';
import cards from './FlowCard.module.css';
import styles from './GraphSceneView.module.css';
import shapes from './GraphShapes.module.css';
import type { MotionEffect, MotionPlan } from './motion';

// To the kit's compiler (`noUncheckedIndexedAccess`) a CSS Module class may be missing; to the lint project it never is. These are defined in the stylesheets named above.
const classes = styles as Record<'outgoing' | 'wash' | 'pulse', string>;
const bodyClass = (shapes as Record<'body', string>).body;
export type Art = ReadonlyMap<string, Element>;

/** The items a card has beside it in the scene: its `+N` connections and its `+M` more docked. They have no id of their own, and go where their card goes. */
const PILLS = ['expand', 'dock-more'] as const;

function key({ target, id }: MotionEffect): string {
  return `${target}:${id}`;
}

/** Index each mounted layer once, not the descendants of every card. IDs are opaque,
 * never CSS selectors. The list and other canvases are outside this camera. */
function targets(world: HTMLElement): Art {
  const byId = new Map<string, Element>();
  const svg = world.firstElementChild!;
  for (const layer of svg.children) {
    const name = layer.getAttribute('data-ov-layer');
    if (name === null) {
      // A frame is drawn straight into the scene, under the cards and over the routes.
      const frame = layer.getAttribute('data-ov-group-id');
      if (frame !== null) {
        byId.set(`group:${frame}`, layer);
      }

      continue;
    }

    const attribute = name === 'node-label' ? 'data-ov-label-for' : 'data-ov-id';
    for (const child of layer.children) {
      const id = child.getAttribute(attribute);
      if (id !== null) {
        byId.set(`${name}:${id}`, child);
      }
    }
  }

  for (let item = svg.nextElementSibling; item !== null; item = item.nextElementSibling) {
    const id = item.getAttribute('data-ov-id');
    if (id !== null) {
      byId.set(`node:${id}`, item);
      continue;
    }

    for (const pill of PILLS) {
      const owner = item.getAttribute(`data-ov-${pill}`);
      if (owner !== null) {
        byId.set(`${pill}:${owner}`, item);
      }
    }
  }

  return byId;
}

// A snapshot keeps the actual drawing, but never text, tips, identities, pictures,
// external references, accessibility names or progress targets. Only the root card
// has world coordinates in its style. No descendant's inline style is copied. The size
// and the name of a glyph stay: its stylesheet sizes and inks it by them.
const SHAPE = /^(?:span|svg|g|rect|circle|ellipse|path|line|polygon|polyline)$/u;
const PAINT =
  /^(?:class|viewBox|width|height|x|y|cx|cy|r|rx|ry|points|d|transform|opacity|fill|fill-rule|stroke|stroke-width|stroke-linecap|stroke-linejoin|stroke-dasharray|stroke-dashoffset|pathLength|data-ov-(?:form|hue|state|status|status-glyph|activity|role|block|mark|tone|fill|stroke|centre|dimmed|muted|strength|quiet|spine|nested|has-dock|size|glyph))$/u;

/**
 * A line that can have a hover card is a `use` of the route that the pointer hits (`GraphEdgeShape`), and its copy cannot point into the live scene: the route is gone with the line. It is drawn as a path of its own, with the
 * route's geometry and the line's class, which is all the ink and the dashes of the line are.
 */
function copyLine(use: Element): Element | undefined {
  const route = use.ownerDocument.getElementById(use.getAttribute('href')?.slice(1) ?? '');
  if (route === null) {
    return undefined;
  }

  const line = copyPaint(route, false);
  line.setAttribute('class', use.getAttribute('class') ?? '');
  return line;
}

function copyPaint(source: Element, root: boolean): Element {
  const copy = source.cloneNode(false) as Element;
  for (let i = copy.attributes.length - 1; i >= 0; i -= 1) {
    const { name, value } = copy.attributes.item(i)!;
    if (root && name === 'style' && !(source instanceof SVGElement)) {
      continue;
    }

    if (!PAINT.test(name) || value.startsWith('url(') || (name === 'pathLength' && value === '1')) {
      copy.removeAttribute(name);
    }
  }

  for (const child of source.children) {
    if (child.localName === 'use') {
      const line = copyLine(child);
      if (line !== undefined) {
        copy.append(line);
      }
    } else if (
      SHAPE.test(child.localName) &&
      !child.hasAttribute('mask') &&
      !child.hasAttribute('data-ov-outgoing') &&
      !child.hasAttribute('data-ov-pulse')
    ) {
      copy.append(copyPaint(child, false));
    }
  }

  return copy;
}

/** Called before React changes a route, swaps a glyph or removes a card. Keep the
 * first image of a pending change, never an intermediate update to the same ID. A
 * card that leaves takes its pills with it. */
export function captureArt(world: HTMLElement, plan: MotionPlan, prior?: Art): Art {
  const art = new Map<string, Element>();
  let mounted: Art | undefined;
  function take(id: string) {
    if (art.has(id)) {
      return;
    }

    const original = prior?.get(id);
    if (original !== undefined) {
      art.set(id, original);
      return;
    }

    mounted ??= targets(world);
    const source = mounted.get(id);
    if (source !== undefined) {
      art.set(id, copyPaint(source, true));
    }
  }

  for (const effect of plan.effects) {
    const { kind } = effect;
    if (
      kind !== 'exit' &&
      kind !== 'join' &&
      kind !== 'ghost' &&
      kind !== 'status' &&
      kind !== 'fade-out'
    ) {
      continue;
    }

    take(key(effect));
    if (effect.target === 'node' && (kind === 'exit' || kind === 'join' || kind === 'fade-out')) {
      for (const pill of PILLS) {
        take(`${pill}:${effect.id}`);
      }
    }
  }

  return art;
}

function pose(x: number, y: number, sx: number, sy: number): string {
  return `translate(${String(x)}px, ${String(y)}px) scale(${String(sx)}, ${String(sy)})`;
}

const TRANSLATE = /^translate\(\s*(-?[\d.]+(?:e[+-]?\d+)?)[\s,]+(-?[\d.]+(?:e[+-]?\d+)?)\s*\)$/iu;

/** The placement of an element that its own `transform` attribute puts in the scene (a dot), as the start of a CSS transform. An animated `transform` replaces that attribute, and
 * `composite: 'add'` over it is not honoured by every engine, so the keyframes carry the placement themselves. Nothing for an element placed by its style. */
function placement(target: Element): string {
  const attribute = target.getAttribute('transform');
  const match = attribute === null ? null : TRANSLATE.exec(attribute.trim());
  if (match === null) {
    return '';
  }

  const [, x = '0', y = '0'] = match;
  return `translate(${x}px, ${y}px) `;
}

function placed(base: string, local: string): string {
  return local === 'none' ? (base === '' ? 'none' : base.trimEnd()) : `${base}${local}`;
}

const STATUS_PARTS = `[data-ov-part="status"], [data-ov-part="status-rollup"], [data-ov-part="status-failures"], .${cards.count}, .${cards.sample}`;

/** A run owns only the effects and inert paint it attached. It never cancels the
 * camera, a progress glyph or another canvas's animations. A run that is `hold`
 * milliseconds late holds the picture each effect starts from until its turn: an
 * animation fills backwards, and an old picture is an overlay. */
export class GraphAnimations {
  private readonly animations = new Map<Animation, Element>();
  private readonly overlays: Element[] = [];
  private readonly washes: Element[] = [];
  private readonly reveals: Element[] = [];
  private readonly hold: number;

  constructor(hold = 0) {
    this.hold = hold;
  }

  play(world: HTMLElement, plan: MotionPlan, art: Art): boolean {
    let mounted: Art | undefined;
    let playing = false;
    try {
      for (const effect of plan.effects) {
        const { kind } = effect;
        const id = key(effect);
        const old = art.get(id);
        if (kind === 'exit' || kind === 'join' || kind === 'ghost' || kind === 'fade-out') {
          if (old !== undefined) {
            this.outgoing(world, old, undefined, effect);
          }

          if (effect.target === 'node' && kind !== 'ghost') {
            for (const pill of PILLS) {
              const item = art.get(`${pill}:${effect.id}`);
              if (item !== undefined) {
                this.outgoing(world, item, undefined, effect);
              }
            }
          }

          continue;
        }

        mounted ??= targets(world);
        const live = mounted.get(id);
        if (live === undefined) {
          continue;
        }

        if (kind === 'status') {
          if (effect.target === 'edge') {
            this.fadeIn(live, effect);
          } else {
            for (const part of live.querySelectorAll(STATUS_PARTS)) {
              this.fadeIn(part, effect);
            }
          }

          if (old !== undefined) {
            this.outgoing(world, old, live, effect);
          }
        } else if (kind === 'pulse') {
          this.pulse(live, effect);
        } else {
          if (kind === 'draw') {
            this.draw(live, effect);
          } else if (kind === 'fade-in') {
            this.fadeIn(live, effect);
          } else {
            this.travel(live, effect, false);
          }

          const label = mounted.get(`${effect.target}-label:${effect.id}`);
          if (label !== undefined) {
            this.fadeIn(label, effect);
          }

          if (effect.target === 'node') {
            for (const pill of PILLS) {
              const item = mounted.get(`${pill}:${effect.id}`);
              if (item !== undefined) {
                this.follow(item, effect);
              }
            }
          }
        }
      }

      playing = this.animations.size > 0;
      return playing;
    } finally {
      if (!playing) {
        this.cancel();
      }
    }
  }

  releaseDetached(world: HTMLElement) {
    for (const [animation, target] of this.animations) {
      if (!world.contains(target)) {
        animation.onfinish = null;
        animation.cancel();
        this.animations.delete(animation);
      }
    }
  }

  cancel() {
    for (const animation of this.animations.keys()) {
      animation.onfinish = null;
      animation.cancel();
    }

    for (const line of this.reveals) {
      line.removeAttribute('pathLength');
    }

    for (const overlay of this.overlays) {
      overlay.remove();
    }

    for (const card of this.washes) {
      // A run that follows this one may already hold an old picture in the same card.
      if (card.querySelector(`:scope > .${classes.outgoing}`) === null) {
        card.classList.remove(classes.wash);
      }
    }

    this.animations.clear();
    this.reveals.length = 0;
    this.washes.length = 0;
    this.overlays.length = 0;
  }

  private animate(
    target: Element,
    frames: Keyframe[],
    { delay, duration }: MotionEffect,
    fill: FillMode = 'backwards',
    composite: CompositeOperation = 'replace',
  ): Animation {
    const animation = target.animate(frames, {
      delay: delay + this.hold,
      duration,
      fill,
      composite,
      easing: EASINGS.standard,
    });
    this.animations.set(animation, target);
    return animation;
  }

  private fadeIn(target: Element, effect: MotionEffect) {
    this.animate(target, [{ opacity: 0 }, { offset: 1 }], effect);
  }

  private travel(target: Element, effect: MotionEffect, outgoing: boolean) {
    const { kind, dx, dy, scaleX, scaleY, fromX, fromY } = effect;
    const base = placement(target);
    const displaced = pose(dx, dy, scaleX, scaleY);
    const start = kind === 'ghost' ? pose(fromX, fromY, 1, 1) : outgoing ? 'none' : displaced;
    const end = outgoing ? displaced : 'none';
    const frames: Keyframe[] =
      kind === 'ghost'
        ? [
            { opacity: 0 },
            { opacity: 0.7, offset: 0.15 },
            { opacity: 0.7, offset: 0.8 },
            { opacity: 0 },
          ]
        : kind === 'move'
          ? [{}, {}]
          : outgoing
            ? [{}, { opacity: 0 }]
            : [{ opacity: 0 }, {}];
    frames.at(0)!.transform = placed(base, start);
    frames.at(-1)!.transform = placed(base, end);
    this.animate(target, frames, effect, outgoing ? 'both' : 'backwards');
  }

  /** A pill goes where its card goes, by the same distance and at the same time; it does not take the card's change of size. */
  private follow(pill: Element, effect: MotionEffect) {
    const { kind, dx, dy } = effect;
    const frames: Keyframe[] = [kind === 'move' ? {} : { opacity: 0 }, {}];
    if (kind === 'move' || kind === 'leave') {
      frames.at(0)!.transform = pose(dx, dy, 1, 1);
      frames.at(-1)!.transform = 'none';
    }

    this.animate(pill, frames, effect);
  }

  private draw(target: Element, effect: MotionEffect) {
    const line = target.querySelector('[data-ov-part="line"]')!;
    // A line that can have a hover card is a `use` of its route (`GraphEdgeShape`): the dash is measured on the route, which takes the normalised length too.
    const route =
      line.localName === 'use'
        ? line.ownerDocument.getElementById(line.getAttribute('href')?.slice(1) ?? '')
        : null;
    const measured = route === null ? [line] : [line, route];
    this.reveals.push(...measured);
    for (const each of measured) {
      each.setAttribute('pathLength', '1');
    }

    const reveal = this.animate(
      line,
      [{ strokeDashoffset: '1' }, { strokeDashoffset: '0' }],
      effect,
    );
    reveal.onfinish = () => {
      for (const each of measured) {
        each.removeAttribute('pathLength');
      }
    };

    this.fadeIn(target, effect);
  }

  private overlay(parent: Element, art: Element) {
    art.setAttribute('aria-hidden', 'true');
    art.setAttribute('inert', '');
    this.overlays.push(art);
    parent.append(art);
  }

  private pulse(target: Element, effect: MotionEffect) {
    const ring =
      target instanceof SVGElement
        ? (target.getElementsByClassName(bodyClass).item(0)!.cloneNode(false) as Element)
        : target.ownerDocument.createElement('span');
    ring.setAttribute('class', classes.pulse);
    ring.setAttribute('data-ov-pulse', '');
    this.overlay(target, ring);
    this.animate(ring, [{ opacity: 0 }, { opacity: 1, offset: 0.35 }, { opacity: 0 }], effect);
  }

  private outgoing(
    world: HTMLElement,
    source: Element,
    live: Element | undefined,
    effect: MotionEffect,
  ) {
    // The art is a template: a placement transfer draws a travelling copy and a fading one from it, and a run that replaces this one draws its own.
    const copy = source.cloneNode(true) as Element;
    copy.classList.remove(classes.wash);
    copy.classList.add(classes.outgoing);
    copy.setAttribute('data-ov-outgoing', effect.kind);
    copy.setAttribute('data-ov-art', effect.target);
    let parent: Element = copy instanceof SVGElement ? world.firstElementChild! : world;
    if (effect.kind === 'status' && effect.target === 'node' && live !== undefined) {
      // Follow a simultaneous move without covering the new border pulse or
      // fading the whole node (which would also hide that pulse during a delay).
      parent = live;
      if (live instanceof SVGElement) {
        copy.removeAttribute('transform');
      } else {
        live.classList.add(classes.wash);
        this.washes.push(live);
      }
    }

    this.overlay(parent, copy);
    if (effect.kind === 'status' || effect.kind === 'fade-out') {
      this.animate(copy, [{ offset: 0 }, { opacity: 0 }], effect, 'both');
    } else {
      this.travel(copy, effect, true);
    }
  }
}
