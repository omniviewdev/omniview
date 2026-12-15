import { DENSITIES, IconButton, THEMES, menuTrigger, useMenu, type Density, type IconName, type ThemeId } from '@omniviewdev/kit';

/** How one example is looked at, apart from the site: a theme and a density of its own, and a narrower frame. Nothing set is the site's. */
export type PreviewView = { theme?: ThemeId | undefined; density?: Density | undefined; width?: number | undefined };

const SITE = 'site';
const WIDTHS = [768, 480, 320];

type Option = { id: string; label: string };

function RadioMenu({ icon, label, current, options, onChoose }: {
  icon: IconName;
  label: string;
  current: string;
  options: readonly Option[];
  onChoose: (id: string) => void;
}) {
  const menu = useMenu([{ kind: 'radio', id: 'choice', label, value: current, options, onChange: onChoose }]);
  const chosen = options.find(({ id }) => id === current)?.label;
  return <IconButton icon={icon} label={chosen ? `${label}: ${chosen}` : label} variant="ghost" size="row" {...menuTrigger(menu)} />;
}

/** The theme, density and width of one preview: what the person wants to see an example in, without changing the whole site. */
export function PreviewMenus({ view, onChange }: { view: PreviewView; onChange: (view: PreviewView) => void }) {
  return (
    <>
      <RadioMenu
        icon="circle-half"
        label="Preview theme"
        current={view.theme ?? SITE}
        options={[{ id: SITE, label: 'Site theme' }, ...THEMES.map(({ id, name }) => ({ id, label: name }))]}
        onChoose={(id) => onChange({ ...view, theme: THEMES.find((theme) => theme.id === id)?.id })}
      />
      <RadioMenu
        icon="layout-list"
        label="Preview density"
        current={view.density ?? SITE}
        options={[{ id: SITE, label: 'Site density' }, ...DENSITIES.map((density) => ({ id: density, label: density[0]!.toUpperCase() + density.slice(1) }))]}
        onChoose={(id) => onChange({ ...view, density: DENSITIES.find((density) => density === id) })}
      />
      <RadioMenu
        icon="scaling"
        label="Preview width"
        current={String(view.width ?? SITE)}
        options={[{ id: SITE, label: 'Full width' }, ...WIDTHS.map((width) => ({ id: String(width), label: `${width} px` }))]}
        onChoose={(id) => onChange({ ...view, width: WIDTHS.find((width) => String(width) === id) })}
      />
    </>
  );
}
