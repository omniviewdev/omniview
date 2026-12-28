import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { contributionV1 as connections } from './entry-connections';
import { useNavigator } from './landing-navigator';
import { allPage, landingPage, settingsPage } from './landing-pages';

// The connections fixture's bundle with a landing (`fixture-f-conn` built with `{ landing: true }`, build.mjs; KL2): everything the connections fixture has, which is what a plugin that declares none is, and the pages the host opens the plugin at when
// no connection is named: the landing and a page of all its connections, both read in no connection. It is a bundle of its own, written only on request, so that no scenario of the seam that opens the connections fixture (rule R4's, Home's, the picker's) sees a plugin
// whose open means anything but what it meant: those scenarios hold the window's own choice, and this one holds the plugin's. Its sidebar has a hook (KL5) that answers a navigator while either page is on screen (`landing-navigator.ts`: the filters the landing reads
// as a parameter, and the plugin's connections, each a leaf that opens it, in a group that starts open), and nothing on a page of a connection, where the skeleton it always had stands. The navigator is another list than that skeleton, and the sidebar is called so (KL7,
// `pluginScope`): its heading and its landmark have words of their own on the pages that are read in no connection.

export const contributionV1 = {
  ...connections,
  sidebar: {
    ...connections.sidebar,
    pluginScope: { title: 'Plugin', label: 'Seam Connections plugin navigation' },
    useNodes: useNavigator,
  },
  pages: { ...connections.pages, landing: landingPage, all: allPage, settings: settingsPage },
  landing: 'landing',
} satisfies ContributionV1;
