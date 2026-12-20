import { Stack, Text } from '@omniviewdev/kit';
import { lazy, Suspense } from 'react';
import type { FormStore } from '../../core/fields';
import type { SettingsPage } from '../model/adapter';
import type { ScopeSession } from '../model/session';
import { KEYMAP_PAGE_ID } from '../model/target';
import { AppearanceGroups } from './AppearanceGroups';
import { hostClearClient } from './clearClient';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import { GraphHistoryGuide } from './GraphHistoryGuide';
import { GraphHistoryOlderDetails } from './GraphHistoryOlderDetails';
import { LayoutSettings } from './LayoutSettings';
import { PluginRegistrySettings } from './PluginRegistrySettings';
import { PrivacySettings } from './PrivacySettings';
import { ResourceVisualSettings } from './ResourceVisualSettings';
import styles from './Page.module.css';
import { SettingRow } from './SettingRow';

// The Keyboard page's rows need the workspace's catalogues when the window has them (`plugins/host/actions`), so its code is the workspace's, read when the page is first opened.
const KeyboardSettings = lazy(async () => import('../../../plugins/host/actions/KeyboardSettings'));

export type HeadingLevel = 'h2' | 'h3';

/** One drawable page and the scope that owns every read, edit and announcement on it. */
export type PageView = SettingsPage & {
  readonly branch: 'core' | 'plugins';
  /** Where the host serves the image of the plugin the page is of (a page of the plugins' branch): its mark in the navigation, over the glyph. */
  readonly iconUrl?: string | undefined;
  readonly form: FormStore;
  readonly session: ScopeSession;
};

export function Page({ headingLevel, page }: { readonly headingLevel: HeadingLevel; readonly page: PageView }) {
  const { form, session } = page;
  const level = headingLevel === 'h2' ? 'h3' : 'h4';
  // The Resource history page keeps the explanation of each setting in a tip, and the page's own in its guide, so that it carries no sentence.
  const history = page.branch === 'core' && page.id === 'graphHistory';
  const rows = page.fields.length === 0 ? null : (
    <div className={styles.rows} data-settings-part="rows">
      {page.fields.map((id) => (
        <SettingRow key={id} form={form} session={session} id={id} helpAs={history ? 'tip' : 'line'} />
      ))}
    </div>
  );
  const title = (
    <Text as={headingLevel} variant="heading">
      {page.title}{page.branch === 'plugins' ? ' plugin' : ''}
    </Text>
  );
  return (
    <section className={styles.page} aria-label={page.title} data-settings-part="page" data-settings-page-id={page.id}>
      <header className={styles.header}>
        {history ? (
          <div className={styles.title}>
            {title}
            <GraphHistoryGuide />
          </div>
        ) : (
          title
        )}
        {page.description === '' ? null : (
          <Text as="p" variant="caption" tone="muted">
            {page.description}
          </Text>
        )}
      </header>
      {page.branch === 'core' && page.id === KEYMAP_PAGE_ID ? (
        <Suspense fallback={<p role="status">Loading</p>}>
          <KeyboardSettings />
        </Suspense>
      ) : page.branch === 'core' && page.id === 'appearance' ? (
        <AppearanceGroups fields={page.fields} level={level} form={form} session={session} />
      ) : page.branch === 'core' && page.id === 'resourceVisuals' ? (
        <>
          {rows}
          <ResourceVisualSettings level={level} />
        </>
      ) : page.branch === 'core' && page.id === 'layout' ? (
        <LayoutSettings />
      ) : page.branch === 'core' && page.id === 'telemetry' ? (
        <PrivacySettings fields={page.fields} level={level} form={form} session={session} />
      ) : page.branch === 'core' && page.id === 'extensions' ? (
        <>
          {rows}
          <PluginRegistrySettings level={level} />
        </>
      ) : history ? (
        <Stack gap={12}>
          {rows}
          <GraphHistoryConnections level={level} clear={hostClearClient} />
          <GraphHistoryOlderDetails level={level} />
          <GraphHistoryCompaction level={level} />
        </Stack>
      ) : (
        <div className={styles.rows} data-settings-part="rows">
          {page.fields.map((id) => (
            <SettingRow key={id} form={form} session={session} id={id} />
          ))}
        </div>
      )}
    </section>
  );
}
