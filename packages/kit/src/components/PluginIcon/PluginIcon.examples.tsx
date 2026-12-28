import { PluginIcon, Stack } from '@omniviewdev/kit';
import { REPEATED_STARTUP_FAILURE } from '../Status/exampleRefinement';

/** A plugin with no image of its own: the fallback glyph, in the icon role, in a 20 px box. It is decoration; the plugin's name is beside it. */
export const Glyph = () => <PluginIcon fallback="package" />;

/**
 * A plugin whose image cannot be loaded draws what a plugin with none draws, in the same box: the glyph. (The image is a path on the window's own origin, which the host serves; nothing is loaded from the web.)
 */
export const ImageThatFails = () => (
  <PluginIcon src="/missing/plugin-icon.svg" fallback="package" />
);

/** The four boxes: 16 in a dense tree or a tab, 20 in the rail, 24 beside a name in a list, 28 in the header of a page. The glyph is 16 px in the first, 20 in the others. */
export const Sizes = () => (
  <Stack direction="row" gap={12}>
    <PluginIcon fallback="package" size={16} />
    <PluginIcon fallback="package" size={20} />
    <PluginIcon fallback="package" size={24} />
    <PluginIcon fallback="package" size={28} />
  </Stack>
);

/** The fallback glyph in the icon role, in a hue of the design, and in the colour of the surface it stands on (a control that recolours its glyph by state). */
export const Tones = () => (
  <Stack direction="row" gap={12}>
    <PluginIcon fallback="package" />
    <PluginIcon fallback="package" tone="orange" />
    <PluginIcon fallback="package" tone="green" />
    <PluginIcon fallback="package" tone="blue" />
    <PluginIcon fallback="package" tone="purple" />
    <PluginIcon fallback="package" tone="pink" />
    <PluginIcon fallback="package" tone="red" />
    <PluginIcon fallback="package" tone="teal" />
  </Stack>
);

/** The plugin's tile in a list: the glyph, 16 px, over a tint of its hue; a plugin with no hue has the neutral tile. */
export const Tinted = () => (
  <Stack direction="row" gap={12}>
    <PluginIcon fallback="package" size={24} tint />
    <PluginIcon fallback="package" size={24} tint tone="blue" />
    <PluginIcon fallback="package" size={28} tint tone="teal" />
    <PluginIcon fallback="package" size={28} tint tone="orange" />
  </Stack>
);

/**
 * A plugin that is the product of a brand the kit has a mark for is drawn by the brand's mark while it has no image (or its image cannot be loaded), in place of any glyph: the owner's artwork, never recoloured, in a box of each size and
 * over no tint. The mark follows the theme: the owner's version for a light surface or for a dark one.
 */
export const Brand = () => (
  <Stack direction="row" gap={12}>
    <PluginIcon brand="postgresql" fallback="database" size={16} />
    <PluginIcon brand="postgresql" fallback="database" size={20} />
    <PluginIcon brand="postgresql" fallback="database" size={24} tint tone="teal" />
    <PluginIcon brand="postgresql" fallback="database" size={28} status="progress" />
  </Stack>
);

/** The plugin failed: its icon stays, and the error badge says what happened to it. The badge is drawn, never announced: the words beside the icon say it. */
export const Failed = () => <PluginIcon fallback="package" size={24} status="error" />;

/** A refined failure paints only the error badge. The face stays the plugin's own. */
export const RefinedStatus = () => (
  <PluginIcon
    fallback="package"
    size={24}
    status={REPEATED_STARTUP_FAILURE}
    label="Plugin, startup keeps failing"
  />
);

/** The plugin is starting again: the same icon, and the loader turns on its corner. It stands still when the window or the system asks for less motion. */
export const Starting = () => <PluginIcon fallback="package" size={24} status="progress" />;

/** Every state a badge can say, on a box of each size: the badge follows the box, and the art is cut clear around it. */
export const Statuses = () => (
  <Stack direction="column" gap={12}>
    {([16, 20, 24, 28] as const).map((size) => (
      <Stack key={size} direction="row" gap={8}>
        <PluginIcon fallback="package" size={size} status="error" />
        <PluginIcon fallback="package" size={size} status="progress" />
        <PluginIcon fallback="package" size={size} status="attention" />
        <PluginIcon fallback="package" size={size} status="stopped" />
        <PluginIcon fallback="package" size={size} status="info" />
        <PluginIcon fallback="package" size={size} status="healthy" />
        <PluginIcon fallback="package" size={size} status="running" />
      </Stack>
    ))}
  </Stack>
);

/** A tile with a badge: the tint is cut clear around the badge as the glyph is. */
export const TintedWithStatus = () => (
  <Stack direction="row" gap={12}>
    <PluginIcon fallback="package" size={24} tint tone="blue" status="error" />
    <PluginIcon fallback="package" size={28} tint tone="teal" status="progress" />
  </Stack>
);

/** With a label the icon is an image for assistive technology, and says what it stands for; the badge still is not announced. */
export const Labelled = () => (
  <PluginIcon fallback="package" size={24} status="error" label="Plugin, failed to load" />
);
