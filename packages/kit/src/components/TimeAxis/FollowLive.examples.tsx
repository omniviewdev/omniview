import { FollowLive } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './TimeAxis.examples.module.css';

/** Pressed, the view stays on now; a click lets go and stays where it is. */
export const Toggle = () => {
  const [following, setFollowing] = useState(true);
  return (
    <div className={styles.row}>
      <FollowLive following={following} onFollowingChange={setFollowing} />
    </div>
  );
};

/** For a place with no room for the words: the glyph alone, with the same name. */
export const IconOnly = () => {
  const [following, setFollowing] = useState(false);
  return (
    <div className={styles.row}>
      <FollowLive following={following} onFollowingChange={setFollowing} iconOnly />
    </div>
  );
};

/** Following is not available: the button stays in place and says why. */
export const Unavailable = () => (
  <div className={styles.row}>
    <FollowLive following={false} onFollowingChange={() => undefined} disabledReason="This connection is not open." />
  </div>
);
