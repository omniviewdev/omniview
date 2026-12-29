import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { beforeAll, describe, expect, it } from 'vitest';
import type { IdentityRef } from '../../shared/identityRef';
import { Checkbox } from '../Checkbox';
import { Chip } from '../Chip';
import { ConfirmDialog } from '../ConfirmDialog';
import { FacetLabel } from '../FacetLabel';
import { Field } from '../Field';
import type { TileVisual } from '../KindTile';
import { ListRows } from '../ListRows';
import { PageHeader } from '../PageHeader';
import { RailItem } from '../RailItem';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { RichSelect } from '../RichSelect';
import { ScopePicker } from '../ScopePicker';
import { SettingsRow } from '../SettingsRow';
import { TabTooltip } from '../TabTooltip';
import { TextInput } from '../TextInput';
import { Tree } from '../Tree';

// Every contract of the kit that names a connection takes its identity, and draws its tile once for it.
const NORTH: IdentityRef = { visual: 'conn:acme/north', name: 'north-yard' };
const quiet = () => undefined;
const LOOK: TileVisual = { letters: 'NY', tone: 'teal' };
/** Only the connection's own key has a look, so its letters are drawn by nothing else. */
const LOOKS: VisualSource = {
  get: (key) => (key === NORTH.visual ? LOOK : undefined),
  subscribe: () => quiet,
};

const CONTRACTS: Readonly<Record<string, ReactElement>> = {
  'a row of a list': (
    <ListRows label="Connections" rows={[{ id: 'n', title: NORTH.name, identity: NORTH }]} />
  ),
  'a row of a tree': (
    <Tree
      label="Connections"
      nodes={[{ id: 'n', label: NORTH.name, identity: NORTH }]}
      open={new Set()}
      onOpenChange={quiet}
    />
  ),
  'an item of a rail': <RailItem label={NORTH.name} icon="server" identity={NORTH} />,
  'a part of the path': (
    <PageHeader
      title="Widgets"
      path={[{ label: NORTH.name, identity: NORTH }, { label: 'Widgets' }]}
    />
  ),
  'a fact of a page': (
    <PageHeader title="Widgets" facts={[{ text: NORTH.name, identity: NORTH }]} />
  ),
  "a page's header": <PageHeader title={NORTH.name} identity={NORTH} note="Connection" />,
  'the subject of a question': (
    <ConfirmDialog
      title="Remove connection"
      confirmLabel="Remove"
      subject={{ name: NORTH.name, identity: NORTH }}
      onConfirm={quiet}
      onCancel={quiet}
    />
  ),
  'the card of a tab': <TabTooltip title="Widgets" connection={NORTH} />,
  'a chip': (
    <Chip tone="muted" identity={NORTH}>
      {NORTH.name}
    </Chip>
  ),
  'the label of a field': (
    <Field label={NORTH.name} identity={NORTH}>
      <TextInput value="" onValueChange={quiet} />
    </Field>
  ),
  'a row of the settings': (
    <SettingsRow label={NORTH.name} identity={NORTH}>
      <TextInput value="" onValueChange={quiet} />
    </SettingsRow>
  ),
  'a box to check': (
    <Checkbox label={NORTH.name} identity={NORTH} checked onCheckedChange={quiet} />
  ),
  'a choice in running text': <FacetLabel identity={NORTH}>{NORTH.name}</FacetLabel>,
  'the chosen option of a select': (
    <RichSelect
      label="Connection"
      value="n"
      onValueChange={quiet}
      options={[{ value: 'n', label: NORTH.name, identity: NORTH }]}
    />
  ),
  'an option of the scope picker': (
    <ScopePicker
      id="picker"
      anchor={document.body}
      onClose={quiet}
      picker={{
        title: 'Connection',
        placeholder: 'Search',
        empty: 'None',
        icon: 'server',
        current: undefined,
        onChoose: quiet,
        options: [
          {
            id: 'n',
            label: NORTH.name,
            identity: NORTH,
            state: { role: 'healthy', word: 'Connected' },
          },
        ],
      }}
    />
  ),
};

describe('the contracts that name a connection', () => {
  beforeAll(() => {
    // jsdom has no modal dialogs.
    HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
      this.open = true;
    };
  });

  it.each(Object.entries(CONTRACTS))('%s draws its tile', (_name, element) => {
    const { baseElement } = render(
      <VisualSourceProvider source={LOOKS}>{element}</VisualSourceProvider>,
    );
    expect(baseElement.querySelectorAll('[data-ov-letters="NY"]')).toHaveLength(1);
  });

  it('say in words that a connection is connected where only a dot shows it', () => {
    const { getByRole } = render(
      <>
        <RailItem label="north" icon="server" identity={NORTH} connected />
        <Tree
          label="Connections"
          nodes={[{ id: 'n', label: 'north', identity: NORTH, connected: true }]}
          open={new Set()}
          onOpenChange={quiet}
        />
      </>,
    );
    expect(getByRole('button', { name: 'north, Connected' })).toBeTruthy();
    expect(getByRole('treeitem', { name: 'north, Connected' })).toBeTruthy();
  });
});
