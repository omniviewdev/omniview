import type { ExtensionEdge, OutletTests } from '@omniviewdev/runtime/internal/extensions-v2';
import type { OfferLinkedV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import { line } from '../../../shell/core/notices/text';
import type { ExtensionOffer, PreparedSource } from './extensionContract';
import type { PreparedEdge } from '../../../shell/plugins-page/extensionTypes';
import type {
  DeclaredPoint,
  ContributedOffer,
  OfferAction,
} from '../../../shell/plugins-page/extensionTypes';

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
