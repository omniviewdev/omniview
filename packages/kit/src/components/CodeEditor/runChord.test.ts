import { describe, expect, it } from 'vitest';
import { runChord } from './runChord';

const MAC =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15';
const WINDOWS =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36';
const LINUX =
  'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36';
const IPHONE =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1';

// The editor binds Command and Enter where its engine says the machine is a Mac, and Control and Enter elsewhere: the engine reads the user agent, and so does this, by the same rule. The text of a control that runs a statement is the key.
describe('runChord', () => {
  it('is Command and Enter on a user agent that names Macintosh, whatever the platform field says', () => {
    expect(runChord({ userAgent: MAC })).toBe('⌘↵');
    expect(runChord({ userAgent: MAC, maxTouchPoints: 5 })).toBe('⌘↵');
  });

  it('is Control and Enter on Windows and on Linux', () => {
    expect(runChord({ userAgent: WINDOWS })).toBe('Ctrl+Enter');
    expect(runChord({ userAgent: LINUX })).toBe('Ctrl+Enter');
  });

  it('is Command and Enter on a touch device that names iPhone or iPad, as the engine takes it for a Mac, and Control and Enter when it has no touch', () => {
    expect(runChord({ userAgent: IPHONE, maxTouchPoints: 5 })).toBe('⌘↵');
    expect(runChord({ userAgent: IPHONE.replace('iPhone', 'iPad'), maxTouchPoints: 5 })).toBe('⌘↵');
    expect(runChord({ userAgent: IPHONE, maxTouchPoints: 0 })).toBe('Ctrl+Enter');
  });

  it('is Control and Enter where the user agent is not known', () => {
    expect(runChord({})).toBe('Ctrl+Enter');
  });
});
