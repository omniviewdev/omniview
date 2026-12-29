import { describe, expect, it } from 'vitest';

import { addListener as kit } from '../packages/kit/src/shared/listen';
import { addListener as runtime } from '../packages/omniviewdev-runtime/src/listen';
import { addListener as host } from './listen';

type Add = typeof host;

// The body every store wrote before, which each copy must behave like.
const byHand: Add = (listeners, listener) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

// Runs a scenario and returns what was called, in order, over two rounds of notification.
function heard(add: Add, scenario: (listeners: Set<() => void>, say: string[], add: Add) => void) {
  const listeners = new Set<() => void>();
  const say: string[] = [];
  scenario(listeners, say, add);
  for (const round of ['first', 'second']) {
    say.push(round);
    try {
      for (const listener of listeners) {
        listener();
      }
    } catch (error) {
      say.push((error as Error).message);
    }
  }

  return say;
}

const scenarios = {
  'one listener added twice, its first removal run': (listeners, say, add) => {
    const one = () => say.push('one');
    const remove = add(listeners, one);
    add(listeners, one);
    remove();
  },
  'unsubscribe during notify': (listeners, say, add) => {
    let removeLater: (() => void) | undefined;
    const removeSelf = add(listeners, () => {
      say.push('one');
      removeSelf();
      removeLater?.();
    });
    removeLater = add(listeners, () => say.push('two'));
    add(listeners, () => say.push('three'));
  },
  'subscribe during notify': (listeners, say, add) => {
    const late = () => say.push('late');
    add(listeners, () => {
      say.push('one');
      add(listeners, late);
    });
  },
  'a listener that throws': (listeners, say, add) => {
    add(listeners, () => {
      throw new Error('broken');
    });
    add(listeners, () => say.push('two'));
  },
  'an old removal run again after the listener was added again': (listeners, say, add) => {
    const one = () => say.push('one');
    const remove = add(listeners, one);
    remove();
    remove();
    add(listeners, one);
    remove();
  },
} satisfies Record<string, Parameters<typeof heard>[1]>;

describe.each([
  ['ui-next', host],
  ['kit', kit],
  ['runtime', runtime],
])('addListener of %s', (_name, add) => {
  it.each(Object.entries(scenarios))('%s', (_case, scenario) => {
    expect(heard(add, scenario)).toEqual(heard(byHand, scenario));
  });
});
