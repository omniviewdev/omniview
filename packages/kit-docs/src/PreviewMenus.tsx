import {
  Button,
  DENSITIES,
  IconButton,
  THEMES,
  menuTrigger,
  useMenu,
  type Density,
  type IconName,
  type ThemeId,
} from '@omniviewdev/kit';

/** The frame follows the available space unless a specific viewport was requested. */
export type PreviewView = {
  theme?: ThemeId | undefined;
  density?: Density | undefined;
  width?: number | undefined;
};

const SITE = 'site';
const WIDTHS = [320, 480, 768, 1024, 1440];
const widthOptions = [
  { id: SITE, label: 'Fit to space' },
  ...WIDTHS.map((width) => ({ id: String(width), label: `${width} px` })),
];

type Option = { id: string; label: string };

function RadioMenu({
  icon,
  label,
  current,
  options,
  onChoose,
}: {
  icon?: IconName;
  label: string;
  current: string;
  options: readonly Option[];
  onChoose: (id: string) => void;
}) {
  const menu = useMenu([
    { kind: 'radio', id: 'choice', label, value: current, options, onChange: onChoose },
  ]);
  const chosen = options.find(({ id }) => id === current)!.label;
  if (!icon)
    return (
      <Button variant="ghost" size="compact" chevron description={label} {...menuTrigger(menu)}>
        {current === SITE ? 'Fit' : chosen}
      </Button>
    );
  return (
    <IconButton
      icon={icon}
      label={`${label}: ${chosen}`}
      variant="ghost"
      size="row"
      {...menuTrigger(menu)}
    />
  );
}

/** The theme, density and width of one preview: what the person wants to see an example in, without changing the whole site. */
export function PreviewMenus({
  view,
  onChange,
}: {
  view: PreviewView;
  onChange: (view: PreviewView) => void;
}) {
  return (
    <>
      <RadioMenu
        icon="circle-half"
        label="Preview theme"
        current={view.theme ?? SITE}
        options={[
          { id: SITE, label: 'Site theme' },
          ...THEMES.map(({ id, name }) => ({ id, label: name })),
        ]}
        onChoose={(id) => onChange({ ...view, theme: THEMES.find((theme) => theme.id === id)?.id })}
      />
      <RadioMenu
        icon="layout-list"
        label="Preview density"
        current={view.density ?? SITE}
        options={[
          { id: SITE, label: 'Site density' },
          ...DENSITIES.map((density) => ({
            id: density,
            label: density[0]!.toUpperCase() + density.slice(1),
          })),
        ]}
        onChoose={(id) =>
          onChange({ ...view, density: DENSITIES.find((density) => density === id) })
        }
      />
      <RadioMenu
        label="Preview width"
        current={String(view.width ?? SITE)}
        options={widthOptions}
        onChoose={(id) =>
          onChange({ ...view, width: WIDTHS.find((width) => String(width) === id) })
        }
      />
    </>
  );
}
