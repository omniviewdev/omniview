import { ShortcutRecorder } from '@omniviewdev/kit';
import { useState } from 'react';

/** Focus the field and press the keys: the chord shows as keycaps and nothing is saved until Save. A key without a modifier says why it cannot be used. */
export const Record = () => {
  const [saved, setSaved] = useState<string>();
  return (
    <div>
      <ShortcutRecorder label="New shortcut" value={undefined} onCommit={setSaved} />
      <p>{saved === undefined ? 'Nothing saved.' : `Saved ${saved}.`}</p>
    </div>
  );
};

/** The caller owns the conflict rule: Ctrl+T (⌘T on a Mac) is taken here, and Save waits until another chord is pressed. */
export const Conflict = () => (
  <ShortcutRecorder
    label="New shortcut"
    value="Mod+T"
    onCommit={() => undefined}
    validate={(chord) =>
      chord === 'Mod+T' ? '`Ctrl+T` is already used by `New tab`. Choose another.' : undefined
    }
  />
);

/** To find a shortcut, not to set one: every chord pressed is reported at once, with no modifier rule, no validation and no Save. */
export const Find = () => {
  const [found, setFound] = useState<string>();
  return (
    <div>
      <ShortcutRecorder
        label="Find by shortcut"
        mode="find"
        value={undefined}
        onCommit={setFound}
      />
      <p>{found === undefined ? 'Press a chord.' : `Looking for ${found}.`}</p>
    </div>
  );
};
