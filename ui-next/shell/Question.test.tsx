import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MenuHost, SheetMarkProvider } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { readdirSync, readFileSync } from 'node:fs';
import { join, sep } from 'node:path';
import type { ReactElement } from 'react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { ActionPlace } from '../plugins/host/actions/ActionPlace';
import { QuestionDialog } from '../plugins/host/actions/QuestionDialog';
import type { ActionItemV1 } from '../plugins/host/actions/types';
import { ConnectionQuestion } from '../plugins/host/connections/ConnectionQuestion';
import { createMoves } from '../plugins/host/connections/moves';
import { createQuestions } from '../plugins/host/connections/questions';
import { createConnectionVerbs } from '../plugins/host/connections/verbs';
import { connection, connectionStore, unusedVerbs } from '../plugins/host/home/homeTesting';
import { StopQuestion } from './activity/run/StopQuestion';
import { ConnectionNames } from './connections/connectionName';
import { createPanelStore } from './core/panel';
import { ConnectionPlate, EnvironmentsContext } from './organization/environment';
import type { Environment } from './organization/types';
import type { Operation } from './panel/operations/types';
import { createCloseGuard } from './panel/terminal/closeGuard';
import { ClosePrompt } from './panel/terminal/ClosePrompt';
import { createPasteGuard } from './panel/terminal/pasteGuard';
import { PastePrompt } from './panel/terminal/PastePrompt';
import { closeQuestionOf } from './panel/terminal/state';
import { TERMINAL_TOOL } from './panel/terminal/tool';
import { Question } from './Question';
import { BindSheet } from './credentials-page/BindSheet';
import { ClearChoice } from './settings/view/ClearChoice';

// The rule of a question: before something is changed, deleted or ended the dialog says whether the connection is production. Each question about a connection is drawn here, and the last tests read the sources, so that a new one is noticed.

const quiet = (): undefined => undefined;
const OF = { plugin: 'acme', key: 'q-1' };
const NAMED = { ...OF, name: 'orders' };
const PRODUCTION: Environment = { word: 'Production', production: true };

const target = (id: string): ActionItemV1 => ({
  descriptor: {
    id: 'delete',
    label: 'Delete',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'destructive',
  },
  ref: {
    action: 'delete',
    target: {
      pluginID: 'acme',
      route: { connection: 'q-1' },
      reference: {
        address: { provider: 'acme', authority: 'a', type: 'gadgets', scope: [], id },
        incarnation: '1',
      },
    },
  },
});

const names = () => {
  const made = new ConnectionNames();
  made.learn('acme', 'q-1', 'orders');
  return made;
};

const action = (items: readonly [ActionItemV1, ...ActionItemV1[]]): ReactElement => (
  <QueryClientProvider client={new QueryClient()}>
    <QuestionDialog
      dialog={
        {
          kind: 'question',
          about: { items },
          question: { title: 'Delete gadget a?', label: 'Delete', destructive: true },
          answer: quiet,
          dismiss: quiet,
        } as unknown as Parameters<typeof QuestionDialog>[0]['dialog']
      }
      names={names()}
    />
  </QueryClientProvider>
);

const verb = (which: 'disconnect' | 'remove') => () => {
  const verbs = createConnectionVerbs({
    store: connectionStore([connection('acme', 'q-1', 'orders')]),
    api: unusedVerbs,
    reach: () => ({ tabs: 1, sessions: 0 }),
  });
  void verbs[which]('acme', 'q-1');
  return <ConnectionQuestion questions={verbs.questions} />;
};

const ROW = {
  id: 'r',
  title: 'Drain',
  active: true,
  target: 'orders',
  source: { id: 'other', name: 'Other' },
  on: NAMED,
} as unknown as Operation;

const QUESTIONS: Readonly<Record<string, () => ReactElement>> = {
  'an action on one object': () => action([target('a')]),
  'an action on several': () => action([target('a'), target('b')]),
  'a disconnect': verb('disconnect'),
  'a removal': verb('remove'),
  'a stop of a run': () => (
    <StopQuestion
      row={ROW}
      ended={false}
      operations={{ askStop: async () => false, cancel: async () => 'done' as never }}
      onClose={quiet}
    />
  ),
  'the end of a terminal': () => {
    const store = createPanelStore();
    store.registerTool(TERMINAL_TOOL);
    const opened = store.openSession({
      tool: TERMINAL_TOOL.id,
      plugin: 'acme',
      title: 'web-1',
      scope: 'orders',
      state: 'running',
    });
    const guard = createCloseGuard({
      questionOf: () => closeQuestionOf({ state: 'running' }),
      nameOf: () => 'web-1 · orders',
      whereOf: () => OF,
    });
    guard.guard(store).closeSession(opened.status === 'refused' ? '' : opened.id);
    return <ClosePrompt guard={guard} />;
  },
  'a paste into a terminal': () => {
    const guard = createPasteGuard();
    guard.ask({ text: 'a\nb', name: 'web-1 · orders', of: OF, send: quiet });
    return <PastePrompt guard={guard} />;
  },
  'a clearing of its history': () => (
    <ClearChoice
      kind="clear"
      connection={{ key: 'q', name: 'orders', id: 'q-1', gone: false }}
      plugin="acme"
      histories={1}
      begun={false}
      shared={[]}
      saving={false}
      error={undefined}
      onConfirm={quiet}
      onCancel={quiet}
    />
  ),
  'a clearing of its credential': () => (
    <BindSheet
      mode={{
        kind: 'clear',
        plugin: 'acme',
        meta: 'orders',
        use: { connection: 'q-1', slot: 's', slotTitle: 'Deploy', name: 'orders', connected: true },
        current: undefined,
      }}
      rows={[]}
      connectionsOf={() => []}
      store={{} as Parameters<typeof BindSheet>[0]['store']}
      onClose={quiet}
    />
  ),
  'any other question': () => (
    <Question of={NAMED} title="Reset" confirmLabel="Reset" onConfirm={quiet} onCancel={quiet} />
  ),
};

const show = async (asked: ReactElement, environment: Environment | undefined = PRODUCTION) => {
  render(
    <EnvironmentsContext
      value={{
        of: (plugin, key) => (plugin === 'acme' && key === 'q-1' ? environment : undefined),
        follow: () => quiet,
      }}
    >
      <MenuHost>{asked}</MenuHost>
    </EnvironmentsContext>,
  );
  await act(async () => Promise.resolve());
  return waitFor(() => screen.queryByRole('alertdialog') ?? screen.getByRole('dialog'));
};

const plates = (root: ParentNode) =>
  [...root.querySelectorAll('[data-shell-part="plate"]')].map((plate) => plate.textContent);

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.open = true;
  };
});
afterEach(cleanup);

describe('a question about a connection', () => {
  it.each(Object.entries(QUESTIONS))('%s says that it is production', async (_name, asked) => {
    const dialog = await show(asked());
    expect(plates(dialog)).toEqual(['Production']);
    expect(dialog, 'it is heard with the question').toHaveAccessibleDescription(/Production/);
  });

  it.each(Object.entries(QUESTIONS))('%s says that it is not known', async (_name, asked) => {
    const unknown = { word: 'Not known here', doubt: 'unread' } as const;
    expect(plates(await show(asked(), unknown))).toEqual(['Not known here']);
  });

  it.each([
    [
      { word: 'Production', production: true, doubt: 'replaced' },
      'Production? May be another system now',
    ],
    [
      { word: 'Staging', production: false, doubt: 'replaced' },
      'Staging? May be another system now',
    ],
    [{ word: 'Staging', production: false, doubt: 'unread' }, 'Staging? Cannot be read now'],
  ] as const)('says a doubt in words: %j', async (environment, said) => {
    const dialog = await show(QUESTIONS['any other question'](), environment);
    expect(dialog).toHaveTextContent(said);
    cleanup();
    expect(await show(QUESTIONS['an action on one object'](), environment)).toHaveTextContent(said);
  });

  it('says a long word whole on its plate, for two that begin alike look the same where it is cut', async () => {
    const word = 'customer-facing-cluster…';
    const whole = 'customer-facing-cluster-production';
    const dialog = await show(QUESTIONS['any other question'](), { word, whole });
    expect(plates(dialog)).toEqual([whole]);
    expect(dialog.querySelector('[data-shell-part="plate"]')).toHaveAttribute('data-whole');
    expect(dialog).toHaveAccessibleDescription(new RegExp(whole, 'u'));
    cleanup();
    const doubted = { word, whole, doubt: 'unread' } as const;
    expect(await show(QUESTIONS['an action on one object'](), doubted)).toHaveTextContent(
      `${whole}? Cannot be read now`,
    );
  });

  it('says of a run that names no connection that it is not known, and nothing of work of the app', async () => {
    const asked = (row: Partial<Operation>) => (
      <StopQuestion
        row={{ ...ROW, on: undefined, ...row }}
        ended={false}
        operations={{ askStop: async () => false, cancel: async () => 'done' as never }}
        onClose={quiet}
      />
    );
    expect(plates(await show(asked({})))).toEqual(['Not known here']);
    cleanup();
    const own = { id: 'omniview', name: 'Omniview', isHost: true } as const;
    expect(plates(await show(asked({ source: own })))).toEqual([]);
  });

  it('says nothing of one that nobody marked, or that is not production', async () => {
    const dialog = await show(QUESTIONS['any other question'](), {
      word: 'Staging',
      production: false,
    });
    expect(plates(dialog)).toEqual([]);
    expect(dialog).toHaveTextContent('orders');
  });

  it('says it once over a page that marks its dialogs, and not in a question of none', async () => {
    const marked = (asked: ReactElement) => (
      <SheetMarkProvider mark={<ConnectionPlate of={OF} />}>{asked}</SheetMarkProvider>
    );
    expect(plates(await show(marked(QUESTIONS['any other question']())))).toEqual(['Production']);
    cleanup();
    expect(
      plates(
        await show(
          marked(
            <Question
              of="draft"
              title="Discard"
              confirmLabel="Discard"
              onConfirm={quiet}
              onCancel={quiet}
            />,
          ),
        ),
      ),
    ).toEqual([]);
  });

  it('says it once where an action has several targets and in every dialog of a run', () => {
    render(
      <EnvironmentsContext value={{ of: () => PRODUCTION, follow: () => quiet }}>
        <QueryClientProvider client={new QueryClient()}>
          <ActionPlace items={[target('a'), target('b')]} names={names()} />
        </QueryClientProvider>
      </EnvironmentsContext>,
    );
    expect(plates(document.body)).toEqual(['Production']);
  });

  it('asks the question of a moved connection with its environment', async () => {
    const questions = createQuestions();
    const entry = { ...connection('acme', 'q-1', 'orders', 'disconnected'), moved: 'https://a' };
    const moves = createMoves(
      async () => undefined,
      async () => ({ status: 'connected' }),
      async () => undefined,
      () => [entry],
      quiet,
    );
    void moves.ask(questions, entry);
    expect(plates(await show(<ConnectionQuestion questions={questions} />))).toEqual([
      'Production',
    ]);
  });
});

/** The files that take a dialog of the kit, or the browser's own, and why each needs no `Question` and no `ConnectionSheet`. */
const BY_THEMSELVES: Readonly<Record<string, string>> = {
  'plugins/loader/shared.ts': 'lends the kit to the plugins, whose pages mark their dialogs',
  'shell/Question.tsx': 'it is the part that says it',
  'shell/organization/environment.tsx': 'it is the part that says it',
  'consent/ActionConfirm.tsx': 'the host sends the word with the question',
  'consent/EndOperations.tsx': 'the host sends the word with the question',
  'plugins/host/actions/QuestionDialog.tsx': 'the place of an action has it',
  'plugins/host/actions/ActionPlace.tsx': 'the place of an action has it',
  'shell/panel/terminal/ClosePrompt.tsx': 'beside the name of the terminal',
  'shell/panel/terminal/PastePrompt.tsx': 'beside the name of the terminal',
  'plugins/host/actions/ActionDialogs.tsx': 'says that an action was not started, and starts none',
  'plugins/host/organization/CardSheet.tsx': 'edits the environment itself',
  'plugins/host/schemaPages/edit.tsx': 'over the page of the object, which marks it',
  'plugins/host/schemaPages/editor.tsx': 'over the page of the object, which marks it',
  'plugins/host/actions/SchemeBar.tsx': 'names a scheme of shortcuts',
  'plugins/host/actions/ShortcutDialog.tsx': 'takes a shortcut',
  'plugins/host/organization/FolderPanel.tsx': 'a folder of Home',
  'plugins/host/organization/FolderSheet.tsx': 'a folder of Home',
  'graph/view/Legend.tsx': 'only reads',
  'shell/consent/ConsentSheet.tsx': 'what this app may send home',
  'shell/credentials-page/EntrySheet.tsx': 'saves a credential, which it binds to nothing',
  'shell/credentials-page/IssuedSheet.tsx': 'saves a credential, which it binds to nothing',
  'shell/credentials-page/Revocations.tsx': 'only reads',
  'shell/palette/PaletteSurface.tsx': 'the search',
  'shell/plugins-page/ConfirmUninstall.tsx': 'removes a plugin; the host asks about what runs',
  'shell/plugins-page/ReleasePanels.tsx': 'the releases of a plugin',
  'shell/report/view/Attachments.tsx': 'a report to the makers',
  'shell/report/view/ImageEditor.tsx': 'a report to the makers',
  'shell/report/view/PreviewSheet.tsx': 'a report to the makers',
  'shell/report/view/Review.tsx': 'a report to the makers',
  'shell/settings/themes/CustomizeThemes.tsx': 'the look of this app',
  'shell/settings/view/PrivacySettings.tsx': 'what this app may send home',
  'shell/settings/view/SentLedger.tsx': 'only reads',
  'shell/settings/view/Surface.tsx': 'the settings; each question in them says it',
  'shell/updates/UpdatesDialog.tsx': 'an update of this app',
  'shell/whats-new/parts.tsx': 'only reads',
};

const ROOT = join(import.meta.dirname, '..');
const sources = readdirSync(ROOT, { recursive: true, encoding: 'utf8' })
  .map((name) => name.split(sep).join('/'))
  .filter((name) => /\.tsx?$/.test(name) && !/\.test\.|\.examples\.|(^|\/)probes\//.test(name))
  .map((name) => [name, readFileSync(join(ROOT, name), 'utf8')] as const);

/** A dialog of the kit by whatever name it is taken under, the kit as a whole or on demand, and a dialog made by hand. */
export const takesADialog = (text: string): boolean =>
  /<dialog\b|(?<!\[)role="alertdialog"|\bimport\(\s*['"]@omniviewdev\/kit['"]/.test(text) ||
  [
    ...text
      .replace(/^\s*\/\/.*$|\/\*[\s\S]*?\*\//gm, '')
      .matchAll(/(?:import|export)\s+(?!type\b)([^;'"]*?)\s+from\s+['"]@omniviewdev\/kit['"]/g),
  ].some(([, names = '']) => /\b(?:ConfirmDialog|Sheet)\b|\*/.test(names));

describe('a new dialog', () => {
  it('is noticed by whatever name it has', () => {
    for (const text of [
      "import { ConfirmDialog } from '@omniviewdev/kit';",
      "import { Button, ConfirmDialog as Ask } from '@omniviewdev/kit';",
      "import {\n  Sheet as Panel,\n  Text,\n} from '@omniviewdev/kit';",
      "import * as kit from '@omniviewdev/kit';",
      "export { Sheet } from '@omniviewdev/kit';",
      'return <dialog ref={ref}>',
      "const { Sheet } = await import('@omniviewdev/kit');",
      "import {\n  // it's the dialog\n  Sheet,\n} from '@omniviewdev/kit';",
    ]) {
      expect(takesADialog(text), text).toBe(true);
    }

    expect(
      takesADialog("import { SheetMarkProvider, type SheetProps } from '@omniviewdev/kit';"),
    ).toBe(false);
  });

  it('asks with Question or ConnectionSheet, which say the connection, or says here why not', () => {
    expect(sources.flatMap(([name, text]) => (takesADialog(text) ? [name] : [])).sort()).toEqual(
      Object.keys(BY_THEMSELVES).sort(),
    );
  });
});
