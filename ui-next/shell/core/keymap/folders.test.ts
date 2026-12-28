import { describe, expect, it } from 'vitest';
import { builtinFolders, builtinTitles } from './schemes';
import { folderTree, type FolderRow } from './folders';

const folders = { 'host.tab': 'Tabs', 'host.panel': 'Panels', 'host.search': 'Command Palette' };
const host = (id: string): FolderRow => ({ id, title: id });
const names = (
  nodes: ReadonlyArray<{ readonly label: string; readonly children?: readonly unknown[] }>,
): string[] => nodes.map((node) => node.label);

describe('the folders of the keyboard tree', () => {
  it('put a host command in the folder of its longest prefix, folders in the order they are declared and `Other` after them', () => {
    const tree = folderTree(
      [
        host('host.panel.toggle'),
        host('host.tab.close'),
        host('host.search'),
        host('host.tab.next'),
        host('host.unknown'),
        host('host.search.history'),
      ],
      { ...folders, 'host.search.history': 'History' },
    );

    expect(names(tree)).toEqual(['Tabs', 'Panels', 'Command Palette', 'History', 'Other']);
    expect(tree[0]?.children?.map((node) => node.row?.id)).toEqual([
      'host.tab.close',
      'host.tab.next',
    ]);
    expect(tree[2]?.children?.map((node) => node.row?.id)).toEqual(['host.search']);
    expect(tree[3]?.children?.map((node) => node.row?.id)).toEqual(['host.search.history']);
  });

  it('do not take a command for a folder whose prefix only starts its id', () => {
    expect(names(folderTree([host('host.tabs.close')], folders))).toEqual(['Other']);
  });

  it('draw no folder that is empty', () => {
    expect(names(folderTree([host('host.panel.toggle')], folders))).toEqual(['Panels']);
    expect(folderTree([], folders)).toEqual([]);
  });

  it('put the actions of a plugin under Plugins, in a folder named for the plugin, in sub-folders by category, last', () => {
    const rows: FolderRow[] = [
      host('host.tab.close'),
      { id: 'a:1', title: 'Restart', pluginID: 'two', category: 'Workloads' },
      { id: 'a:2', title: 'Scale', pluginID: 'two', category: 'Workloads' },
      { id: 'a:3', title: 'Open console', pluginID: 'two' },
      { id: 'a:4', title: 'Sync', pluginID: 'one', category: 'Accounts' },
    ];
    const tree = folderTree(
      rows,
      folders,
      new Map([
        ['two', 'Beta'],
        ['one', 'Alpha'],
      ]),
    );
    const plugins = tree.at(-1);

    expect(names(tree)).toEqual(['Tabs', 'Plugins']);
    expect(names(plugins?.children ?? [])).toEqual(['Alpha', 'Beta']);
    expect(
      plugins?.children?.[1]?.children?.map((node) => [
        node.label,
        node.children?.map((child) => child.label),
      ]),
    ).toEqual([
      ['Workloads', ['Restart', 'Scale']],
      ['Open console', undefined],
    ]);
    expect(
      folderTree([{ id: 'a:1', title: 'x', pluginID: 'unnamed' }], folders).at(-1)?.children?.[0]
        ?.label,
    ).toBe('unnamed');
  });

  it('give every node an id that is its own, so that a tree can hold which are open', () => {
    const rows: FolderRow[] = [
      host('host.tab.close'),
      host('host.x'),
      { id: 'a:1', title: 'Restart', pluginID: 'two', category: 'Same' },
      { id: 'a:2', title: 'Restart', pluginID: 'one', category: 'Same' },
    ];
    const ids: string[] = [];
    const walk = (
      nodes: ReadonlyArray<{ readonly id: string; readonly children?: readonly never[] }>,
    ): void => {
      for (const node of nodes) {
        ids.push(node.id);
        walk(node.children ?? []);
      }
    };

    walk(folderTree(rows, folders) as never);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it('cover every command of the root scheme with a folder that it declares', () => {
    const titles = builtinTitles('omniview');
    const tree = folderTree(
      Object.keys(titles).map((id) => ({ id, title: titles[id] ?? id })),
      builtinFolders('omniview'),
    );

    expect(names(tree)).not.toContain('Other');
  });
});
