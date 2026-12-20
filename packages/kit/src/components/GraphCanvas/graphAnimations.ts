import { EASINGS } from '../../generated/tokenNames';
import cards from './FlowCard.module.css';
import styles from './GraphSceneView.module.css';
import shapes from './GraphShapes.module.css';
import type { MotionEffect, MotionPlan } from './motion';

// To the kit's compiler (`noUncheckedIndexedAccess`) a CSS Module class may be missing; to the lint project it never is. These are defined in the stylesheets named above.
const classes = styles as Record<'outgoing' | 'wash' | 'pulse', string>;
const bodyClass = (shapes as Record<'body', string>).body;
export type Art = ReadonlyMap<string, Element>;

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

  for (let card = svg.nextElementSibling; card !== null; card = card.nextElementSibling) {
    const id = card.getAttribute('data-ov-id');
    if (id !== null) {
      byId.set(`node:${id}`, card);
    }
  }

  return byId;
}

// A snapshot keeps the actual drawing, but never text, tips, identities, pictures,
// external references, accessibility names or progress targets. Only the root card
// has world coordinates in its style. No descendant's inline style is copied.
const SHAPE = /^(?:span|svg|g|rect|circle|ellipse|path|line|polygon|polyline)$/u;
const PAINT = /^(?:class|viewBox|width|height|x|y|cx|cy|r|rx|ry|points|d|transform|opacity|fill|fill-rule|stroke|stroke-width|stroke-linecap|stroke-linejoin|stroke-dasharray|stroke-dashoffset|pathLength|data-ov-(?:form|hue|state|status|activity|role|block|mark|tone|fill|stroke|centre|dimmed|muted|strength|spine|nested|has-dock))$/u;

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
    if (SHAPE.test(child.localName) && !child.hasAttribute('mask') && !child.hasAttribute('data-ov-outgoing') && !child.hasAttribute('data-ov-pulse')) {
      copy.append(copyPaint(child, false));
    }
  }

  return copy;
}

/** Called before React changes a route, swaps a glyph or removes a card. Keep the
 * first image of a pending change, never an intermediate update to the same ID. */
export function captureArt(world: HTMLElement, plan: MotionPlan, prior?: Art): Art {
  const art = new Map<string, Element>();
  let mounted: Art | undefined;
  for (const effect of plan.effects) {
    if (effect.kind !== 'exit' && effect.kind !== 'join' && effect.kind !== 'ghost' && effect.kind !== 'status' && effect.kind !== 'fade-out') {
      continue;
    }

    const id = key(effect);
    if (art.has(id)) {
      continue;
    }

    const original = prior?.get(id);
    if (original !== undefined) {
      art.set(id, original);
      continue;
    }

    mounted ??= targets(world);
    const source = mounted.get(id);
    if (source !== undefined) {
      art.set(id, copyPaint(source, true));
    }
  }

  return art;
}

/** Keep live semantics current, but don't flash a transient entrance while a batch
 * plays. A later projection can drop it without ever painting or animating it. */
export function stageEntrances(world: HTMLElement, plan: MotionPlan, art: Art): Element[] {
  let mounted: Art | undefined;
  const staged: Element[] = [];
  function hide(target: Element | undefined) {
    if (target !== undefined) {
      target.setAttribute('data-ov-pending', '');
      staged.push(target);
    }
  }

  for (const effect of plan.effects) {
    if (effect.kind === 'enter' || effect.kind === 'draw' || effect.kind === 'leave' || (effect.kind === 'fade-in' && !art.has(key(effect)))) {
      mounted ??= targets(world);
      hide(mounted.get(key(effect)));
      hide(mounted.get(`${effect.target}-label:${effect.id}`));
    }
  }

  return staged;
}

function pose(x: number, y: number, sx: number, sy: number): string {
  return `translate(${String(x)}px, ${String(y)}px) scale(${String(sx)}, ${String(sy)})`;
}

const STATUS_PARTS = `[data-ov-part="status"], [data-ov-part="status-rollup"], [data-ov-part="status-failures"], .${cards.count}, .${cards.sample}`;

/** A run owns only the effects and inert paint it attached. It never cancels the
 * camera, a progress glyph or another canvas's animations. */
export class GraphAnimations {
  private readonly animations = new Map<Animation, Element>();
  private readonly overlays: Element[] = [];
  private readonly washes: Element[] = [];
  private readonly reveals: Element[] = [];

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

    for (const card of this.washes) {
      card.classList.remove(classes.wash);
    }

    for (const overlay of this.overlays) {
      overlay.remove();
    }

    this.animations.clear();
    this.reveals.length = 0;
    this.washes.length = 0;
    this.overlays.length = 0;
  }

  private animate(target: Element, frames: Keyframe[], { delay, duration }: MotionEffect, fill: FillMode = 'backwards', composite: CompositeOperation = 'replace'): Animation {
    const animation = target.animate(frames, { delay, duration, fill, composite, easing: EASINGS.standard });
    this.animations.set(animation, target);
    return animation;
  }

  private fadeIn(target: Element, effect: MotionEffect) {
    this.animate(target, [{ opacity: 0 }, { offset: 1 }], effect);
  }

  private travel(target: Element, effect: MotionEffect, outgoing: boolean) {
    const { kind, dx, dy, scaleX, scaleY, fromX, fromY } = effect;
    const displaced = pose(dx, dy, scaleX, scaleY);
    const start = kind === 'ghost' ? pose(fromX, fromY, 1, 1) : outgoing ? 'none' : displaced;
    const end = outgoing ? displaced : 'none';
    const frames: Keyframe[] = kind === 'ghost'
      ? [{ opacity: 0 }, { opacity: 0.7, offset: 0.15 }, { opacity: 0.7, offset: 0.8 }, { opacity: 0 }]
      : kind === 'move' ? [{}, {}] : outgoing ? [{}, { opacity: 0 }] : [{ opacity: 0 }, {}];
    const fill = outgoing ? 'both' : 'backwards';
    if (target.hasAttribute('transform')) {
      // An SVG dot's own translate positions it in the world. Add the local motion
      // without replacing that translate, or adding opacity to its resting ink.
      this.animate(target, [{ transform: start }, { transform: end }], effect, fill, 'add');
      if (kind === 'move') {
        return;
      }
    } else {
      frames.at(0)!.transform = start;
      frames.at(-1)!.transform = end;
    }

    this.animate(target, frames, effect, fill);
  }

  private draw(target: Element, effect: MotionEffect) {
    const line = target.querySelector('[data-ov-part="line"]')!;
    this.reveals.push(line);
    line.setAttribute('pathLength', '1');
    const reveal = this.animate(line, [{ strokeDashoffset: '1' }, { strokeDashoffset: '0' }], effect);
    reveal.onfinish = () => {
      line.removeAttribute('pathLength');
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
    const ring = target instanceof SVGElement
      ? target.getElementsByClassName(bodyClass).item(0)!.cloneNode(false) as Element
      : target.ownerDocument.createElement('span');
    ring.setAttribute('class', classes.pulse);
    ring.setAttribute('data-ov-pulse', '');
    this.overlay(target, ring);
    this.animate(ring, [{ opacity: 0 }, { opacity: 1, offset: 0.35 }, { opacity: 0 }], effect);
  }

  private outgoing(world: HTMLElement, source: Element, live: Element | undefined, effect: MotionEffect) {
    // A placement transfer uses a separate travelling copy and a fading original.
    const copy = source.parentNode === null ? source : source.cloneNode(true) as Element;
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
