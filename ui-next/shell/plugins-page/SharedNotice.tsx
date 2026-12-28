import { Button, Text } from '@omniviewdev/kit';
import type { SharedRegistry } from '../registryDirectory';
import { dateLabel, type CatalogPlugin } from './core/catalog';
import type { Installed } from './core/types';
import styles from './Detail.module.css';
import { useRecommendation } from './registry';
import type { SharedCatalog, SharedClient } from './sharedRegistry';

// What the person has of a plugin that is shared with them. None of it stops an installed plugin.

type Words = { readonly title: string; readonly detail: string; readonly signIn?: true };

const KEEPS = 'The installed version stays.';

function offerWords(entry: CatalogPlugin): Words {
  const publisher = entry.publisher_name || 'the publisher';
  const groups = entry.group_names ?? [];
  const title =
    groups.length === 0
      ? `Shared with you as a member of ${publisher}`
      : `Shared with you through ${groups.join(', ')}`;
  switch (entry.unavailable ?? '') {
    case '': {
      const until = dateLabel(entry.offered_until ?? '');
      return {
        title,
        detail:
          until === ''
            ? ''
            : `This build is offered until ${until}. A copy you install keeps working after that.`,
      };
    }

    case 'no_build':
      return { title: 'No current build is offered', detail: `Ask ${publisher} for a new one.` };
    case 'omniview_too_old':
      return { title: 'Update Omniview first', detail: 'The newest build needs a newer Omniview.' };
    default:
      return {
        title: 'No build works here',
        detail: 'No shared build works with this version of Omniview.',
      };
  }
}

function installedWords(
  plugin: Installed,
  state: SharedRegistry,
  catalog: SharedCatalog,
  withdrawn: boolean,
): Words | undefined {
  if (state.registry === null) {
    return state.unavailable === ''
      ? { title: `Sign in to get updates for ${plugin.name}`, detail: KEEPS, signIn: true }
      : { title: `${plugin.name} gets no updates now`, detail: state.unavailable };
  }

  const entry = catalog.entries.get(plugin.id);
  // Said also over an older answer: what that says may have changed since.
  if (catalog.failed) {
    return { title: 'Couldn’t check for updates', detail: catalog.reason ?? '' };
  }

  if (catalog.fetchedAt === 0) {
    return undefined;
  }

  if (entry === undefined) {
    return catalog.signInRequired
      ? { title: `Sign in again to get updates for ${plugin.name}`, detail: KEEPS, signIn: true }
      : {
          title: `${plugin.name} is no longer shared with you`,
          detail: 'It stays installed, but gets no updates, security fixes included.',
        };
  }

  if ((entry.unavailable ?? '') !== '') {
    const words = offerWords(entry);
    return { ...words, detail: `${words.detail} ${KEEPS}` };
  }

  return withdrawn ? { title: 'This build is no longer offered', detail: KEEPS } : undefined;
}

export function SharedNotice({
  id,
  entry,
  installed,
  state,
  catalog,
  client,
  onSignIn,
}: {
  readonly id: string;
  /** The listing, where the page shows that. */
  readonly entry: CatalogPlugin | undefined;
  /** The installed copy, where the page shows that. */
  readonly installed: Installed | undefined;
  readonly state: SharedRegistry;
  readonly catalog: SharedCatalog;
  readonly client: SharedClient | undefined;
  readonly onSignIn: () => void;
}) {
  const history = useRecommendation(
    installed !== undefined && catalog.entries.has(id) ? client : undefined,
    id,
    '',
  ).data;
  const versions = history?.versions;
  const withdrawn =
    installed !== undefined &&
    versions !== undefined &&
    history?.more !== true &&
    versions.length > 0 &&
    !versions.some(({ version }) => version === installed.versionIdentity);
  const words =
    installed !== undefined
      ? installedWords(installed, state, catalog, withdrawn)
      : entry === undefined
        ? undefined
        : offerWords(entry);
  return words === undefined ? null : (
    <div className={styles.offerLane} data-pl-part="shared-notice" role="status">
      <Text as="p" variant="title">
        {words.title}
      </Text>
      {words.detail === '' ? null : (
        <Text as="p" tone="muted">
          {words.detail}
        </Text>
      )}
      {words.signIn === true ? (
        <Button size="row" onClick={onSignIn}>
          Sign in
        </Button>
      ) : null}
    </div>
  );
}
