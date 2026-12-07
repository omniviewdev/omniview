import type { DataColor } from '../../theme/dataColor';
import { tokenVar } from '../../theme/tokenVar';
import type { GraphPalette } from './engine';
import type { GraphTime } from './types';

/** The value a token has on an element, as the string the theme holds (`#71A1FE`). Empty where no theme is loaded (a test). */
function read(style: CSSStyleDeclaration, token: `var(${string})`): string {
  return style.getPropertyValue(token.slice(4, -1)).trim();
}

/**
 * The colours of the theme the graph is drawn in, for an engine that cannot read a stylesheet: the roles the baseline draws with, resolved on `element`, which follows the theme and density attributes of the document
 * it is in. The canvas colour is the island's, or the inline colour when the graph shows the past.
 */
export function readPalette(element: Element, time: GraphTime): GraphPalette {
  const style = getComputedStyle(element);
  const hue = (ink: `var(${string})`, tint: `var(${string})`) => ({ ink: read(style, ink), tint: read(style, tint) });
  const hues: Record<DataColor, { readonly ink: string; readonly tint: string }> = {
    blue: hue(tokenVar('--ov-link'), tokenVar('--ov-tint-blue')),
    green: hue(tokenVar('--ov-success-fg'), tokenVar('--ov-tint-green')),
    amber: hue(tokenVar('--ov-warning-fg'), tokenVar('--ov-tint-amber')),
    red: hue(tokenVar('--ov-error-fg'), tokenVar('--ov-tint-red')),
    purple: hue(tokenVar('--ov-chart-purple'), tokenVar('--ov-tint-purple')),
    cyan: hue(tokenVar('--ov-chart-teal'), tokenVar('--ov-tint-cyan')),
    gray: hue(tokenVar('--ov-fg-muted'), tokenVar('--ov-tint-gray')),
  };
  return {
    background: read(style, time === 'live' ? tokenVar('--ov-bg-island') : tokenVar('--ov-bg-inline')),
    text: read(style, tokenVar('--ov-fg')),
    textMuted: read(style, tokenVar('--ov-fg-muted')),
    textSecondary: read(style, tokenVar('--ov-fg-secondary')),
    accent: read(style, tokenVar('--ov-accent')),
    ring: read(style, tokenVar('--ov-border-control')),
    edge: read(style, tokenVar('--ov-fg-secondary')),
    edgeWeak: read(style, tokenVar('--ov-border-raised')),
    success: read(style, tokenVar('--ov-success-fg')),
    error: read(style, tokenVar('--ov-error-fg')),
    warning: read(style, tokenVar('--ov-warning-fg')),
    successFill: read(style, tokenVar('--ov-success-bg')),
    errorFill: read(style, tokenVar('--ov-error-bg')),
    warningFill: read(style, tokenVar('--ov-warning-bg')),
    hues,
  };
}
