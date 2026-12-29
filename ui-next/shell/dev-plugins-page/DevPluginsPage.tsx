import {
  EmptyState,
  ErrorBody,
  LoadingBody,
  PageHeader,
  ViewFrame,
  type PageHeaderState,
} from '@omniviewdev/kit';
import { type HostPageDefinition } from '../../plugins/host/hostPages';
import { HOST_PLUGIN } from '../hostPage';
import { Card } from './Card';
import { headerState } from './core/model';
import { PAGE } from './core/words';
import styles from './DevPluginsPage.module.css';
import { useDevPlugins } from './hooks';
import type { DevPluginsStore } from './store';

// The Dev plugins page of the host (the mock's `dev-plugins` view of Developer tools, shell-page-devtools.js 848-886): the plugins a developer linked from a checkout, one card each, with where each stands, what can be done to it, the problems its build left and its output. It
// is a host page and knows no plugin: it draws what the host's development service says (`devtools/`, read through `store.ts`) in the host's words, and decides none of it. The same service is what the agent tools of the MCP relay drive, so a person and an agent read the
// same facts and the same reasons.
//
// WHAT IT COSTS. The page listens to the host only while it is on screen (the store's rule), and a card reads its plugin's output only while its Output section is open. A change of one plugin draws that plugin's card and no other: the store keeps the object of a plugin that
// says what it said, and a card is `memo`ised on it.

/** The id of the page in a route: `{ plugin: 'host', contribution: 'dev-plugins' }`. */
export const DEV_PLUGINS_PAGE = PAGE.id;
export const DEV_PLUGINS_ROUTE = { plugin: HOST_PLUGIN, contribution: DEV_PLUGINS_PAGE } as const;

/** What the page's header says of the plugins as a whole: the worst state among them, in the words of a card's own. */
function stateOf(face: ReturnType<typeof headerState>): PageHeaderState | undefined {
  if (face === undefined) {
    return undefined;
  }

  return face.role === 'progress'
    ? { label: face.word, role: 'progress', queued: face.queued }
    : { label: face.word, role: face.role };
}

function Body({ store }: { readonly store: DevPluginsStore }) {
  const { status, plugins, asked, failures } = useDevPlugins(store);
  if (status === 'loading') {
    return <LoadingBody label={PAGE.loading} columns={1} />;
  }

  if (status === 'failed') {
    return (
      <ErrorBody
        title={PAGE.failed}
        onRetry={() => {
          void store.refresh();
        }}
      />
    );
  }

  if (plugins.length === 0) {
    return <EmptyState icon={PAGE.icon} title={PAGE.empty.title} hint={PAGE.empty.hint} />;
  }

  return (
    <div className={styles.page}>
      {plugins.map((plugin) => (
        <Card
          key={plugin.id}
          plugin={plugin}
          asked={asked[plugin.id]}
          failure={failures[plugin.id]}
          store={store}
        />
      ))}
    </div>
  );
}

function DevPluginsView({ store }: { readonly store: DevPluginsStore }) {
  const { plugins, worst } = useDevPlugins(store);
  const state = stateOf(headerState({ revision: 0, plugins, worst }));
  return (
    <ViewFrame
      label={PAGE.region}
      data-dp-page=""
      header={<PageHeader title={PAGE.title} tile={{ icon: PAGE.icon }} state={state} />}
    >
      <Body store={store} />
    </ViewFrame>
  );
}

/** The Dev plugins page over a store: the host page the window registers (`registerHostPage`). Its palette command, "Dev plugins", comes from the registry. */
export function createDevPluginsPage(store: DevPluginsStore): HostPageDefinition {
  return {
    id: DEV_PLUGINS_PAGE,
    title: PAGE.title,
    icon: PAGE.icon,
    layout: 'frame',
    Page: () => <DevPluginsView store={store} />,
  };
}
