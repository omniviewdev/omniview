import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { typeVisualKey, type ResourceType } from '@omniviewdev/runtime/ui/v2';
import { SCHEMA_LIST_PAGE } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';

// Which types of a plugin's catalog the plugin draws itself, so that the host draws the rest. A claim is read from the plugin's OWN pages against ITS OWN catalog: a page names a type by `resourceType`, the key of the provider and the type, and the
// key is compared whole with the key of a type that the catalog of that plugin answers. So a page can claim no type of another plugin, and no type its plugin does not serve. Claims are a union: one page is enough, whatever the others say and in
// whatever order they are, and the host never chooses between two pages of a plugin (which page a link opens stays the plugin's own mapping).

type Pages = ContributionV1['pages'];

/** A list is claimed by a list page of the type, and by a page of one object of it that names the list it belongs to (a list of several types). */
export const claimsList = (pages: Pages, type: string): boolean =>
  Object.values(pages).some((page) =>
    (page.kind === 'list' || page.kind === 'filter-list' ? page.resourceType === type : page.kind === 'detail' && page.resourceType === type && page.definition.list !== undefined));

/** The list that a person goes back to from an object of the type: the plugin's own where it claims one, else the host's. Nothing for a type that is listed nowhere. */
export function listOf(pages: Pages, provider: string, type: ResourceType): { readonly page: string; readonly params: Readonly<Record<string, string>> } | undefined {
  const key = typeVisualKey(provider, type.type);
  for (const [id, page] of Object.entries(pages)) {
    if ((page.kind === 'list' || page.kind === 'filter-list') && page.resourceType === key) {
      return { page: id, params: {} };
    }
  }

  for (const page of Object.values(pages)) {
    if (page.kind === 'detail' && page.resourceType === key && page.definition.list !== undefined) {
      return { page: page.definition.list.page, params: {} };
    }
  }

  return listedByHost(pages, provider, type) ? { page: SCHEMA_LIST_PAGE, params: { type: type.type } } : undefined;
}

/** The page of one object is claimed by a detail page of the type. */
export const claimsDetail = (pages: Pages, type: string): boolean => Object.values(pages).some((page) => page.kind === 'detail' && page.resourceType === type);

/** Whether the host lists a type that the plugin's catalog answers: the plugin claims no list of it and did not say that it is listed only where the plugin lists it. */
export const listedByHost = (pages: Pages, provider: string, type: ResourceType): boolean =>
  type.presentation?.list !== 'none' && !claimsList(pages, typeVisualKey(provider, type.type));
