import { describe, expect, it, vi } from 'vitest';
import type { NoticesStore } from '../../../shell/core/notices';
import { connection, organizationStore, saidOf } from '../home/homeTesting';
import { refusal } from './cardTesting';
import { createFolders } from './folders';

// What a person does to folders (folders.ts): the change that the host is sent, and what the notice says of it.

const settled = async () =>
  new Promise((resolve) => {
    setTimeout(resolve);
  });
const a = { plugin: 'acme', key: 'a', name: 'staging' };
const b = { plugin: 'acme', key: 'b', name: 'production' };
const k = { plugin: 'keeper', key: 'k', name: 'kept' };
const lab = { key: 'g_lab', name: 'Lab' };

function made() {
  const said = saidOf(
    [a, b, k].map(({ plugin, key, name }) => connection(plugin, key, name)),
    { folders: [{ ...lab, of: [['acme', 'b']] }] },
  );
  const organization = organizationStore({
    ...said,
    apps: said.apps.map((app) => (app.plugin === 'keeper' ? { ...app, name: 'Keeper' } : app)),
    keepers: ['keeper'],
    revision: 7,
  });
  const notify = vi.fn<NoticesStore['notify']>();
  const folders = createFolders({ organization, notify });
  const press = async () => {
    const [notice] = notify.mock.calls.at(-1) ?? [];
    notice?.actions?.[0]?.run?.({ id: 'n', action: 'undo', event: undefined });
    await settled();
  };

  return { folders, organization, notify, press };
}

describe('connections that are put into a folder', () => {
  it('go in one change, and the notice undoes it', async () => {
    const { folders, organization, notify, press } = made();
    await expect(folders.add(lab, [a, b])).resolves.toEqual({ kind: 'saved' });
    expect(organization.change).toHaveBeenCalledWith({
      operation: expect.any(String) as string,
      seen: 7,
      steps: [
        { do: 'addMember', group: 'g_lab', at: 'acme/a' },
        { do: 'addMember', group: 'g_lab', at: 'acme/b' },
      ],
    });
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'success',
      title: 'Added 2 to Lab',
      detail: undefined,
    });
    await press();
    expect(organization.undo).toHaveBeenCalledWith('undo:9', 9);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone', detail: 'Lab' });
  });

  it('are named when it is one, and the first of an app that keeps its own folders says where it is not shown', async () => {
    const { folders, organization, notify } = made();
    await folders.add(lab, [k]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Added kept to Lab',
      detail: 'Keeper does not show this folder.',
    });
    const { home } = organization.getSnapshot();
    organization.say({ ...home!, folders: [{ ...lab, rows: [1, 2] }] });
    await folders.add(lab, [k]);
    expect(notify.mock.lastCall?.[0].detail).toBeUndefined();
  });

  it('are told by the name that the folder has now', async () => {
    const { folders, organization, notify, press } = made();
    const { home } = organization.getSnapshot();
    organization.change.mockImplementation(async () => {
      organization.say({ ...home!, folders: [{ key: 'g_lab', name: 'Workshop', rows: [1] }] });
      return Promise.resolve({ revision: 9 });
    });
    await folders.add(lab, [a]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Added staging to Workshop' });
    await press();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'Workshop' });
    await folders.remove(lab, [b]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Removed production from Workshop' });
  });

  it('make the folder in the same change', async () => {
    const { folders, organization, notify } = made();
    await folders.create('Pay', [a]);
    const [{ steps }] = organization.change.mock.lastCall!;
    expect(steps).toEqual([
      {
        do: 'createGroup',
        group: expect.stringMatching(/^g_/) as string,
        value: { name: 'Pay', folder: true },
      },
      { do: 'addMember', group: steps[0].group, at: 'acme/a' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Added staging to Pay' });
    await folders.create('Empty', []);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Created Empty' });
  });
});

describe('a folder that is gone', () => {
  it('is named, whichever of the two it is', async () => {
    const { folders, organization, notify } = made();
    const { home } = organization.getSnapshot();
    const pay = { key: 'g_pay', name: 'Payments' };
    organization.change.mockRejectedValue(refusal('This folder is not there.'));
    organization.say({ ...home!, folders: [{ ...lab, rows: [0, 1] }] });
    await expect(folders.transfer(lab, pay, [a])).resolves.toEqual({
      kind: 'refused',
      reason: 'Payments is not there any more.',
    });
    await expect(folders.add(pay, [a])).resolves.toMatchObject({
      reason: 'Payments is not there any more.',
    });
    organization.say({ ...home!, folders: [] });
    await folders.transfer(lab, pay, [a]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'Lab is not there any more.' });
  });
});

describe('connections that change their folder', () => {
  it('are those that are still in it: another window may have taken one out', async () => {
    const { folders, organization, notify } = made();
    const { home } = organization.getSnapshot();
    organization.say({ ...home!, folders: [{ ...lab, rows: [1] }] });
    await folders.transfer(lab, { key: 'g_pay', name: 'Payments' }, [a, b]);
    expect(organization.change.mock.lastCall?.[0].steps.map(({ at }) => at)).toEqual([
      'acme/b',
      'acme/b',
    ]);
    organization.change.mockClear();
    organization.say({ ...home!, folders: [{ ...lab, rows: [] }] });
    await expect(
      folders.transfer(lab, { key: 'g_pay', name: 'Payments' }, [a, b]),
    ).resolves.toEqual({ kind: 'saved' });
    expect(organization.change).not.toHaveBeenCalled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Nothing changed',
      detail: 'None of them is in Lab any more.',
    });
  });

  it('stay where they are when that is the folder that they are moved to: it was given the name meanwhile', async () => {
    const { folders, organization, notify } = made();
    await expect(folders.transfer(lab, { ...lab, name: 'Next' }, [b])).resolves.toEqual({
      kind: 'saved',
    });
    expect(organization.change).not.toHaveBeenCalled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Nothing changed',
      detail: 'production is already in Lab.',
    });
  });

  it('leave one and enter the other in one change', async () => {
    const { folders, organization, notify } = made();
    const { home } = organization.getSnapshot();
    organization.say({ ...home!, folders: [{ ...lab, rows: [0, 1] }] });
    await folders.transfer(lab, { key: 'g_pay', name: 'Payments' }, [a, b]);
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'addMember', group: 'g_pay', at: 'acme/a' },
      { do: 'addMember', group: 'g_pay', at: 'acme/b' },
      { do: 'dropMember', group: 'g_lab', at: 'acme/a' },
      { do: 'dropMember', group: 'g_lab', at: 'acme/b' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Moved 2 from Lab to Payments' });
    await folders.remove(lab, [a, b]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Removed 2 from Lab' });
  });
});

describe('a change that another window made before', () => {
  it('is said, with no Undo', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockResolvedValue({ revision: 9, nothing: true });
    await folders.add(lab, [a]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Nothing changed',
      detail: 'staging is already in Lab.',
    });
    expect(notify.mock.lastCall?.[0].actions).toBeUndefined();
    await folders.add(lab, [a, b]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'All 2 are already in Lab.' });
    await folders.remove(lab, [b]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'production is not in Lab.' });
    expect(notify.mock.lastCall?.[0].actions).toBeUndefined();
  });

  it('in part, counts what this one did', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockResolvedValue({ revision: 9, count: 1 });
    await folders.add(lab, [a, b]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Added 1 to Lab' });
  });
});

describe('an Undo', () => {
  it('that was made before says so', async () => {
    const { folders, organization, notify, press } = made();
    await folders.add(lab, [a]);
    organization.undo.mockResolvedValue({ revision: 10, again: true });
    await press();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Already undone', detail: 'Lab' });
  });

  it('that is pressed again after it was made says so', async () => {
    const { folders, organization, notify } = made();
    await folders.add(lab, [a]);
    const [notice] = notify.mock.lastCall!;
    const undo = async () => {
      notice.actions?.[0]?.run?.({ id: 'n', action: 'undo', event: undefined });
      await settled();
    };

    await undo();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
    organization.undo.mockResolvedValue({ revision: 10, again: true });
    await undo();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Already undone' });
  });

  it('that nobody answered and is made by the second press is undone', async () => {
    const { folders, organization, notify, press } = made();
    await folders.add(lab, [a]);
    organization.undo.mockRejectedValueOnce(new Error('Failed to fetch'));
    organization.undo.mockResolvedValue({ revision: 10, again: true });
    await press();
    await press();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
  });
});

describe('a change that is not made', () => {
  it('says which folder has the name', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockResolvedValue({
      revision: 0,
      conflicts: [{ step: 0, taken: 'g_lab', set: false, revision: 0, by: '' }],
    });
    await expect(folders.create('lab', [a])).resolves.toEqual({ kind: 'taken', folder: 'g_lab' });
    expect(notify).not.toHaveBeenCalled();
  });

  it('is told in the words of the host', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockRejectedValue(refusal('This folder is not there.'));
    await expect(folders.add(lab, [a])).resolves.toEqual({
      kind: 'refused',
      reason: 'This folder is not there.',
    });
    await expect(folders.remove(lab, [b])).resolves.toBe(false);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'error',
      title: "Couldn't remove production from Lab",
      detail: 'This folder is not there.',
      actions: undefined,
    });
  });

  it('or nobody knows, is sent again as the same one', async () => {
    const { folders, organization, notify, press } = made();
    organization.change.mockRejectedValueOnce(new Error('Failed to fetch'));
    await expect(folders.remove(lab, [b])).resolves.toBe(false);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      detail: 'It is not known whether this was saved.',
      actions: [{ label: 'Try again' }],
    });
    await press();
    const [[first], [second]] = organization.change.mock.calls;
    expect(second).toEqual(first);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Removed production from Lab' });
  });
});

describe('a folder that is deleted', () => {
  it('says what stays, with the way back', async () => {
    const { folders, organization, notify, press } = made();
    await folders.remove(lab, [b]);
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'dropMember', group: 'g_lab', at: 'acme/b' },
    ]);
    await folders.drop({ ...lab, count: 5, inside: 2 });
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'deleteGroup', group: 'g_lab' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Deleted Lab',
      detail: 'Its 5 connections stay. 2 folders in it moved up.',
      actions: [{ label: 'Undo' }],
    });
    await press();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
    await folders.drop({ ...lab, count: 0, inside: 1 });
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: '1 folder in it moved up.' });
  });

  it('for good has no Undo', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockResolvedValue({ revision: 9, final: true });
    await folders.drop({ ...lab, count: 1, inside: 0 });
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      detail: 'Its connection stays. This cannot be undone.',
      actions: undefined,
    });
  });
});

describe('a folder that is saved or moved', () => {
  const at = { was: 1 };
  /** The host says the folders in this order, and between them one that another app keeps and one that stands in the first. */
  const three = (
    organization: ReturnType<typeof made>['organization'],
    keys: readonly string[],
    revision = 7,
  ) => {
    organization.say({
      ...saidOf([connection('acme', 'a', 'staging')], {
        folders: [
          ...keys.map((key) => ({ key, name: key === 'g_lab' ? 'Lab' : key })),
          { key: 'keeper/x', name: 'Kept', keeper: 'keeper' },
          { key: 'g_in', name: 'Inside', parent: 'g_lab' },
        ],
      }),
      revision,
    });
  };

  it('has a notice that says what was done, and undoes it', async () => {
    const { folders, organization, notify, press } = made();
    await folders.save(lab, [{ do: 'set', group: 'g_lab', field: 'colour', value: 'red', ...at }]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'success',
      title: 'Changed Lab',
      detail: 'Color',
    });
    await press();
    expect(organization.undo).toHaveBeenCalledWith('undo:9', 9);
  });

  it('is told by its new name', async () => {
    const { folders, notify } = made();
    await folders.save(lab, [
      { do: 'set', group: 'g_lab', field: 'name', value: 'Workshop', ...at },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Renamed Lab to Workshop' });
    await folders.save(lab, [
      { do: 'set', group: 'g_lab', field: 'name', value: 'Workshop', ...at },
      { do: 'clear', group: 'g_lab', field: 'icon', ...at },
      { do: 'putLink', group: 'g_lab', value: { title: '', address: 'https://a.example' } },
      { do: 'dropLink', group: 'g_lab', field: 'l_1', ...at },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Renamed Lab to Workshop',
      detail: 'Also changed: Icon, Links',
    });
  });

  it('is told where it stands now', async () => {
    const { folders, organization, notify, press } = made();
    three(organization, ['g_lab', 'g_other', 'g_last']);
    await folders.move(lab, 1);
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'move', group: 'g_lab', beside: 'g_other', value: 'after' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Moved Lab',
      detail: 'Position 2 of 3',
    });
    await press();
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
  });

  it('that is moved again before the first answer goes on from where the first one put it', async () => {
    const { folders, organization, notify } = made();
    three(organization, ['g_a', 'g_b', 'g_lab'], 7);
    let answer: (result: { readonly revision: number }) => void = () => undefined;
    organization.change.mockImplementationOnce(
      async () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );
    const first = folders.move(lab, -1);
    const second = folders.move(lab, -1);
    const third = folders.move(lab, -1);
    await settled();
    expect(organization.change).toHaveBeenCalledTimes(1);

    answer({ revision: 8 });
    await first;
    await settled();
    expect(organization.change, 'Home does not say it so far').toHaveBeenCalledTimes(1);
    three(organization, ['g_a', 'g_lab', 'g_b'], 8);
    await second;
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'move', group: 'g_lab', beside: 'g_a', value: 'before' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'Position 1 of 3' });

    three(organization, ['g_lab', 'g_a', 'g_b'], 9);
    await expect(third, 'it is the first').resolves.toBe(false);
    expect(organization.change).toHaveBeenCalledTimes(2);
  });

  it('is told that nothing changed where it was so before', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockResolvedValue({ revision: 9, nothing: true });
    await folders.save(lab, [{ do: 'clear', group: 'g_lab', field: 'icon', ...at }]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Nothing changed' });
    expect(notify.mock.lastCall?.[0].actions).toBeUndefined();
    three(organization, ['g_lab', 'g_other']);
    await folders.move(lab, 1);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Nothing changed',
      detail: 'Lab was not moved.',
    });
  });
});

describe('a connection that is put from one folder into another', () => {
  const stage = { key: 'g_stage', name: 'Stage' };

  it('goes in one change, to the place that was chosen, and one Undo takes all of it back', async () => {
    const { folders, organization, notify, press } = made();
    await expect(
      folders.put(b, stage, { from: lab, beside: { connection: a, side: 'before' } }),
    ).resolves.toBe(true);
    expect(organization.change).toHaveBeenCalledOnce();
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'addMember', group: 'g_stage', at: 'acme/b' },
      { do: 'move', group: 'g_stage', at: 'acme/b', besideAt: 'acme/a', value: 'before' },
      { do: 'dropMember', group: 'g_lab', at: 'acme/b' },
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Moved production to Stage' });
    await press();
    expect(organization.undo).toHaveBeenCalledWith('undo:9', 9);
  });

  it('changes its place in the same folder without a word', async () => {
    const { folders, organization, notify } = made();
    await folders.put(b, lab, { from: lab, beside: { connection: a, side: 'after' } });
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'move', group: 'g_lab', at: 'acme/b', besideAt: 'acme/a', value: 'after' },
    ]);
    expect(notify).not.toHaveBeenCalled();
  });

  it('says why where the host refuses, and that it was not done', async () => {
    const { folders, organization, notify } = made();
    organization.change.mockRejectedValueOnce(refusal('The folder is gone.'));
    await expect(folders.put(b, stage, { from: lab })).resolves.toBe(false);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'error',
      title: "Couldn't move production to Stage",
      detail: 'The folder is gone.',
    });
  });
});
