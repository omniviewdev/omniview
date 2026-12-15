import { Icon, isIconName, type IconSize } from '@omniviewdev/kit';

/**
 * A glyph that `nav.json` names, in a category's header, a breadcrumb, a result of the search or a card. The build checks every name against Kit's registry, but the file
 * and the bundle that reads it are two files: a page left open across a deploy may hold a name its registry has not got. That draws nothing, and does not fail the page.
 */
export function Glyph({ name, size }: { name: string; size?: IconSize | undefined }) {
  return isIconName(name) ? <Icon name={name} size={size} /> : null;
}
