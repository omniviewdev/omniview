import { DATA_COLOR_ROLES, type DataColor } from '../../theme/dataColor';
import { tokenVar } from '../../theme/tokenVar';
import type { GraphPalette } from './engine';
import type { GraphTime } from './types';

/** The value a token has on an element, as the string the theme holds (`#71A1FE`). Empty where no theme is loaded (a test). */
function read(style: CSSStyleDeclaration, token: `var(${string})`): string {
  return style.getPropertyValue(token.slice(4, -1)).trim();
}

/** The baseline's paint roles, resolved on the engine's element for a renderer that cannot read a stylesheet. */
export function readPalette(element: Element, time: GraphTime): GraphPalette {
  const style = getComputedStyle(element);
  const hue = (color: DataColor, tint: `var(${string})`) => ({ ink: read(style, tokenVar(DATA_COLOR_ROLES[color])), tint: read(style, tint) });
  return {
    background: read(style, time === 'live' ? tokenVar('--ov-graph-canvas') : tokenVar('--ov-graph-canvas-past')),
    text: read(style, tokenVar('--ov-fg')),
    textMuted: read(style, tokenVar('--ov-fg-muted')),
    textSecondary: read(style, tokenVar('--ov-fg-secondary')),
    accent: read(style, tokenVar('--ov-graph-selected')),
    ring: read(style, tokenVar('--ov-graph-ring')),
    edge: read(style, tokenVar('--ov-graph-edge')),
    edgeWeak: read(style, tokenVar('--ov-graph-edge-weak')),
    success: read(style, tokenVar('--ov-status-healthy')),
    error: read(style, tokenVar('--ov-status-error')),
    warning: read(style, tokenVar('--ov-status-attention')),
    successFill: read(style, tokenVar('--ov-status-healthy-tint')),
    errorFill: read(style, tokenVar('--ov-status-error-tint')),
    warningFill: read(style, tokenVar('--ov-status-attention-tint')),
    hues: {
      blue: hue('blue', tokenVar('--ov-tint-blue')),
      green: hue('green', tokenVar('--ov-tint-green')),
      amber: hue('amber', tokenVar('--ov-tint-amber')),
      red: hue('red', tokenVar('--ov-tint-red')),
      purple: hue('purple', tokenVar('--ov-tint-purple')),
      cyan: hue('cyan', tokenVar('--ov-tint-cyan')),
      gray: hue('gray', tokenVar('--ov-tint-gray')),
    },
  };
}
