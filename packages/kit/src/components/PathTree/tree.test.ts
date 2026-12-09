import { describe, expect, it } from 'vitest';
import { treeOf, type TreeNode } from './tree';

const row = (path: string) => ({ path });

/** A node as a short outline: the label, the number of rows it carries, then its children. */
const outline = (nodes: readonly TreeNode[]): unknown[] => nodes.map((node) => (node.children.length === 0 ? [node.label, node.rows.length] : [node.label, node.rows.length, outline(node.children)]));

describe('treeOf', () => {
  it('is empty for no rows', () => {
    expect(treeOf([])).toEqual([]);
  });

  it('puts one path in one node that carries its row, labelled with the whole path', () => {
    const only = row('/etc/app');
    const [node, ...others] = treeOf([only]);
    expect(others).toEqual([]);
    expect(node).toMatchObject({ label: '/etc/app', path: '/etc/app', children: [] });
    expect(node?.rows).toEqual([only]);
  });

  it('nests a path under the path that is its prefix, and labels it from there', () => {
    expect(outline(treeOf([row('/etc/app'), row('/etc/app/tls.crt'), row('/etc/app/conf/a.yaml')]))).toEqual([['/etc/app', 1, [['tls.crt', 1], ['conf/a.yaml', 1]]]]);
  });

  it('keeps a directory that no row names, when it has two ways on, and gives each way its own label', () => {
    expect(outline(treeOf([row('/etc/app'), row('/etc/ssl')]))).toEqual([['/etc', 0, [['app', 1], ['ssl', 1]]]]);
  });

  it('folds a run of directories that no row names and that lead one way, into one label', () => {
    expect(outline(treeOf([row('/var/lib/data')]))).toEqual([['/var/lib/data', 1]]);
    expect(outline(treeOf([row('/var/lib/data'), row('/var/lib/cache')]))).toEqual([['/var/lib', 0, [['data', 1], ['cache', 1]]]]);
    expect(outline(treeOf([row('/a'), row('/a/b/c/d')]))).toEqual([['/a', 1, [['b/c/d', 1]]]]);
  });

  it('does not fold a directory that a row names, so that the row stays where its path says', () => {
    expect(outline(treeOf([row('/var'), row('/var/lib/data')]))).toEqual([['/var', 1, [['lib/data', 1]]]]);
    expect(outline(treeOf([row('/var/lib'), row('/var/lib/data')]))).toEqual([['/var/lib', 1, [['data', 1]]]]);
  });

  it('draws the root as the top of the tree when a row names it, and its paths from there', () => {
    expect(outline(treeOf([row('/'), row('/etc/app'), row('/tmp')]))).toEqual([['/', 1, [['etc/app', 1], ['tmp', 1]]]]);
  });

  it('starts the tree at the top-level directories when no row names the root', () => {
    expect(outline(treeOf([row('/etc/app'), row('/tmp')]))).toEqual([['/etc/app', 1], ['/tmp', 1]]);
  });

  it('keeps the order of the rows: a directory stands where the first row that reaches it does, and what is under it is drawn together', () => {
    expect(outline(treeOf([row('/b'), row('/a'), row('/b/x'), row('/a/y'), row('/c')]))).toEqual([['/b', 1, [['x', 1]]], ['/a', 1, [['y', 1]]], ['/c', 1]]);
    expect(outline(treeOf([row('/z/two'), row('/z/one'), row('/y')]))).toEqual([['/z', 0, [['two', 1], ['one', 1]]], ['/y', 1]]);
  });

  it('reads a path by its segments: doubled and trailing slashes change nothing, and a path with no leading slash is the same path', () => {
    expect(treeOf([row('//etc//app/')])[0]).toMatchObject({ label: '/etc/app', path: '/etc/app' });
    expect(treeOf([row('etc/app')])[0]).toMatchObject({ label: '/etc/app', path: '/etc/app' });
    expect(outline(treeOf([row('/etc/app'), row('/etc/app/')]))).toEqual([['/etc/app', 2]]);
  });

  it('gives every node the absolute path it stands for, a folded label included', () => {
    const [top] = treeOf([row('/etc/app'), row('/etc/app/conf/deep/a.yaml'), row('/etc/ssl')]);
    expect(top?.path).toBe('/etc');
    expect(top?.children.map((child) => [child.label, child.path])).toEqual([['app', '/etc/app'], ['ssl', '/etc/ssl']]);
    expect(top?.children[0]?.children.map((child) => [child.label, child.path])).toEqual([['conf/deep/a.yaml', '/etc/app/conf/deep/a.yaml']]);
  });

  it('keeps every row of a path, in the order they were given', () => {
    const first = { path: '/data', trail: 'first' };
    const second = { path: '/data', trail: 'second' };
    const [node] = treeOf([first, row('/data/x'), second]);
    expect(node?.rows).toEqual([first, second]);
    expect(node?.children).toHaveLength(1);
  });

  it('takes a segment as it is: names with dots or spaces are names', () => {
    expect(outline(treeOf([row('/a/./b'), row('/a/../c d'), row('/a')]))).toEqual([['/a', 1, [['./b', 1], ['../c d', 1]]]]);
  });

  it('does not change the rows it is given', () => {
    const rows = [row('/b/x'), row('/a')];
    const copy = structuredClone(rows);
    treeOf(rows);
    expect(rows).toEqual(copy);
  });
});
