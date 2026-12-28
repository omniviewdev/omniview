import type { ExtensionEdge, OutletTests } from '@omniviewdev/runtime/internal/extensions-v2';
import type { OfferLinkedV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import { line } from '../../../shell/core/notices/text';
import type {
  ExtensionHostPoint,
  ExtensionOffer,
  ExtensionPoint,
  PreparedEdge,
  PreparedSource,
} from './extensionContract';

// What a plugin's static extension manifest says, as plain lines (EX5b): the points it lets others add to and the offers it adds to other plugins' points. It is read from the manifest the host already decoded, so it is there without running anything of the plugin; the Extensions
// page and the Plugins page list it. A plugin's own words (a label, a condition) go through the host's text gate.

/** Where a point puts what is offered to it. The host's own closed set: the places a plugin's points may be at, and the points the host declares. */
export type PointPlacement = (ExtensionPoint | ExtensionHostPoint)['placement'];
export type PointKind = (ExtensionPoint | ExtensionHostPoint)['kind'];

/** The plugin in a qualified ID: `<plugin>/<point>` or `<plugin>/<offer>`. */
export const pluginOf = (qualified: string): string => qualified.slice(0, qualified.indexOf('/'));

type Condition = NonNullable<ExtensionEdge['when']>[number];

// The words of a test of what an outlet is at come with its rules, which a manifest that has one was decoded with.
const testOf = (test: Condition, rules: OutletTests | undefined): string => {
  if (test.linked !== undefined) {
    return `linked to ${test.linked}${test.of === undefined ? '' : ` of ${test.of}`}`;
  }

  if (test.field !== undefined) {
    return 'includes' in test
      ? `${test.field} includes ${test.includes}`
      : `${test.field} equals ${String(test.equals)}`;
  }

  return rules!.wordsOf(test);
};

/** What decides whether an offer applies, as a person reads it (`kind equals Thing and manager equals tools`); empty for an offer that applies wherever its point is placed. */
export const whenOf = (when: ExtensionEdge['when'], rules?: OutletTests): string =>
  line((when ?? []).map((test) => testOf(test, rules)).join(' and '), 256);

type ActionKind = NonNullable<
  Extract<PreparedEdge['offer'], { readonly kind: 'menu' | 'item' }>['action']
>['kind'];

/** What a menu item or an item of a bar does. Only local commands declare their own confirmation in the manifest. */
export type OfferAction =
  | { readonly kind: Exclude<ActionKind, 'command'> }
  | { readonly kind: 'command'; readonly confirm?: { readonly destructive: boolean } };

/** What an offer does when it is chosen. Nothing for what is not a menu item or an item of a bar, and for an item that does nothing. */
export function actionOf(offer: PreparedEdge['offer']): OfferAction | undefined {
  if (offer.kind !== 'menu' && offer.kind !== 'item') {
    return undefined;
  }

  const { action } = offer;
  if (action === undefined) {
    return undefined;
  }

  if (action.kind !== 'command' || action.confirm === undefined) {
    return { kind: action.kind };
  }

  return { kind: 'command', confirm: { destructive: action.confirm.destructive === true } };
}

/** A command, with the question the host asks first when the offer declares one: what a menu item or an item of a bar does when it carries the `command` action. */
export type CommandAction = Extract<
  NonNullable<Extract<ExtensionOffer, { readonly kind: 'menu' | 'item' }>['action']>,
  { readonly kind: 'command' }
>;

/** The command an offer carries, and nothing for any other offer. A menu item's action is always there and an item's may be missing, so the offer is asked and not its action. */
export function commandActionOf(offer: ExtensionOffer): CommandAction | undefined {
  return (offer.kind === 'menu' || offer.kind === 'item') && offer.action?.kind === 'command'
    ? offer.action
    : undefined;
}

/** Whether an offer is a menu item that opens what the menu's object is linked to. */
export const opensLinked = (offer: ExtensionOffer): boolean =>
  offer.kind === 'menu' && offer.action.kind === 'openLinked';

/** A view to open, and the point it is bound to: what a menu item or an item of a bar does when it carries the `openView` action. */
export type OpenViewAction = Extract<
  NonNullable<Extract<ExtensionOffer, { readonly kind: 'menu' | 'item' }>['action']>,
  { readonly kind: 'openView' }
>;

/** The view an offer opens, and nothing for any other offer: the same question as `commandActionOf`, asked of the other action that a menu item and an item of a bar share. */
export function openViewActionOf(offer: ExtensionOffer): OpenViewAction | undefined {
  return (offer.kind === 'menu' || offer.kind === 'item') && offer.action?.kind === 'openView'
    ? offer.action
    : undefined;
}

/** One point a plugin declares: a place other plugins may add to. */
export type DeclaredPoint = {
  /** `<plugin>/<point>`. */
  readonly point: string;
  readonly label: string;
  readonly placement: PointPlacement;
  readonly kind: PointKind;
  readonly protocol: string;
  /** The facts the point publishes to what is added to it. */
  readonly fields: readonly string[];
};

/** One thing a plugin adds to another plugin's point (one binding of an offer). */
export type ContributedOffer = {
  /** `<target>|<offer>`: the binding, which is also the key of the diagnostics' record of it. */
  readonly key: string;
  /** `<plugin>/<offer>`. */
  readonly offer: string;
  readonly label: string;
  readonly kind: PointKind;
  /** What a menu item or an item of a bar does when it is chosen. Absent for what has no action. */
  readonly action?: OfferAction;
  /** `<owner>/<point>`: the point it is added to. */
  readonly target: string;
  /** The facts it asks the point for. */
  readonly requests: readonly string[];
  /** The kinds of its own plugin that it reads through the links of the page's resource, when it reads any. */
  readonly linked?: readonly string[];
  /** What decides whether it applies: empty when it applies wherever the point is placed. */
  readonly when: string;
};

/** What an offer reads through links: a view or a section offer may. */
export const linkedOfferOf = (offer: ExtensionOffer): OfferLinkedV2 | undefined =>
  offer.kind === 'view' || offer.kind === 'section'
    ? (offer.linked as OfferLinkedV2 | undefined)
    : undefined;

export function declaredPoints(prepared: PreparedSource): readonly DeclaredPoint[] {
  return prepared.points.map(({ info, protocol }) => ({
    point: info.point,
    label: line(info.declaration.label, 256),
    placement: info.declaration.placement,
    kind: info.declaration.kind,
    protocol: info.declaration.protocol,
    fields: Object.keys(protocol.fields).sort(),
  }));
}

export function contributedOffers(prepared: PreparedSource): readonly ContributedOffer[] {
  return prepared.edges.map(({ name, offer, edge, when }) => {
    const action = actionOf(offer);
    return {
      key: `${edge.target}|${name}`,
      offer: name,
      label: line(offer.label, 256),
      kind: offer.kind,
      ...(action === undefined ? {} : { action }),
      target: edge.target,
      requests: [...offer.requests].sort(),
      ...(linkedOfferOf(offer)
        ? {
            linked: [...linkedOfferOf(offer)!.kinds]
              .sort()
              .map((kind) =>
                line(
                  linkedOfferOf(offer)!.of === undefined
                    ? kind
                    : `${kind} of ${linkedOfferOf(offer)!.of!}`,
                  256,
                ),
              ),
          }
        : {}),
      when,
    };
  });
}
