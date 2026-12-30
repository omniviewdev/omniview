import { expect, it } from 'vitest';
import { TOKEN_PREFIX } from '../../../tokens/manifest';
import { readPalette } from './palette';

it('gives engines each status override, even when two roles share their default paint', () => {
  const status = {
    healthy: { ink: '#113311', tint: '#115511' },
    running: { ink: '#223322', tint: '#225522' },
    progress: { ink: '#333333', tint: '#335533' },
    attention: { ink: '#443344', tint: '#445544' },
    error: { ink: '#553355', tint: '#555555' },
    stopped: { ink: '#663366', tint: '#665566' },
    info: { ink: '#773377', tint: '#775577' },
  };
  const element = document.createElement('div');
  element.style.cssText = Object.entries(status)
    .map(
      ([role, { ink, tint }]) =>
        `${TOKEN_PREFIX}status-${role}: ${ink}; ${TOKEN_PREFIX}status-${role}-tint: ${tint};`,
    )
    .join('\n');

  document.body.append(element);
  try {
    expect(readPalette(element, 'live')).toMatchObject({
      status,
      success: status.healthy.ink,
      successFill: status.healthy.tint,
      warning: status.attention.ink,
      warningFill: status.attention.tint,
      error: status.error.ink,
      errorFill: status.error.tint,
    });
  } finally {
    element.remove();
  }
});
