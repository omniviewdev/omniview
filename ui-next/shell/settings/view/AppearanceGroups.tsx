import { Button, Text } from '@omniviewdev/kit';
import { useState, useSyncExternalStore, type ReactNode } from 'react';
import { useAppearanceCapabilities } from '../../../appearance';
import type { FormStore } from '../../core/fields';
import { COLOR_FIELDS, LAYOUT_FIELDS, THEME_DARK_FIELD, THEME_LIGHT_FIELD, THEME_MODE_FIELD } from '../model/adapter';
import { GLASS_STYLE, MATERIAL_FIELDS, materialResetBlock, SURFACE_OPACITIES, WINDOW_MATERIAL } from '../model/material';
import type { ScopeSession } from '../model/session';
import { CustomizeThemes } from '../themes/CustomizeThemes';
import { useFindMoreThemes } from '../useFindMoreThemes';
import styles from './Page.module.css';
import { SettingRow } from './SettingRow';
import { ThemePicker } from './ThemePicker';

type GroupLevel = 'h3' | 'h4';

function Group({ title, level, children }: { readonly title: string; readonly level: GroupLevel; readonly children: ReactNode }) {
  return (
    <section className={styles.group} aria-label={title} data-settings-group={title}>
      <Text as={level} variant="title" data-settings-part="section-title">{title}</Text>
      <div className={styles.rows} data-settings-part="rows">{children}</div>
    </section>
  );
}

function ResetMaterial({ form, session }: { readonly form: FormStore; readonly session: ScopeSession }) {
  const blocked = useSyncExternalStore(form.subscribe, () => materialResetBlock(form));
  const [failed, setFailed] = useState(false);
  return (
    <div className={styles.action}>
      <Button
        size="row"
        icon="rotate-ccw"
        data-settings-part="reset-material"
        disabledReason={blocked}
        onClick={async () => {
          setFailed(false);
          setFailed(!(await session.resetMaterial()));
        }}
      >
        Reset material settings
      </Button>
      {failed ? <span role="alert">Couldn’t reset material settings.</span> : null}
    </div>
  );
}

type AppearanceProps = {
  readonly fields: readonly string[];
  readonly level: GroupLevel;
  readonly form: FormStore;
  readonly session: ScopeSession;
};

/** Shared by the native window and the sheet. Capabilities lock controls; they never rewrite a saved preference. */
export function AppearanceGroups({ fields, level, form, session }: AppearanceProps) {
  const { glass, translucent, forcedOpaque } = useAppearanceCapabilities();
  const findMoreThemes = useFindMoreThemes();
  const solid = forcedOpaque || !translucent ? 'Transparency unavailable.' : undefined;
  const colors = fields.filter(id => COLOR_FIELDS.includes(id));
  const layout = fields.filter(id => LAYOUT_FIELDS.includes(id));
  const surfaces = SURFACE_OPACITIES.filter(id => fields.includes(id));
  const rest = fields.filter(id => !COLOR_FIELDS.includes(id) && !LAYOUT_FIELDS.includes(id) && !(MATERIAL_FIELDS as readonly string[]).includes(id));
  return (
    <>
      {colors.length > 0 ? (
        <Group title="Colors" level={level}>
          {colors.map(id => (
            <SettingRow
              key={id} id={id} form={form} session={session} concise rollback
              renderControl={id === THEME_MODE_FIELD ? undefined : ({ label, value }, choose) => (
                <ThemePicker label={label} value={typeof value === 'string' ? value : ''} scheme={id === THEME_DARK_FIELD ? 'dark' : id === THEME_LIGHT_FIELD ? 'light' : undefined} onChoose={choose} />
              )}
            />
          ))}
          <div className={styles.action}>
            <CustomizeThemes />
            {findMoreThemes ? <Button size="row" variant="ghost" icon="search" onClick={findMoreThemes}>Find more themes</Button> : null}
          </div>
        </Group>
      ) : null}
      {layout.length > 0 ? (
        <Group title="Layout and text" level={level}>
          {layout.map(id => <SettingRow key={id} id={id} form={form} session={session} rollback />)}
        </Group>
      ) : null}
      {fields.includes(WINDOW_MATERIAL) || fields.includes(GLASS_STYLE) ? (
        <Group title="Window material" level={level}>
          <SettingRow id={WINDOW_MATERIAL} form={form} session={session} concise rollback unavailableOption={(value) => (value === 'glass' && !glass) || (value === 'translucent' && !translucent)} />
          <SettingRow id={GLASS_STYLE} form={form} session={session} concise rollback disabledReason={glass ? solid : 'Liquid Glass unavailable.'} />
        </Group>
      ) : null}
      {surfaces.length > 0 ? (
        <Group title="Surface opacity" level={level}>
          {surfaces.map(id => <SettingRow key={id} id={id} form={form} session={session} concise rollback disabledReason={solid} />)}
          {MATERIAL_FIELDS.every(id => fields.includes(id)) ? <ResetMaterial form={form} session={session} /> : null}
        </Group>
      ) : null}
      {rest.length > 0 ? (
        <Group title="Interface" level={level}>
          {rest.map((id) => <SettingRow key={id} id={id} form={form} session={session} concise />)}
        </Group>
      ) : null}
    </>
  );
}
