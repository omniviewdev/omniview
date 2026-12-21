import { describe, expect, it } from 'vitest';
import { subjectKey } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { address, drawn, edge, farNode, incarnate, keyEdge, keyOf, neighbourhood, node, settle, stubNode, type World } from '../testing';
import { focusOf } from './focus';

// What the Graph page says it is focused on: the resource that is selected on the canvas, through the real model and the scene it draws. The model's own selection is all there is to read (the canvas is the kit's).

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const idOf = (held: typeof CENTRE): string => keyOf(held.resource.reference.address);

const focusNow = (made: World) => focusOf(made.model.getSnapshot());

describe('the focus of the Graph page', () => {
  it('is the resource of the selected node, in the route its own node came with, labelled with its name', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });

    const focus = focusNow(made);
    expect(focus).toEqual({ kind: 'resource', route: { connection: 'north' }, reference: { address: address('sprockets', 's1') }, label: 's1' });
    expect(subjectKey(focus!)).toBeDefined();
  });

  it('carries the incarnation the history recorded for the node, so that two objects of one name are two focuses', async () => {
    const made = await drawn(neighbourhood([incarnate(CENTRE, 'first-incarnation')]));
    made.model.select({ kind: 'node', id: idOf(CENTRE) });
    const first = focusNow(made);
    expect(first).toMatchObject({ kind: 'resource', reference: { incarnation: 'first-incarnation' } });

    const again = await drawn(neighbourhood([incarnate(CENTRE, 'second-incarnation')]));
    again.model.select({ kind: 'node', id: idOf(CENTRE) });
    expect(subjectKey(focusNow(again)!)).not.toBe(subjectKey(first!));
  });

  it('is none while nothing is selected, though the inspector says what the graph is centred on', async () => {
    const made = await drawn(neighbourhood([CENTRE]));
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'node' });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a relationship', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    const id = [...(made.model.getSnapshot().scene?.edgeById.keys() ?? [])][0] ?? '';
    made.model.select({ kind: 'edge', id });
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'edge', id });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a stub, which stands for a resource the window may not read and names none', async () => {
    const made = await drawn(neighbourhood([CENTRE, stubNode('vault', 'secrets', 1)], [keyEdge(0, 1)]));
    const id = [...(made.model.getSnapshot().scene?.stubs.keys() ?? [])][0] ?? '';
    made.model.select({ kind: 'node', id });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'stub' });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a resource that is gone, which stays selected and drawn where it was after a read that no longer holds it', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    const gone = keyOf(address('sprockets', 's1'));
    made.model.select({ kind: 'node', id: gone });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });

    made.signal({ data: true });
    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([CENTRE, node('sprockets', 's2', 1)], [edge(0, 1)]));
    await settle();

    const { selection, inspector } = made.model.getSnapshot();
    expect(selection).toEqual({ kind: 'node', id: gone });
    expect(inspector).toMatchObject({ kind: 'node', node: { state: 'removed' } });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is of the connection of a node a link brought from another connection of the page\'s plugin: a focus may cross connections', async () => {
    const made = await drawn(neighbourhood([CENTRE, farNode('acme', 'east', 'widgets', 'w9', 1)], [keyEdge(0, 1)]));
    const far = made.model.getSnapshot().scene?.nodes.find((held) => held.label === 'w9')?.id ?? '';
    made.model.select({ kind: 'node', id: far });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', route: { connection: 'east' }, reference: { address: { provider: 'acme', id: 'w9' } } });
  });

  it('is none for a node of another plugin: a resource subject names no plugin, and the record would say it is the page\'s', async () => {
    const made = await drawn(neighbourhood([CENTRE, farNode('orbit', 'east', 'balancers', 'lb-1', 1)], [keyEdge(0, 1)]));
    const far = made.model.getSnapshot().scene?.nodes.find((held) => held.label === 'lb-1')?.id ?? '';
    made.model.select({ kind: 'node', id: far });
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'node', id: far });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none in the Query view, which draws results and no neighbourhood', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(focusNow(made)).toBeDefined();
    made.model.setView('query');
    expect(focusNow(made)).toBeUndefined();
  });
});
