import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { category, setting } from '../model/testing';
import type { HostCommit, HostSnapshot } from '../model/types';
import {
  VISUAL_SETTING,
  type VisualCatalog,
  type VisualEngineClient,
  type VisualRule,
  type VisualSettingsClient,
} from '../model/visualRules';
import { heldDrafts } from '../../core/drafts';
import { SettingsWindowShown } from '../context';
import { ResourceVisualSettings } from './ResourceVisualSettings';

// The rule list is drawn from the document as it was read; another window may write before the person presses a button. A press acts on the rule the person saw, wherever it stands now, and on
// nothing when another window changed or deleted it. Invented names (Acme, widgets).

const CATALOG: VisualCatalog = {
  targets: [],
  connections: [],
  folders: [],
  packs: [],
  userIssues: [],
};
const engine: VisualEngineClient = {
  catalog: async () => CATALOG,
  preview: vi.fn(),
  putAsset: vi.fn(),
};

const rule = (id: string, label: string, icon = 'box'): VisualRule => ({
  id,
  label,
  target: { provider: 'acme', type: 'acme:widgets' },
  style: { icon },
});
const documentOf = (revision: number, ...rules: readonly VisualRule[]): string =>
  JSON.stringify({ version: 2, revision, rules });

function hostWith(initial: string) {
  let stored = initial;
  const commits: string[] = [];
  const snapshot = (): HostSnapshot => ({
    categories: {
      resourceVisuals: category('resourceVisuals', 'Resource Visuals', '', 'paintbrush', [
        setting('configuration', 'text', 'Resource visual rules', '', stored),
      ]),
    },
  });
  const client: VisualSettingsClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      const text = values[VISUAL_SETTING];
      if (typeof text === 'string') {
        commits.push(text);
        stored = text;
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: () => () => undefined,
  };
  return {
    client,
    commits,
    elsewhere: (text: string) => {
      stored = text;
    },
  };
}

afterEach(cleanup);

describe('ResourceVisualSettings', () => {
  it('deletes the rule the person pressed, by its id, when another window put a rule before it since the list was drawn', async () => {
    const host = hostWith(documentOf(1, rule('user/a', 'Alpha'), rule('user/b', 'Bravo')));
    render(<ResourceVisualSettings level="h3" settings={host.client} engine={engine} />);
    const remove = await screen.findByRole('button', { name: 'Delete Bravo' });

    host.elsewhere(
      documentOf(2, rule('user/c', 'Charlie'), rule('user/a', 'Alpha'), rule('user/b', 'Bravo')),
    );
    fireEvent.click(remove);
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    const written = JSON.parse(host.commits[0] ?? '') as {
      revision: number;
      rules: ReadonlyArray<{ id: string }>;
    };
    expect(written.revision).toBe(3);
    expect(written.rules.map((stored) => stored.id)).toEqual(['user/c', 'user/a']);
  });

  it('writes nothing for a rule another window changed since the list was drawn, and says so', async () => {
    const host = hostWith(documentOf(1, rule('user/a', 'Alpha')));
    render(<ResourceVisualSettings level="h3" settings={host.client} engine={engine} />);
    const remove = await screen.findByRole('button', { name: 'Delete Alpha' });

    host.elsewhere(documentOf(2, rule('user/a', 'Alpha', 'rocket')));
    fireEvent.click(remove);
    expect(
      await screen.findByText('This rule was changed in another window. Review it and try again.'),
    ).toBeInTheDocument();
    expect(host.commits).toEqual([]);
  });

  // A rule that is being written is asked about before a quit, and closing the Settings window, which hides it, keeps it.
  it('holds a rule that is being written as a draft, and keeps it while its window is hidden', async () => {
    const host = hostWith(documentOf(1));
    const page = (shown: boolean) => (
      <SettingsWindowShown value={shown}>
        <ResourceVisualSettings level="h3" settings={host.client} engine={engine} />
      </SettingsWindowShown>
    );
    const view = render(page(true));
    const held = () => heldDrafts().map((draft) => draft.title);
    const add = await screen.findByRole('button', { name: 'New rule' });
    await waitFor(() => {
      expect(add).not.toHaveAttribute('aria-disabled', 'true');
    });
    fireEvent.click(add);
    expect(held()).toEqual([]);
    fireEvent.change(screen.getByRole('textbox', { name: /Rule name/ }), {
      target: { value: 'Mine' },
    });
    expect(held()).toEqual(['Mine']);

    view.rerender(page(false));
    expect(held()).toEqual(['Mine']);
    view.rerender(page(true));
    expect(screen.getByRole('textbox', { name: /Rule name/ })).toHaveValue('Mine');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(held()).toEqual([]);
  });
});
