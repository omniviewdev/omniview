import type { MenuItem } from '@omniviewdev/kit';
import { openResource, PluginGraphClient } from '@omniviewdev/runtime/api';
import { line } from '../../../shell/core/notices/text';
import type { ExtensionAuthority, ExtensionBinding } from './extensionAuthority';
import type { MenuActs } from './extensionMenu';

// What a menu lists of what its object is linked to, under the one "Open linked" row of a contributor (`openLinked`): loaded when such a submenu first opens, so that the entry of the window holds none of it. The host reads, names and
// opens each resource; the plugin that offers the items is told nothing of them.

/** The most resources a contributor's submenu lists; what there is beyond them is counted. */
const LISTED = 5;
/** The longest name an entry says whole; a longer one keeps both its ends, the end the longer: it is where an ARN names its object. */
const WHOLE = 40;

const keyOf = ({ kind, of }: { readonly kind: string; readonly of?: string | undefined }): string =>
  JSON.stringify([of ?? null, kind]);

/** A row of the submenu that says how the read stands. */
const state = (label: string): readonly MenuItem[] => [
  {
    id: 'extension:linked:state',
    kind: 'action',
    label,
    disabled: true,
    onSelect: () => undefined,
  },
];

/**
 * Shows the Relationships section of the detail page of a tab, which lists every link of its object, and moves the focus to it. The page's first tab, its Overview, is selected if the section is not on screen. The page may still be on its way
 * (a row's object was just opened), and the section is drawn again when its code has come, so it is followed until the person does something else.
 */
function revealRelationships(tabId: string): void {
  let selected: Element | undefined;
  let shown: Element | undefined;
  const show = (): void => {
    const page = [...document.querySelectorAll('[data-page-slot]')].find(
      (one) => one.getAttribute('data-tab-id') === tabId,
    );
    if (!page?.querySelector('[data-detail-part="header"]') || page.hasAttribute('data-holding')) {
      return;
    }

    const section = page.querySelector<HTMLElement>('[data-detail-section="host/relationships"]');
    if (section === null) {
      const overview = page.querySelector<HTMLElement>('[role="tab"]');
      if (overview !== null && overview !== selected) {
        selected = overview;
        overview.click();
      }
    } else if (section !== shown) {
      section.tabIndex = -1;
      section.scrollIntoView?.({ block: 'start' });
      section.focus({ preventScroll: true });
      // A page that is not on screen yet takes no focus: it is asked again when it is.
      shown = document.activeElement === section ? section : shown;
    }
  };

  const observer = new MutationObserver(show);
  const stop = (): void => {
    observer.disconnect();
    removeEventListener('pointerdown', stop, true);
    removeEventListener('keydown', stop, true);
  };

  addEventListener('pointerdown', stop, true);
  addEventListener('keydown', stop, true);
  observer.observe(document.body, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['data-holding', 'data-waiting', 'style'],
  });
  show();
}

const middle = (text: string): string =>
  text.length <= WHOLE ? text : `${text.slice(0, 9)}…${text.slice(-29)}`;

/**
 * The entries of a contributor's submenu: the resources of its own, or of the types the object's plugin lends it, that the object is linked to, of the types of each of its items (`bindings`) all of whose types are linked, or the one row that says there are none. It throws where that
 * could not be told.
 */
export async function linkedEntries(
  { linked, opens }: MenuActs,
  authority: ExtensionAuthority,
  bindings: readonly ExtensionBinding[],
  choose: (binding: ExtensionBinding, open: () => void) => void,
): Promise<readonly MenuItem[]> {
  const object = linked!;
  const { plugin, connection, tab } = object;
  const offers = bindings.map((binding) => ({ binding, kinds: authority.linkedKinds(binding) }));
  const reference = object.reference();
  const contributor = offers[0].binding.offer.slice(0, offers[0].binding.offer.indexOf('/'));
  if (reference === undefined) {
    throw new Error('the menu names no object');
  }

  // Each type once: one of the contributor's own and one of the same name of another plugin are two.
  const kinds = [
    ...new Map(offers.flatMap((offer) => offer.kinds).map((one) => [keyOf(one), one])).values(),
  ];
  const { asks } = await PluginGraphClient.Contribution(
    contributor,
    { pluginID: plugin, route: { connection }, reference },
    {
      asks: kinds.map(({ kind, of }, index) => ({
        id: String(index),
        ...(of === undefined ? {} : { of }),
        kinds: [kind],
      })),
    },
  );
  const answers = new Map(asks.map((ask) => [keyOf(kinds[Number(ask.id)]), ask]));
  const held = offers.filter((offer) =>
    offer.kinds.every((one) => answers.get(keyOf(one))?.linked === 'yes'),
  );
  // Each type once, chosen through the first item that holds it.
  const listed = new Map(
    held
      .flatMap((offer) => offer.kinds.map((one) => [keyOf(one), offer.binding] as const))
      .reverse(),
  );
  const nodes = [...listed]
    .reverse()
    .flatMap(([kind, binding]) =>
      answers
        .get(kind)!
        .nodes.map(({ resource }) => ({
          resource,
          binding,
          name: line(resource.reference.address.id, 512),
        })),
    );
  if (nodes.length === 0) {
    return state(
      asks.some((ask) => ask.linked === 'unknown')
        ? 'Not read yet'
        : asks.some((ask) => ask.notLent?.length)
          ? 'Not shared'
          : 'Nothing linked',
    );
  }

  const shown = nodes.slice(0, LISTED);
  const entries: MenuItem[] = shown.map(({ resource, binding, name }, index) => {
    const { type, scope } = resource.reference.address;
    const label = middle(name);
    const other = {
      plugin: resource.pluginID,
      connection: resource.route.connection ?? '',
      reference: resource.reference,
    };
    const unopened = opens !== undefined && !opens(other);
    return {
      id: `extension:linked:${contributor}:${String(index)}`,
      kind: 'action',
      label: `Open ${label}`,
      tip: label === name ? undefined : name,
      disabled: unopened ? 'No page shows it.' : undefined,
      // Two of one name are told apart by what else they are.
      // The menu is of a contributor's item: a connection of the page's plugin is not named in it.
      metadata: shown.some((one, at) => at !== index && one.name === name)
        ? line(
            [
              type,
              ...scope.map((entry) => entry.value),
              other.plugin === contributor ? other.connection : '',
            ]
              .filter(Boolean)
              .join(' · '),
            128,
          )
        : undefined,
      onSelect: () => {
        choose(binding, () => {
          openResource(other);
        });
      },
    };
  });
  const beyond = nodes.length - LISTED;
  const cut = held.some((offer) => offer.kinds.some((one) => answers.get(keyOf(one))!.truncated));
  if (cut || beyond > 0) {
    // The rest are in a section of the object's own page, which a list's menu has to open first.
    const own = typeof tab === 'function' ? { plugin, connection, reference } : undefined;
    entries.push({
      id: `extension:linked:${contributor}:more`,
      kind: 'action',
      label: cut ? 'More…' : `+${String(beyond)} more`,
      disabled:
        own !== undefined && opens !== undefined && !opens(own) ? 'No page shows it.' : undefined,
      onSelect: () => {
        choose(held[0].binding, () => {
          if (own) {
            openResource(own);
          }

          const at = typeof tab === 'function' ? tab() : tab;
          if (at !== undefined && at !== null) {
            revealRelationships(at);
          }
        });
      },
    });
  }

  return entries;
}
