import { Divider, Text } from '@omniviewdev/kit';
import { useContext, useMemo, type ReactNode } from 'react';
import type { FormStore, SectionSpec } from '../../core/fields';
import type { SettingsPage } from '../model/adapter';
import type { ScopeSession } from '../model/session';
import { SettingsSlots } from './coreSlots';
import styles from './Page.module.css';
import { Sections } from './Sections';
import { sectionTree, type SectionNode } from './sectionTree';
import type { PageSlotContext, SlotPosition } from './slots';
import { slotKeyOf } from '../plugins/slotIds';

export type HeadingLevel = 'h2' | 'h3';

/** One drawable page and the scope that owns every read, edit and announcement on it. */
export type PageView = SettingsPage & {
  readonly branch: 'core' | 'plugins';
  /** Where the host serves the image of the plugin the page is of (a page of the plugins' branch): its mark in the navigation, over the glyph. */
  readonly iconUrl?: string | undefined;
  /** The plugin whose page this is (a page of the plugins' branch). Host slots never answer it; only that plugin's own views do. */
  readonly pluginId?: string | undefined;
  /** The id the plugin declared the category under. */
  readonly declaredId?: string | undefined;
  /** The groups the page declares, in order. Without them its fields are drawn as one list of rows. */
  readonly sections?: readonly SectionSpec[] | undefined;
  readonly form: FormStore;
  readonly session: ScopeSession;
};

export type PageProps = {
  readonly headingLevel: HeadingLevel;
  readonly page: PageView;
  /** Every page of the window: the breadcrumb names the ancestors of the page, a group landing page lists its children. */
  readonly pages?: readonly PageView[] | undefined;
  readonly onSelect?: ((id: string) => void) | undefined;
  /** How many settings of the page changed in this session, and the command that puts them back. The header shows "Revert changes" only when both are given and there is a change. */
  readonly changes?: number | undefined;
  readonly onRevert?: (() => void) | undefined;
  /** The last revert did not go through: the header says so, until the next attempt. */
  readonly revertFailed?: boolean | undefined;
};

function ancestorsOf(page: PageView, pages: readonly PageView[]): readonly PageView[] {
  const chain: PageView[] = [];
  for (let at = page; at.parent !== undefined && chain.length < 4;) {
    const up = pages.find(
      (candidate) => candidate.id === at.parent && candidate.branch === page.branch,
    );
    if (up === undefined || chain.includes(up)) {
      break;
    }

    chain.unshift(up);
    at = up;
  }

  return chain;
}

export function Page({
  headingLevel,
  page,
  pages = [],
  onSelect,
  changes = 0,
  onRevert,
  revertFailed = false,
}: PageProps) {
  const { form, session } = page;
  const slots = useContext(SettingsSlots);
  const level = headingLevel === 'h2' ? 'h3' : 'h4';
  const keys = useMemo(
    () =>
      page.pluginId === undefined
        ? [...(page.page === undefined ? [] : [page.page]), ...(page.editors ?? []), ...page.fields]
        : [slotKeyOf(page.pluginId, page.page)].filter((key): key is string => key !== undefined),
    [page],
  );
  const matched = slots.pageSlots(keys);
  const helpAs = matched.some((slot) => slot.helpAs === 'tip') ? 'tip' : 'line';
  const nodes: readonly SectionNode[] = useMemo(
    () =>
      page.sections === undefined
        ? [
            {
              id: page.id,
              label: '',
              help: '',
              collapsed: false,
              depth: 0,
              own: page.fields,
              children: [],
              all: page.fields,
            },
          ]
        : sectionTree(page.sections),
    [page],
  );
  const context: PageSlotContext = {
    pageId: page.id,
    fields: page.fields,
    level,
    form,
    session,
    pluginId: page.pluginId,
    declaredId: page.declaredId,
    pageOnly: page.pageOnly,
    rows: () => <Sections nodes={nodes} context={context} helpAs={helpAs} />,
  };
  const at = (position: SlotPosition): ReactNode[] =>
    matched
      .filter((slot) => slot.position === position)
      .map((slot) => (
        <div
          key={slot.id}
          className={
            position === 'title-aside'
              ? undefined
              : position === 'replace'
                ? styles.fill
                : styles.slot
          }
          data-settings-slot={slot.id}
        >
          {slot.render(context)}
        </div>
      ));
  const replaced = at('replace');
  const children = pages.filter(
    (candidate) => candidate.parent === page.id && candidate.branch === page.branch,
  );
  const landing = children.length > 0 && page.fields.length === 0 && matched.length === 0;
  const trail = ancestorsOf(page, pages);
  const aside = at('title-aside');
  const title = (
    <Text as={headingLevel} variant="heading">
      {page.title}
      {page.branch === 'plugins' && page.parent === undefined ? ' plugin' : ''}
    </Text>
  );
  return (
    <section
      className={styles.page}
      aria-label={page.title}
      data-settings-part="page"
      data-settings-page-id={page.id}
      data-settings-fill={replaced.length > 0 ? '' : undefined}
    >
      <header className={styles.header} data-settings-part="header">
        <div className={styles.titleLine}>
          {trail.length === 0 ? null : (
            <nav aria-label="Breadcrumb" className={styles.crumbs}>
              <ol>
                {trail.map((crumb) => (
                  <li key={crumb.id}>
                    <button
                      type="button"
                      tabIndex={0}
                      className={styles.crumb}
                      onClick={() => onSelect?.(crumb.id)}
                    >
                      {crumb.title}
                    </button>
                    <span aria-hidden="true" className={styles.sep}>
                      ›
                    </span>
                  </li>
                ))}
              </ol>
            </nav>
          )}
          {title}
          {aside.length === 0 ? null : <div className={styles.aside}>{aside}</div>}
          {onRevert !== undefined && changes > 0 ? (
            <button
              type="button"
              tabIndex={0}
              className={styles.revert}
              data-settings-part="revert"
              onClick={onRevert}
            >
              Revert changes
            </button>
          ) : null}
          {revertFailed ? <span role="alert">Couldn’t revert the changes.</span> : null}
        </div>
        {page.description === '' ? null : (
          <Text as="p" variant="caption" tone="muted">
            {page.description}
          </Text>
        )}
      </header>
      <Divider bleed="both" data-settings-part="header-divider" />
      {replaced.length > 0 ? (
        replaced
      ) : (
        <>
          {at('before-rows')}
          {page.pageOnly && matched.length > 0 ? null : (
            <Sections nodes={nodes} context={context} helpAs={helpAs} />
          )}
          {landing ? (
            <ul className={styles.landing} data-settings-part="landing">
              {children.map((child) => (
                <li key={child.id}>
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.landingItem}
                    data-settings-landing={child.id}
                    onClick={() => onSelect?.(child.id)}
                  >
                    <Text variant="body">{child.title}</Text>
                    {child.description === '' ? null : (
                      <Text variant="caption" tone="muted">
                        {child.description}
                      </Text>
                    )}
                  </button>
                </li>
              ))}
            </ul>
          ) : null}
          {at('after-rows')}
        </>
      )}
    </section>
  );
}
