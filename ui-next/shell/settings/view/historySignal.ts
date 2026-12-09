import { graphHistoryFollower, type GraphHistoryFollower } from '@omniviewdev/runtime/api';

// What tells the views of Resource history in Settings that what they show changed: the host's signal, through the window's follower. The views follow every connection's recording and record (`onChange(undefined, …)`), which never carries data, and read again
// what the flags name; none of them asks the host by the clock. The follower is made when the first view follows, so that nothing is asked of the page's globals when this file is loaded.

/** The window's follower of the host's signal, as the views of the settings of the history are given it unless a test gives its own. */
export const hostChanges: GraphHistoryFollower = {
  onChange: (target, listener, options) => graphHistoryFollower().onChange(target, listener, options),
  onLive: (target, listener) => graphHistoryFollower().onLive(target, listener),
};
