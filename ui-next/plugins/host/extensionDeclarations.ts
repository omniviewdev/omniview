import type { ExtensionEdge } from '@omniviewdev/runtime/internal/extensions-v1';
import { line } from '../../shell/core/notices/text';
import type { ExtensionPoint, PreparedEdge, PreparedSource } from './extensionContract';

// What a plugin's static extension manifest says, as plain lines (EX5b): the points it lets others add to and the offers it adds to other plugins' points. It is read from the manifest the host already decoded, so it is there without running anything of the plugin; the Extensions
// page and the Plugins page list it. A plugin's own words (a label, a condition) go through the host's text gate.

/** Where a point puts what is offered to it. The host's own closed set. */
export type PointPlacement = ExtensionPoint['placement'];
export type PointKind = ExtensionPoint['kind'];

/** The plugin in a qualified ID: `<plugin>/<point>` or `<plugin>/<offer>`. */
export const pluginOf = (qualified: string): string => qualified.slice(0, qualified.indexOf('/'));

/** What decides whether an offer applies, as a person reads it (`kind equals Thing and manager equals tools`); empty for an offer that applies wherever its point is placed. */
export const whenOf = (when: ExtensionEdge['when']): string =>
  line((when ?? []).map((test) => ('includes' in test ? `${test.field} includes ${test.includes}` : `${test.field} equals ${String(test.equals)}`)).join(' and '), 256);

type MenuKind = Extract<PreparedEdge['offer'], { readonly kind: 'menu' }>['action']['kind'];

/** What a menu item does. Only local commands declare their own confirmation in the manifest. */
export type OfferAction =
  | { readonly kind: Exclude<MenuKind, 'command'> }
  | { readonly kind: 'command'; readonly confirm?: { readonly destructive: boolean } };

/** What an offer does when it is chosen. Nothing for what is not a menu item. */
export function actionOf(offer: PreparedEdge['offer']): OfferAction | undefined {
  if (offer.kind !== 'menu') {
    return undefined;
  }

  const { action } = offer;
  if (action.kind !== 'command' || action.confirm === undefined) {
    return { kind: action.kind };
  }

  return { kind: 'command', confirm: { destructive: action.confirm.destructive === true } };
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
  /** The ID of the read the point declares, when it declares one. */
  readonly read?: string;
};

/** One thing a plugin adds to another plugin's point (one binding of an offer). */
export type ContributedOffer = {
  /** `<target>|<offer>`: the binding, which is also the key of the diagnostics' record of it. */
  readonly key: string;
  /** `<plugin>/<offer>`. */
  readonly offer: string;
  readonly label: string;
  readonly kind: ExtensionPoint['kind'];
  /** What a menu item does when it is chosen. Absent for what is not a menu item. */
  readonly action?: OfferAction;
  /** `<owner>/<point>`: the point it is added to. */
  readonly target: string;
  /** The facts it asks the point for. */
  readonly requests: readonly string[];
  /** Whether it uses the read its point declares. */
  readonly read: boolean;
  /** What decides whether it applies: empty when it applies wherever the point is placed. */
  readonly when: string;
};

export function declaredPoints(prepared: PreparedSource): readonly DeclaredPoint[] {
  return prepared.points.map(({ info, protocol }) => ({
    point: info.point,
    label: line(info.declaration.label, 256),
    placement: info.declaration.placement,
    kind: info.declaration.kind,
    protocol: info.declaration.protocol,
    fields: Object.keys(protocol.fields).sort(),
    ...(info.read === undefined ? {} : { read: info.read }),
  }));
}

export function contributedOffers(prepared: PreparedSource): readonly ContributedOffer[] {
  return prepared.edges.map(({ name, offer, edge }) => {
    const action = actionOf(offer);
    return {
      key: `${edge.target}|${name}`,
      offer: name,
      label: line(offer.label, 256),
      kind: offer.kind,
      ...(action === undefined ? {} : { action }),
      target: edge.target,
      requests: [...offer.requests].sort(),
      read: offer.kind === 'view' && offer.requestRead === true,
      when: whenOf(edge.when),
    };
  });
}
