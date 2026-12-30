// The words of the Uninstall confirm, apart from the page's other words: they are read with the confirm, on first use.

/** What the Uninstall confirm says (ch16 S136), word for word the host's, and TRUE of what the host does (`backend/pkg/plugin/installer.go`; the SDK's `docs/plugins/layout.md`, "What the host reserves"): the plugin's whole directory is removed, with the connection profiles and the credentials the host saved there; the credential-class settings are erased from the host's settings store; the settings the plugin declares stay. There is no option on the host's call, so there is no choice to offer. */
export type UninstallWords = {
  readonly title: string;
  /** The primary button: what the person is doing. */
  readonly confirm: string;
  readonly intro: string;
  readonly sections: ReadonlyArray<{ readonly heading: string; readonly text: string }>;
};

// What the confirm says of the folders a recovery set aside: nothing where there are none, and that they may be there where the host has not said.
function keptSection(kept: readonly string[] | null): UninstallWords['sections'] {
  if (kept === null) {
    return [
      {
        heading: 'Kept files',
        text: 'Omniview has not been able to list the files kept after an interrupted install. Any that are kept for it are deleted too.',
      },
    ];
  }

  return kept.length === 0
    ? []
    : [
        {
          heading: 'Kept files',
          text: `The files kept for it after an interrupted install are deleted too: ${kept.join(', ')}`,
        },
      ];
}

// What runs in the plugin and ends with it: nothing where nothing does, and that something may where the host has not said.
function endsSection(ends: string | null): UninstallWords['sections'] {
  if (ends === null) {
    return [
      {
        heading: 'Running now',
        text: 'Omniview has not been able to say what runs in it. Its terminals and port forwards end too.',
      },
    ];
  }

  return ends === '' ? [] : [{ heading: 'Running now', text: `This ends ${ends}.` }];
}

/** The words of the confirm for a plugin with `tabs` open tabs in the app's windows, what `ends` with it in the host's words (`null` where the host has not said), and the folders `kept` of what a recovery set aside, `null` where the host has not listed them. A plugin that is linked from a source folder is unlinked, and its folder is never touched. */
export function uninstallWords(
  name: string,
  devMode: boolean,
  tabs: number,
  kept: readonly string[] | null = [],
  ends: string | null = '',
): UninstallWords {
  const open =
    tabs === 0
      ? `No tabs of ${name} are open.`
      : `${String(tabs)} open ${tabs === 1 ? 'tab' : 'tabs'} of ${name} will stay open and say it is not installed.`;
  return {
    title: devMode ? `Unlink ${name}?` : `Uninstall ${name}?`,
    confirm: devMode ? 'Unlink' : 'Uninstall',
    intro: devMode
      ? 'Unlinking removes the link and the copied build files. Your source folder is never touched.'
      : `${name} stops and its files are removed.`,
    sections: [
      ...endsSection(ends),
      { heading: 'Open tabs', text: open },
      {
        heading: 'Connection profiles and credentials',
        text: devMode
          ? 'Its saved credentials are erased, so linking it again asks for them.'
          : "Its connection profiles and the credentials it saved are erased and can't come back.",
      },
      {
        heading: 'Settings',
        text: 'The settings it declares are kept, so they come back if you install it again.',
      },
      ...keptSection(kept),
    ],
  };
}
