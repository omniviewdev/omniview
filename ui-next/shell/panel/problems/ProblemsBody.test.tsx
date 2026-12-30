import { MenuHost } from '@omniviewdev/kit';
import type * as Kit from '@omniviewdev/kit';
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
  type RenderResult,
} from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { Profiler, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { OpenSubject } from '../subject';
import { createProblems, type FakeProblems } from './testing';
import { ProblemsBody } from './ProblemsBody';
import { PROBLEMS_EMPTY_ICON } from './tool';
import type { Condition, Problems } from './types';

// The body of the Problems tool (ch16 S121): the conditions that are true now as the kit's table (a status, the source, the target, and the button that opens the row's subject), or the panel's empty state while none is. jsdom
// lays nothing out, so the table's region gets the size a browser would give it and rows are in view; what the table does with real widths, and how a long word is cut, is the probe's. The tests are plugin-agnostic: invented names.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// The columns the body hands to the kit's table, as the table gets them: the kit's DataView is wrapped to keep hold of them, and delegates to the real one. The table renders a row by calling its columns' cells, so a test that
// watches those calls (`watchCells`) counts the rows that rendered, whatever the React Compiler did to the content of a cell.
const held = vi.hoisted(() => ({ columns: [] as ReadonlyArray<Kit.DataTableColumn<Condition>> }));

vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    DataView: (props: Parameters<typeof kit.DataView>[0]) => {
      if (props.table !== undefined) {
        held.columns = props.table.columns;
      }

      return kit.DataView(props);
    },
  };
});

const condition = (key: string, over: Partial<Condition> = {}): Condition => ({
  key,
  severity: 'error',
  label: `Label ${key}`,
  title: `Alpha Cloud: the sentence of ${key}.`,
  source: { id: 'alpha', name: 'Alpha Cloud' },
  target: `item ${key}`,
  subject: { kind: 'plugin', plugin: 'alpha' },
  ...over,
});

/** The same condition as a producer builds it again on its next `set`: equal in every member, every nested object new. */
const again = (value: Condition): Condition => ({
  ...value,
  source: { ...value.source },
  subject: value.subject === undefined ? undefined : { ...value.subject },
});

/** An error that has a page, a warning about a connection, and an info with neither a target nor a page: the three shapes a row can have. */
const ERROR = condition('e', {
  label: 'Did not start',
  title: "Alpha Cloud: The plugin could not start, so its pages can't load data.",
  target: 'Alpha Cloud',
});
const WARNING = condition('w', {
  severity: 'warning',
  label: 'Needs sign-in',
  title: 'north: The connection needs you to sign in.',
  source: { id: 'beta', name: 'Beta Cloud' },
  target: 'north',
  subject: { kind: 'connection', plugin: 'beta', connection: 'c-1' },
});
const INFO = condition('i', {
  severity: 'info',
  label: 'Update available',
  title: 'Alpha Cloud: A newer version is available.',
  target: undefined,
  subject: undefined,
});

type Mounted = {
  readonly problems: FakeProblems;
  readonly open: OpenSubject;
  /** The phase of each commit of the body since the list was last emptied (`commits.length = 0`): `update` is a commit that the model's change asked for, `nested-update` one that a layout effect asked for. */
  readonly commits: string[];
  readonly view: RenderResult;
  readonly user: UserEvent;
  /** The same body with another `open`. */
  readonly give: (next: OpenSubject) => void;
};

function mount(
  initial: readonly Condition[] = [],
  open: OpenSubject = vi.fn(),
  problems: FakeProblems = createProblems(),
): Mounted {
  if (initial.length > 0) {
    problems.say('p', initial);
  }

  const commits: string[] = [];
  const ui = (given: OpenSubject) => (
    <Profiler
      id="problems"
      onRender={(_id, phase) => {
        commits.push(phase);
      }}
    >
      <ProblemsBody details={() => null} problems={problems} open={given} />
    </Profiler>
  );
  const view = render(ui(open));
  return {
    problems,
    open,
    commits,
    view,
    user: userEvent.setup(),
    give: (next) => {
      view.rerender(ui(next));
    },
  };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const rows = (): HTMLElement[] => within(screen.getByRole('grid')).getAllByRole('row').slice(1);
const cellsOf = (row: HTMLElement): HTMLElement[] => within(row).getAllByRole('cell');
const footer = (container: HTMLElement): string | undefined =>
  container.querySelector('[data-ov-part="footer"]')?.textContent;
/** The word the Condition cell draws, and the role the kit's status gives it. */
const statusOf = (
  cell: HTMLElement,
): { readonly word: string | null | undefined; readonly role: string | null | undefined } => {
  const status = cell.querySelector('[data-ov-role]');
  return { word: status?.textContent, role: status?.getAttribute('data-ov-role') };
};

/** Watches the cells of the table's columns from now on: how many times they were called for each row, by the key of the row. The table calls the cells of a row when it renders it, and not otherwise. */
function watchCells(): Map<string, number> {
  const calls = new Map<string, number>();
  for (const column of held.columns) {
    const cell = column.cell;
    vi.spyOn(column, 'cell').mockImplementation((row): ReactNode => {
      calls.set(row.key, (calls.get(row.key) ?? 0) + 1);
      return cell(row);
    });
  }

  return calls;
}

describe('problem fixes', () => {
  let popoverRule: HTMLStyleElement;

  beforeAll(() => {
    // jsdom's Popover API stand-in marks an open element but doesn't make it visible.
    popoverRule = document.createElement('style');
    popoverRule.textContent = '[popover][data-test-popover-open] { display: block !important; }';
    document.head.append(popoverRule);
  });

  afterAll(() => {
    popoverRule.remove();
  });

  it('runs a fix by its own command without navigating through Open or the row', async () => {
    const run = vi.fn();
    const { user, open } = mount([{ ...ERROR, fixes: [{ label: 'Restart device', run }] }]);
    await user.click(screen.getByRole('button', { name: 'Restart device' }));
    expect(run).toHaveBeenCalledTimes(1);
    expect(open).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Open Alpha Cloud' }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(run).toHaveBeenCalledTimes(1);
  });

  it('keeps the menu open when the selected problem’s fixes are unchanged', async () => {
    const problems = createProblems();
    const restart = vi.fn();
    const diagnose = vi.fn();
    const open = vi.fn();
    const fixes = [
      { label: 'Restart device', run: restart },
      { label: 'Diagnose device', run: diagnose },
    ];
    problems.say('test', [{ ...ERROR, fixes }]);
    render(
      <MenuHost>
        <ProblemsBody details={() => null} problems={problems} open={open} />
      </MenuHost>,
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Fix Did not start' }));
    const menu = within(await screen.findByRole('menu', { name: 'Fix Did not start' }));

    act(() => {
      problems.say('unrelated', [INFO]);
    });
    expect(menu.getByRole('menuitem', { name: 'Diagnose device' })).toBeInTheDocument();
    act(() => {
      problems.say('test', [
        {
          ...ERROR,
          title: 'The problem was described differently.',
          fixes: fixes.map((fix) => ({ ...fix })),
        },
      ]);
    });
    await user.click(menu.getByRole('menuitem', { name: 'Diagnose device' }));
    expect(diagnose).toHaveBeenCalledOnce();
    expect(restart).not.toHaveBeenCalled();
    expect(open).not.toHaveBeenCalled();
  });

  it('dismisses the open menu when its problem loses a fix', async () => {
    const problems = createProblems();
    const restart = vi.fn();
    const first = { label: 'Restart device', run: restart };
    problems.say('test', [
      { ...ERROR, fixes: [first, { label: 'Diagnose device', run: vi.fn() }] },
    ]);
    render(
      <MenuHost>
        <ProblemsBody details={() => null} problems={problems} open={vi.fn()} />
      </MenuHost>,
    );
    const trigger = screen.getByRole('button', { name: 'Fix Did not start' });
    act(() => {
      trigger.focus();
    });
    await userEvent.setup().keyboard('{Enter}');
    const menu = within(await screen.findByRole('menu', { name: 'Fix Did not start' }));
    expect(menu.getByRole('menuitem', { name: 'Diagnose device' })).toBeInTheDocument();

    act(() => {
      problems.say('test', [{ ...ERROR, fixes: [first] }]);
    });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restart device' })).toBeInTheDocument();
    expect(restart).not.toHaveBeenCalled();
  });

  it('explains an unavailable fix and keeps Open available', async () => {
    const run = vi.fn();
    const { user, open } = mount([
      {
        ...ERROR,
        fixes: [{ label: 'Restart device', disabledReason: 'The device state is unknown.', run }],
      },
    ]);
    const fix = screen.getByRole('button', { name: 'Restart device' });
    expect(fix).toHaveAccessibleDescription('The device state is unknown.');
    await user.click(fix);
    await user.click(screen.getByRole('button', { name: 'Open Alpha Cloud' }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(run).not.toHaveBeenCalled();
  });
});

describe('with no row while the checks have not first answered', () => {
  it('says that it checks, and not that there is nothing', () => {
    const problems = createProblems();
    problems.answer({ checking: 'Checking' });
    mount([], vi.fn(), problems);
    expect(screen.getByText('Checking')).toBeInTheDocument();
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    act(() => {
      problems.answer({ checking: undefined });
    });
    expect(screen.getByText('No problems found')).toBeInTheDocument();
    expect(screen.queryByText('Checking')).not.toBeInTheDocument();
  });
});

describe('a problem of one of several connections', () => {
  const NAMED = condition('n', {
    target: 'web-1',
    connection: 'production',
    finding: { plugin: 'alpha', connection: 'c-1', id: 'n' },
  });

  it('names the connection in the row and in what its buttons are called', () => {
    mount([NAMED]);
    expect(screen.getByRole('columnheader', { name: 'Connection' })).toBeInTheDocument();
    const row = screen.getByRole('row', { name: /web-1/ });
    expect(row).toHaveTextContent('production');
    expect(
      within(row).getByRole('button', { name: 'Open web-1 (production)' }),
    ).toBeInTheDocument();
    expect(
      within(row).getByRole('button', { name: 'Details of Label n (web-1, production)' }),
    ).toBeInTheDocument();
  });

  it('has no column of connections while no row names one, and does not say a name twice where the row is about the connection', () => {
    mount([WARNING]);
    expect(screen.queryByRole('columnheader', { name: 'Connection' })).not.toBeInTheDocument();
    cleanup();
    mount([condition('c', { target: 'north', connection: 'north' })]);
    expect(screen.getByRole('button', { name: 'Open north' })).toBeInTheDocument();
  });

  it('draws the tile of the connection of a row that goes nowhere', () => {
    mount([
      condition('c', {
        target: 'web \u00b7 2 Widgets',
        connection: 'north',
        connectionOf: { plugin: 'beta', key: 'c-1' },
        subject: undefined,
      }),
    ]);
    const cell = screen.getByText('north').parentElement;
    expect(cell?.querySelector('[data-ov-part="avatar"]')).not.toBeNull();
  });
});

describe('with no condition', () => {
  /** The panel's empty state, under the search field, which stays. */
  const empty = (): HTMLElement =>
    screen.getByText('No problems found').closest<HTMLElement>('[role="status"]')!;

  it("says that none was found, as the panel's polite status, and claims no health: what no check reports is not known", () => {
    mount();
    const status = empty();
    expect(screen.getByRole('searchbox')).toBeInTheDocument();
    expect(status.textContent).toBe('No problems found');
  });

  it('draws the glyph the tool names for it', () => {
    mount();
    expect(empty().querySelector('[data-ov-glyph]')).toHaveAttribute(
      'data-ov-glyph',
      PROBLEMS_EMPTY_ICON,
    );
  });

  it('draws only the empty state: no table, no scroll region and no footer', () => {
    const { view } = mount();
    expect(empty()).toBeInTheDocument();
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Problems' })).not.toBeInTheDocument();
    expect(footer(view.container)).toBeUndefined();
  });

  it('gives way to the table as soon as a condition is true, and comes back as soon as the last one stops being true', () => {
    const { problems } = mount();
    act(() => {
      problems.say('p', [ERROR]);
    });
    expect(rows()).toHaveLength(1);
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    act(() => {
      problems.say('p', []);
    });
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(screen.getByText('No problems found')).toBeInTheDocument();
  });
});

describe('the rows', () => {
  it("lists each condition in the model's order: its word, its source and its target", () => {
    mount([INFO, ERROR, WARNING]);
    expect(
      rows().map((row) => [
        statusOf(cellsOf(row)[0]).word,
        cellsOf(row)[1]?.textContent,
        cellsOf(row)[2]?.textContent,
      ]),
    ).toEqual([
      ['Did not start', 'Alpha Cloud', 'Alpha Cloud'],
      ['Needs sign-in', 'Beta Cloud', 'north'],
      ['Update available', 'Alpha Cloud', '—'],
    ]);
  });

  it("draws the condition as the kit's status of its severity: an error, a warning that needs a look, an info", () => {
    mount([INFO, ERROR, WARNING]);
    expect(rows().map((row) => statusOf(cellsOf(row)[0]).role)).toEqual([
      'error',
      'attention',
      'info',
    ]);
  });

  it('puts the full sentence in the tooltip of the Condition cell, and in the cell for a screen reader', () => {
    mount([ERROR]);
    const cell = cellsOf(rows()[0])[0];
    expect(cell.querySelector('[data-ov-tip]')).toHaveAttribute('data-ov-tip', ERROR.title);
    expect(within(cell).getByText(ERROR.title)).toBeInTheDocument();
  });

  it('does not say a word twice to a screen reader: a sentence that is the word has no second copy', () => {
    const same = condition('s', { label: 'Disk almost full', title: 'Disk almost full' });
    mount([same]);
    const cell = cellsOf(rows()[0])[0];
    expect(within(cell).getAllByText('Disk almost full')).toHaveLength(1);
    expect(cell.querySelector('[data-ov-tip]')).toHaveAttribute('data-ov-tip', 'Disk almost full');
  });

  it('draws a missing target as the muted dash named No target, not as a word', () => {
    mount([INFO]);
    const target = cellsOf(rows()[0])[2];
    expect(within(target).getByRole('img', { name: 'No target' })).toBeInTheDocument();
    expect(target.textContent).toBe('—');
  });

  it('draws the source and the target in a box that tells the tooltip when it cuts them: the host shows the full name only while it is cut', () => {
    mount([ERROR]);
    const [, source, target] = cellsOf(rows()[0]);
    expect(source?.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
    expect(target?.querySelector('[data-ov-clip]')?.textContent).toBe('Alpha Cloud');
  });

  it("draws the connection's tile before the target of a row about a connection, and none before that of a row about a plugin: the Source says which plugin", () => {
    mount([ERROR, WARNING]);
    const [plugin, connection] = rows().map((row) => cellsOf(row)[2]);
    expect(plugin?.querySelector('[data-ov-part="avatar"]')).toBeNull();
    expect(connection?.querySelector('[data-ov-part="avatar"]')).not.toBeNull();
    expect(connection?.querySelector('[data-ov-clip]')?.textContent).toBe('north');
  });

  it('names its columns Condition, Source, Target and Actions (that one is read and not drawn), with no Since and nothing to sort by', () => {
    mount([ERROR]);
    const table = screen.getByRole('grid');
    expect(
      within(table)
        .getAllByRole('columnheader')
        .map((header) => header.textContent),
    ).toEqual(['Condition', 'Source', 'Target', 'Actions']);
    expect(within(table).queryByText('Since')).not.toBeInTheDocument();
    expect(within(table.querySelector('thead') as HTMLElement).queryAllByRole('button')).toEqual(
      [],
    );
  });

  it('is the table named Problems, of one-line rows', () => {
    mount([ERROR]);
    expect(screen.getByRole('region', { name: 'Problems' })).toHaveAttribute('data-ov-lines', '1');
  });

  it('counts the problems in the footer: 3 problems, 1 problem', () => {
    const { view, problems } = mount([INFO, ERROR, WARNING]);
    expect(footer(view.container)).toBe('3 problems');
    act(() => {
      problems.say('p', [ERROR]);
    });
    expect(footer(view.container)).toBe('1 problem');
  });

  it('follows the model: a condition that comes is a row, one that goes is no row, and the more severe is first', () => {
    const { problems } = mount([WARNING, INFO]);
    expect(rows().map((row) => statusOf(cellsOf(row)[0]).word)).toEqual([
      'Needs sign-in',
      'Update available',
    ]);
    act(() => {
      problems.say('p', [WARNING, INFO, ERROR]);
    });
    expect(rows().map((row) => statusOf(cellsOf(row)[0]).word)).toEqual([
      'Did not start',
      'Needs sign-in',
      'Update available',
    ]);
    act(() => {
      problems.say('p', [ERROR, INFO]);
    });
    expect(rows().map((row) => statusOf(cellsOf(row)[0]).word)).toEqual([
      'Did not start',
      'Update available',
    ]);
  });

  it("has its search and no toolbar or inspector yet: its only buttons are the rows'", () => {
    mount([INFO, ERROR, WARNING]);
    expect(screen.getAllByRole('button')).toHaveLength(3);
    expect(screen.getByRole('searchbox', { name: 'Search problems' })).toBeInTheDocument();
    for (const role of ['toolbar', 'combobox', 'radiogroup', 'dialog', 'tablist']) {
      expect(screen.queryByRole(role), role).not.toBeInTheDocument();
    }
  });
});

describe('searching the list', () => {
  it('sends the text as it is typed and draws why the host would not run it', async () => {
    const { problems, user } = mount([ERROR]);
    await user.type(screen.getByRole('searchbox'), 'kind:x');
    expect(problems.searched.at(-1)).toBe('kind:x');
    act(() => {
      problems.answer({ refusal: 'Unknown key "kind".' });
    });
    expect(screen.getByText('Unknown key "kind".')).toHaveAttribute('role', 'status');
  });

  it('adds a facet of what matches to the search when its chip is pressed', async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.answer({ severities: [{ value: 'error', count: 1 }] });
    });
    const chip = screen.getByRole('button', { name: 'error 1' });
    expect(chip).toHaveAttribute('aria-pressed', 'false');
    await user.click(chip);
    // What is not listed while nothing is searched is not listed by narrowing either: the chip's count stays true.
    expect(problems.searched.at(-1)).toBe('-is:snoozed -is:suppressed -is:note severity:error');
    expect(chip).toHaveAttribute('aria-pressed', 'true');
    await user.click(chip);
    expect(problems.searched.at(-1)).toBe('');
    expect(screen.getByRole('searchbox')).toHaveValue('');
  });

  it("takes a chip's term out of a search that a person typed, and quotes a value with a space", async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.answer({
        query: 'north',
        answered: 'north',
        categories: [{ value: 'Disk space', count: 1 }],
      });
    });
    await user.click(screen.getByRole('button', { name: 'Disk space 1' }));
    expect(problems.searched.at(-1)).toBe('north category:"Disk space"');
    await user.click(screen.getByRole('button', { name: 'Disk space 1' }));
    expect(problems.searched.at(-1)).toBe('north');
  });

  it('draws nothing before the first answer', () => {
    const { problems } = mount();
    act(() => {
      problems.answer({ loaded: false });
    });
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument();
  });

  it('says nothing matches only where the search matched nothing, also not evaluated', () => {
    const { problems } = mount([]);
    act(() => {
      problems.answer({
        query: 'severity:info',
        answered: 'severity:info',
        unsure: [INFO],
        unsureTotal: 1,
        total: 1,
      });
    });
    expect(screen.queryByText('No problem matches')).not.toBeInTheDocument();
  });

  it('keeps the field, and says nothing of emptiness, until the host answered the search that is shown', async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.say('p', []);
      problems.answer({ query: 'zz', answered: 'zz' });
    });
    expect(screen.getByText('No problem matches')).toBeInTheDocument();
    const field = screen.getByRole('searchbox');
    await user.click(field);

    act(() => {
      problems.answer({ query: '', answered: 'zz' });
    });
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    expect(screen.queryByText('No problem matches')).not.toBeInTheDocument();
    expect(field).toHaveFocus();

    act(() => {
      problems.answer({ answered: '' });
    });
    expect(screen.getByText('No problems found')).toBeInTheDocument();
    expect(field).toHaveFocus();
  });

  it('says how many of all that is open match the search', () => {
    const { problems } = mount([ERROR, WARNING, INFO]);
    act(() => {
      problems.answer({ query: 'north', answered: 'north', rows: [ERROR], total: 1, open: 3 });
    });
    expect(footer(document.body)).toBe('1 of 3 problems');
  });

  it('counts alone what a search finds beside the open ones', () => {
    const { problems } = mount([ERROR, WARNING]);
    act(() => {
      problems.answer({
        query: 'is:snoozed',
        answered: 'is:snoozed',
        rows: [{ ...INFO, state: 'snoozed' }],
        total: 1,
        putAway: 1,
        open: 2,
      });
    });
    expect(footer(document.body)).toBe('1 problem');
    // Some of a folded row were put away, and the row is open for the others.
    act(() => {
      problems.answer({
        query: 'north',
        answered: 'north',
        rows: [
          { ...ERROR, group: { id: 'g', count: 5, owner: 'web', things: 'items', open: false } },
        ],
        total: 5,
        putAway: 3,
        open: 2,
      });
    });
    expect(footer(document.body)).toBe('5 problems');
  });

  it('counts in the footer what was evaluated, and in the group all that was not', () => {
    const { problems } = mount([ERROR]);
    act(() => {
      problems.answer({ unsure: [INFO], unsureTotal: 40, total: 641 });
    });
    expect(footer(document.body)).toBe('1 of 601 problems');
    expect(screen.getByText("Couldn't evaluate (1 of 40)")).toBeInTheDocument();
  });

  it('says that the last read failed while the old rows are shown, and reads again when asked', async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.answer({ failed: true });
    });
    expect(screen.getByText("Couldn't read the list of problems")).toBeInTheDocument();
    expect(rows()).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(problems.retried()).toBe(1);
  });

  it('offers to read again a list that was never read', async () => {
    const { problems, user } = mount();
    act(() => {
      problems.answer({ failed: true, loaded: false });
    });
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(problems.retried()).toBe(1);
  });

  it('says how many problems the host left out', () => {
    const { problems } = mount([ERROR]);
    act(() => {
      problems.answer({ leftOut: 12 });
    });
    expect(
      screen.getByText('12 more problems are not listed: the list is full.'),
    ).toBeInTheDocument();
  });

  it('never says there is no problem of a list it could not read', () => {
    const { problems } = mount();
    act(() => {
      problems.answer({ failed: true });
    });
    expect(screen.queryByText('No problems found')).not.toBeInTheDocument();
    expect(screen.getByText("Couldn't read the list of problems")).toBeInTheDocument();
  });

  it('lists what could not be evaluated apart, each with the way to its page', () => {
    const { problems, open } = mount([ERROR]);
    act(() => {
      problems.answer({ unsure: [INFO], unsureTotal: 1, total: 2 });
    });
    expect(screen.getByText("Couldn't evaluate (1)")).toBeInTheDocument();
    expect(footer(document.body)).toBe('1 problem');
    fireEvent.click(screen.getByText("Couldn't evaluate (1)"));
    const list = screen.getByRole('list', { name: "Couldn't evaluate" });
    expect(within(list).getByText(INFO.title)).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();
  });
});

describe('opening a problem', () => {
  it('names each button for its action and its object: Open the target, or the source when there is none', () => {
    mount([INFO, ERROR, WARNING]);
    expect(
      screen.getAllByRole('button').map((button) => button.getAttribute('aria-label')),
    ).toEqual(['Open Alpha Cloud', 'Open north', 'Open Alpha Cloud']);
  });

  it('opens the subject of the row when its button is clicked, once, and hands on the click so that its modifiers choose where it opens', () => {
    const { open } = mount([ERROR, WARNING]);
    fireEvent.click(screen.getByRole('button', { name: 'Open north' }), { metaKey: true });
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(
      { kind: 'connection', plugin: 'beta', connection: 'c-1' },
      expect.objectContaining({ type: 'click', metaKey: true }),
    );
  });

  it('opens the subject of a row that is clicked twice, with the click: the row does what its button does', () => {
    const { open } = mount([ERROR, WARNING]);
    fireEvent.click(cellsOf(rows()[1])[0]);
    expect(open).not.toHaveBeenCalled();
    fireEvent.doubleClick(cellsOf(rows()[1])[0]);
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(
      { kind: 'connection', plugin: 'beta', connection: 'c-1' },
      expect.objectContaining({ type: 'dblclick' }),
    );
  });

  it('is a button that a keyboard reaches with Tab and presses with Enter and with Space', async () => {
    const { open, user } = mount([ERROR]);
    // The search field, the table's own scroll region and its row are the first stops, and an arrow goes from the row to its action.
    await user.tab();
    await user.tab();
    await user.tab();
    await user.keyboard('{ArrowRight}');
    const button = screen.getByRole('button', { name: 'Open Alpha Cloud' });
    expect(button).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(open).toHaveBeenCalledTimes(1);
    await user.keyboard(' ');
    expect(open).toHaveBeenCalledTimes(2);
    expect(open).toHaveBeenLastCalledWith(
      { kind: 'plugin', plugin: 'alpha' },
      expect.objectContaining({ type: 'click' }),
    );
  });

  it('is reached in every row, the one that cannot be opened as well: it is there and says why', async () => {
    mount([INFO, ERROR, WARNING]);
    const buttons = screen.getByRole('grid').querySelectorAll<HTMLElement>('tbody button');
    act(() => {
      buttons[0]?.focus();
    });
    for (const button of [...buttons].slice(1)) {
      await userEvent.keyboard('{ArrowDown}');
      expect(button).toHaveFocus();
    }
  });

  it('says why a row with no page of its own cannot be opened, to a keyboard and a screen reader, and opens nothing from the button or from the row', () => {
    const { open } = mount([INFO]);
    const button = screen.getByRole('button', { name: 'Open Alpha Cloud' });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    expect(button).toHaveAccessibleDescription('This problem has no page of its own');
    fireEvent.click(button);
    fireEvent.doubleClick(cellsOf(rows()[0])[0]);
    expect(open).not.toHaveBeenCalled();
  });

  it('draws the button of a row that can be opened with no reason', () => {
    mount([ERROR]);
    const button = screen.getByRole('button', { name: 'Open Alpha Cloud' });
    expect(button).not.toHaveAttribute('aria-disabled');
    expect(button).not.toHaveAttribute('aria-describedby');
  });

  it('opens with the function it is given now, not the one it was first given', () => {
    const first = vi.fn();
    const second = vi.fn();
    const { give } = mount([ERROR], first);
    give(second);
    fireEvent.click(screen.getByRole('button', { name: 'Open Alpha Cloud' }));
    fireEvent.doubleClick(cellsOf(rows()[0])[0]);
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(2);
  });
});

describe('what a change costs', () => {
  const alpha = condition('a', { label: 'Alpha word' });
  const beta = condition('b', { label: 'Beta word' });
  const gamma = condition('c', { label: 'Gamma word' });

  it('renders the row of the condition that changed and no other, though the producer built every condition anew', () => {
    const { problems } = mount([alpha, beta, gamma]);
    const cells = watchCells();
    act(() => {
      problems.say('p', [
        again(alpha),
        { ...again(beta), title: 'Alpha Cloud: the sentence changed.' },
        again(gamma),
      ]);
    });
    expect([...cells.keys()]).toEqual(['b']);
    expect(cells.get('b')).toBe(held.columns.length);
    expect(screen.getByText('Alpha Cloud: the sentence changed.')).toBeInTheDocument();
  });

  it('renders no row, and commits nothing, when the producer says what it said, though every condition is a new object', () => {
    const { problems, commits } = mount([alpha, beta, gamma]);
    expect(rows()).toHaveLength(3);
    const cells = watchCells();
    commits.length = 0;
    act(() => {
      problems.say('p', [alpha, beta, gamma].map(again));
    });
    expect([...cells]).toEqual([]);
    expect(commits).toEqual([]);
  });

  it('renders no row when the last condition goes: the rows before it are as they were', () => {
    const { problems } = mount([alpha, beta, gamma]);
    const cells = watchCells();
    act(() => {
      problems.say('p', [alpha, beta].map(again));
    });
    expect([...cells]).toEqual([]);
    expect(rows()).toHaveLength(2);
  });

  it('renders no row when it is given another open function: the rows do not hold it, the buttons read it', () => {
    const { give } = mount([alpha, beta], vi.fn());
    expect(rows()).toHaveLength(2);
    const cells = watchCells();
    give(vi.fn());
    expect([...cells]).toEqual([]);
  });

  it('hands the table one list of columns, whatever changes (its rows, the open function): the kit renders every row again for a list it has not seen', () => {
    const { problems, give } = mount([alpha, beta]);
    const columns = held.columns;
    expect(columns.length).toBeGreaterThan(0);
    act(() => {
      problems.say('p', [alpha, gamma]);
    });
    give(vi.fn());
    act(() => {
      problems.say('p', [alpha, beta, gamma]);
    });
    expect(held.columns).toBe(columns);
  });

  it('is one commit for two hundred conditions that arrive in one set, as rows are added to the table that shows them', () => {
    const { problems, commits } = mount([alpha]);
    commits.length = 0;
    act(() => {
      problems.say('p', [
        alpha,
        ...Array.from({ length: 200 }, (_, index) =>
          condition(`n-${String(index).padStart(3, '0')}`, {
            label: `Word ${String(index)}`,
            severity: 'info',
          }),
        ),
      ]);
    });
    expect(commits).toEqual(['update']);
    expect(
      footer(screen.getByRole('region', { name: 'Problems' }).closest('[data-ov-state]')!),
    ).toBe('201 problems');
  });

  it("is one commit of its own for two hundred conditions that arrive in one set, as the table is drawn for the first time: the table's measuring is the only other", () => {
    // The first draw of the kit's table measures its region in a layout effect and renders again before paint (a nested update): that is the table's own, and the same for one row as for two hundred.
    const drawn = (count: number): { readonly commits: string[]; readonly rows: number } => {
      const { problems, commits } = mount();
      commits.length = 0;
      act(() => {
        problems.say(
          'p',
          Array.from({ length: count }, (_, index) =>
            condition(`n-${String(index).padStart(3, '0')}`, {
              label: `Word ${String(index)}`,
              severity: 'info',
            }),
          ),
        );
      });
      const result = { commits: [...commits], rows: rows().length };
      cleanup();
      return result;
    };

    const one = drawn(1);
    const many = drawn(200);
    expect(many.rows).toBeGreaterThan(20);
    expect(many.commits.filter((phase) => phase !== 'nested-update')).toEqual(['update']);
    expect(many.commits).toEqual(one.commits);
  });

  it('holds one listener on the model for as long as it is on screen, however often the model changes, and none after', () => {
    const inner = createProblems();
    let subscribed = 0;
    let live = 0;
    const problems: FakeProblems = {
      ...inner,
      subscribe: (listener) => {
        subscribed += 1;
        live += 1;
        const stop = inner.subscribe(listener);
        return () => {
          live -= 1;
          stop();
        };
      },
    };
    const { view } = mount([alpha], vi.fn(), problems);
    act(() => {
      problems.say('p', [alpha, beta]);
    });
    act(() => {
      problems.say('p', [alpha, beta, gamma]);
    });
    expect([subscribed, live]).toEqual([1, 1]);
    view.unmount();
    expect(live).toBe(0);
  });
});

describe('what was not evaluated', () => {
  it('says how many of them it lists when the host has more', async () => {
    const { problems } = mount();

    act(() => {
      problems.answer({
        unsure: [condition('u', { title: 'Not checked: one.' })],
        unsureTotal: 600,
        total: 600,
      });
    });

    expect(await screen.findByText("Couldn't evaluate (1 of 600)")).toBeInTheDocument();
  });

  it('is never said to be no problem at all', async () => {
    const { problems } = mount();

    act(() => {
      problems.answer({ unsure: [condition('u', { title: 'Not checked: one.' })], total: 1 });
    });

    expect(await screen.findByText("Couldn't evaluate (1)")).toBeInTheDocument();
    expect(screen.queryByText('No problems found')).toBeNull();
  });
});

describe("the focus on a row's button when the row goes", () => {
  it('goes to the same button of the row that takes its place', async () => {
    const { problems } = mount([ERROR, WARNING]);
    const last = await screen.findByRole('button', { name: 'Open north' });
    act(() => {
      last.focus();
    });

    act(() => {
      problems.say('p', [ERROR]);
    });

    expect(screen.getByRole('button', { name: 'Open Alpha Cloud' })).toHaveFocus();
  });

  it('goes to the search field when no row is left, not to the page', async () => {
    const { problems } = mount([ERROR]);
    const only = await screen.findByRole('button', { name: 'Open Alpha Cloud' });
    act(() => {
      only.focus();
    });

    act(() => {
      problems.say('p', []);
    });

    expect(screen.getByRole('searchbox')).toHaveFocus();
  });

  it('stays where a person moved it', async () => {
    const { problems, user } = mount([ERROR, WARNING]);
    const gone = await screen.findByRole('button', { name: 'Open north' });
    act(() => {
      gone.focus();
    });
    await user.click(screen.getByRole('searchbox'));

    act(() => {
      problems.say('p', [ERROR]);
    });

    expect(screen.getByRole('searchbox')).toHaveFocus();
  });
});

describe('a row that stands for the problems of one owner', () => {
  const FOLDED = condition('group:g1', {
    label: 'Cannot start',
    target: 'web · 3 Widgets',
    subject: undefined,
    group: { id: 'g1', count: 3, owner: 'web', things: 'Widgets', open: false },
  });

  it('is opened by its arrow and by its row, and by the keyboard, and counts as its problems', async () => {
    const { user, problems, view } = mount([FOLDED, ERROR]);
    const row = screen.getByText('web \u00b7 3 Widgets').closest('tr')!;
    expect(row.getAttribute('aria-expanded')).toBe('false');
    expect(row.getAttribute('aria-level')).toBe('1');
    expect(footer(view.container)).toContain('4 problems');

    await user.click(row.querySelector('[data-ov-toggle]')!);
    await user.dblClick(screen.getByText('web \u00b7 3 Widgets'));
    fireEvent.keyDown(row, { key: 'ArrowRight' });
    expect(problems.toggled).toEqual(['g1', 'g1', 'g1']);
  });
});

describe('a row whose check has a fix', () => {
  const FINDING = { plugin: 'alpha', connection: 'c-1', id: 'f-1' };

  it("has a Fix button in place of the details button, which opens the finding's sheet and goes to no page", async () => {
    const problems = createProblems();
    const details = vi.fn(() => null);
    const open = vi.fn<OpenSubject>();
    problems.say('p', [
      { ...ERROR, finding: FINDING, fixable: true },
      { ...WARNING, finding: { ...FINDING, id: 'f-2' } },
    ]);
    render(
      <MenuHost>
        <ProblemsBody details={details} problems={problems} open={open} />
      </MenuHost>,
    );
    const user = userEvent.setup();

    expect(
      screen.queryByRole('button', { name: 'Details of Did not start (Alpha Cloud)' }),
    ).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Details of Needs sign-in (north)' }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Fix Did not start (Alpha Cloud)' }));

    expect(details).toHaveBeenCalledWith(
      expect.objectContaining({ key: 'e' }),
      FINDING,
      expect.any(Function),
      expect.any(Function),
    );
    expect(open).not.toHaveBeenCalled();
  });
});

describe('the notes', () => {
  const NOTES = 'is:note -is:snoozed -is:suppressed';
  const chip = (count: number) => screen.queryByRole('button', { name: `info ${String(count)}` });

  it('stand behind one chip, which a second press leaves', async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.answer({ total: 1, open: 1, notes: 30 });
    });

    await user.click(chip(30)!);
    expect(problems.searched).toEqual([NOTES]);
    expect(chip(30)?.getAttribute('aria-pressed')).toBe('true');
    await user.click(chip(30)!);
    expect(problems.searched).toEqual([NOTES, '']);
    expect(chip(30)?.getAttribute('aria-pressed')).toBe('false');
  });

  it('have their chip last, so that the chips which leave with a press do not move it from under the pointer', () => {
    const { problems } = mount([ERROR]);
    act(() => {
      problems.answer({
        notes: 1,
        severities: [
          { value: 'error', count: 5 },
          { value: 'info', count: 1 },
        ],
        categories: [{ value: 'availability', count: 10 }],
      });
    });

    expect(within(chip(1)!.parentElement!).getAllByRole('button').at(-1)).toBe(chip(1));
  });

  it('go back to the search that they took the place of', async () => {
    const { problems, user } = mount([ERROR]);
    act(() => {
      problems.search('name:north');
      problems.answer({ notes: 2 });
    });

    await user.click(chip(2)!);
    await user.click(chip(2)!);
    expect(problems.searched).toEqual(['name:north', NOTES, 'name:north']);
  });

  it('go back to it also after the panel was closed and opened', async () => {
    const { problems, user, view } = mount([ERROR]);
    act(() => {
      problems.search('name:north');
      problems.answer({ notes: 2 });
    });

    await user.click(chip(2)!);
    view.unmount();
    mount([], vi.fn(), problems);
    await user.click(chip(2)!);
    expect(problems.searched).toEqual(['name:north', NOTES, 'name:north']);
  });

  it('leave the sentence of no problem as it is, with the chip beside it', () => {
    const { problems } = mount();
    act(() => {
      problems.answer({ notes: 30 });
    });

    expect(screen.getByText('No problems found')).toBeDefined();
    expect(chip(30)).not.toBeNull();
  });

  it('have one chip of their severity, and the foot says that a search found them', () => {
    const { problems } = mount([INFO]);
    act(() => {
      problems.answer({
        total: 4,
        open: 6,
        notes: 4,
        query: NOTES,
        answered: NOTES,
        severities: [{ value: 'info', count: 4 }],
      });
    });

    expect(screen.getAllByRole('button', { name: /^info / })).toHaveLength(1);
    expect(screen.getByText(/of 4 notes/)).toBeDefined();
  });

  it('are not counted as problems by the foot of a search that finds both', () => {
    const { problems } = mount([ERROR, INFO]);
    act(() => {
      problems.answer({
        total: 2,
        open: 6,
        notes: 4,
        query: 'north',
        answered: 'north',
        severities: [
          { value: 'error', count: 1 },
          { value: 'info', count: 1 },
        ],
      });
    });

    expect(screen.getByText(/2 problems and notes/)).toBeDefined();
  });
});

describe('what is not read, beside rows', () => {
  const item = (name: string) => ({ id: name, label: name, state: 'Not seen', run: undefined });
  // 30 connections of which one is in use: only what was lost is said under rows.
  const coverage = (lost: readonly string[], retry?: () => void) => ({
    total: 30,
    read: 1,
    unread: [item('left off'), ...lost.map(item)],
    lost: lost.map(item),
    failed: false,
    pending: retry !== undefined,
    retry,
  });
  const body = (problems: Problems, over: ReturnType<typeof coverage>) => (
    <MenuHost>
      <ProblemsBody details={() => null} problems={problems} open={vi.fn()} coverage={over} />
    </MenuHost>
  );
  const some = () => {
    const problems = createProblems();
    problems.say('p', [ERROR]);
    return problems;
  };

  it('counts the lost connections under the rows, opens those, and says nothing once all is read', async () => {
    const user = userEvent.setup();
    const problems = some();
    const view = render(body(problems, coverage(['north'])));
    await user.click(screen.getByRole('button', { name: '1 connection not read' }));
    expect(
      (await screen.findAllByRole('menuitem', { hidden: true })).map((one) => one.textContent),
    ).toEqual([expect.stringContaining('north')]);
    view.rerender(body(problems, coverage(['north', 'south', 'east'])));
    expect(screen.getByRole('button', { name: '3 connections not read' })).toBeDefined();
    view.rerender(body(problems, coverage([])));
    expect(screen.queryByRole('button', { name: /not read|connections read/ })).toBeNull();
  });

  it('is said also where only rows that could not be evaluated are listed', () => {
    const problems = createProblems();
    problems.answer({ unsure: [ERROR], unsureTotal: 1 });
    render(body(problems, coverage(['north'])));
    expect(screen.getByRole('button', { name: '1 connection not read' })).toBeDefined();
  });

  it('says nothing under the rows while nothing is lost long enough, also where the gaps could not be read', () => {
    render(body(some(), coverage([], vi.fn())));
    expect(screen.queryByRole('button', { name: /not read|Retry/ })).toBeNull();
  });

  it('says under the rows that the gaps could not be read, with Retry', async () => {
    const retry = vi.fn();
    const user = userEvent.setup();
    render(body(some(), coverage(['north'], retry)));
    expect(screen.getByText("Couldn't read the list of problems")).toBeDefined();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledOnce();
  });
});

describe('causes', () => {
  const HEAD = condition('node', {
    label: 'Node is not ready',
    target: 'node-7',
    group: {
      id: 'under:node',
      count: 100,
      owner: '',
      things: '',
      open: false,
      under: true,
      worst: 'fatal',
    },
  });
  const LATE = condition('late', {
    label: 'Worker restarts',
    target: 'billing-1',
    cause: { name: 'node-9', probable: false, part: false },
  });
  const OWNED = condition('owned', {
    label: 'Unavailable',
    target: 'web',
    cause: { name: 'web', probable: false, part: true },
  });

  it('counts what is under a head beside its own severity, marks a cause that came late, and opens a head with its page one press away', () => {
    const { problems } = mount([HEAD, LATE, OWNED]);

    const count = screen.getByText('100 under it');
    expect(count).toHaveAttribute('data-ov-tip', '100 problems under it');
    expect(count).toHaveAttribute('data-severity', 'fatal');
    expect(screen.getByText('↳ node-9')).toHaveAttribute('data-ov-tip', 'Caused by node-9');
    expect(screen.getByText('↳ web')).toHaveAttribute('data-ov-tip', 'Part of web');

    const row = count.closest('tr')!;
    expect(within(row).getByRole('button', { name: 'Open node-7' })).toBeInTheDocument();
    fireEvent.keyDown(row, { key: 'ArrowRight' });
    expect(problems.toggled).toEqual(['under:node']);
  });

  it('counts every row that is drawn, and takes from "under them" the ones a late cause left standing', () => {
    const { problems, view } = mount([HEAD, LATE]);
    act(() => {
      // The host counts `late` under its head; the list on screen still draws it as a row.
      problems.answer({ total: 1, open: 1, under: 8, openUnder: 8 });
    });

    expect(footer(view.container)).toContain('2 problems \u00b7 7 under them');
  });

  it('says at the foot how many problems are under the ones listed', () => {
    const { problems } = mount([HEAD]);
    act(() => {
      problems.answer({ total: 1, under: 100 });
    });

    expect(screen.getByText(/1 problem · 100 under them/)).toBeInTheDocument();
  });
});

describe('the foot beside causes', () => {
  const SYMPTOM = (key: string) =>
    condition(key, { cause: { name: 'node-9', probable: false, part: false } });

  it('counts a search that lists symptoms out of all the problems, those under a head too', () => {
    const { problems, view } = mount([SYMPTOM('a'), SYMPTOM('b'), condition('c')]);
    act(() => {
      problems.search('severity:error');
      problems.answer({ total: 2, open: 2, openUnder: 40 });
    });

    expect(footer(view.container)).toContain('3 of 42 problems');
  });

  it('never counts more rows than there are problems', () => {
    const { problems, view } = mount([SYMPTOM('a'), condition('b')]);
    act(() => {
      problems.answer({ total: 1, open: 1, under: 1, openUnder: 1 });
    });

    expect(footer(view.container)).not.toContain(' of ');
  });
});

describe('a cause that draws nothing under it', () => {
  it('says how many are in the list, and offers no button that does nothing', () => {
    const { view } = mount([
      condition('head', { label: 'Needs sign-in', target: 'prod', subject: undefined, inList: 2 }),
    ]);

    expect(screen.getByText('2 in the list')).toBeTruthy();
    expect(view.container.querySelector('[data-problem-command="open"]')).toBeNull();
  });
});
