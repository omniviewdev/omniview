import { Stack, Text } from '@omniviewdev/kit';
import type { FormStore } from '../../core/fields';
import type { SettingsPage } from '../model/adapter';
import type { ScopeSession } from '../model/session';
import { AppearanceGroups } from './AppearanceGroups';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import { GraphHistoryOlderDetails } from './GraphHistoryOlderDetails';
import { ResourceVisualSettings } from './ResourceVisualSettings';
import styles from './Page.module.css';
import { SettingRow } from './SettingRow';

export type HeadingLevel = 'h2' | 'h3';

/** One drawable page and the scope that owns every read, edit and announcement on it. */
export type PageView = SettingsPage & {
  readonly branch: 'core' | 'plugins';
  readonly form: FormStore;
  readonly session: ScopeSession;
};

export function Page({ headingLevel, page }: { readonly headingLevel: HeadingLevel; readonly page: PageView }) {
  const { form, session } = page;
  const level = headingLevel === 'h2' ? 'h3' : 'h4';
  const rows = page.fields.length === 0 ? null : (
    <div className={styles.rows} data-settings-part="rows">
      {page.fields.map((id) => (
        <SettingRow key={id} form={form} session={session} id={id} />
      ))}
    </div>
  );
  return (
    <section className={styles.page} aria-label={page.title} data-settings-part="page" data-settings-page-id={page.id}>
      <header className={styles.header}>
        <Text as={headingLevel} variant="heading">
          {page.title}{page.branch === 'plugins' ? ' plugin' : ''}
        </Text>
        {page.description === '' ? null : (
          <Text as="p" variant="caption" tone="muted">
            {page.description}
          </Text>
        )}
      </header>
      {page.branch === 'core' && page.id === 'appearance' ? (
        <AppearanceGroups fields={page.fields} level={level} form={form} session={session} />
      ) : page.branch === 'core' && page.id === 'resourceVisuals' ? (
        <>
          {rows}
          <ResourceVisualSettings level={level} />
        </>
      ) : page.branch === 'core' && page.id === 'graphHistory' ? (
        <Stack gap={12}>
          {rows}
          <GraphHistoryConnections level={level} />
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
