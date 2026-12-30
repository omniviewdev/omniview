import { ThemeCatalog, ThemeGallery } from '@omniviewdev/kit';

const catalog = new ThemeCatalog();

/** The same sample workspace, tools, and interaction states used by the in-app editor. */
export const Dark = () => <ThemeGallery definition={catalog.getDefinition('void')!} />;

/** A light preview in its own scope, independent of the page's scheme. */
export const Light = () => <ThemeGallery definition={catalog.getDefinition('light')!} />;

/** High-contrast selection edges, focus rings and syntax on a dark canvas. */
export const HighContrastDark = () => (
  <ThemeGallery definition={catalog.getDefinition('high-contrast-dark')!} />
);

/** The same high-contrast surfaces on a light canvas. */
export const HighContrastLight = () => (
  <ThemeGallery definition={catalog.getDefinition('high-contrast-light')!} />
);

/** A draft with 1:1 contrast on the primary command is shown as authored. */
export const ContrastFailure = () => {
  const dark = catalog.getDefinition('void')!;
  return (
    <ThemeGallery
      definition={{ ...dark, colors: { ...dark.colors, accent: dark.colors['fg-over-accent'] } }}
    />
  );
};
