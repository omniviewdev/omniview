import { describe, expect, it } from 'vitest';

import * as kit from '../packages/kit/src/shared/listen';
import * as runtime from '../packages/omniviewdev-runtime/src/listen';
import * as host from './listen';

type Add = typeof host.addListener;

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

const copies = [
  ['ui-next', host],
  ['kit', kit],
  ['runtime', runtime],
] as const;

describe.each(copies.map(([name, copy]) => [name, copy.addListener] as const))(
  'addListener of %s',
  (_name, add) => {
    it.each(Object.entries(scenarios))('%s', (_case, scenario) => {
      expect(heard(add, scenario)).toEqual(heard(byHand, scenario));
    });
  },
);

describe.each(copies)('telling the listeners of %s', (_name, { tellAll, tellPresent }) => {
  // The first listener removes the second and adds a third while they are told.
  function told(tell: typeof tellAll): string[] {
    const heard: string[] = [];
    const listeners = new Set<(word: string) => void>();
    const second = (word: string) => heard.push(`second ${word}`);
    listeners.add((word) => {
      heard.push(`first ${word}`);
      listeners.delete(second);
      listeners.add((late) => heard.push(`late ${late}`));
    });
    listeners.add(second);
    tell(listeners, 'now');
    return heard;
  }

  it('calls those held when it began, one that was removed meanwhile too', () => {
    expect(told(tellAll)).toEqual(['first now', 'second now']);
  });

  it('leaves out one that was removed meanwhile where only the present are told', () => {
    expect(told(tellPresent)).toEqual(['first now']);
  });
});
