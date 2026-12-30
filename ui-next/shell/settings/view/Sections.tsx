import { GroupHeader } from '@omniviewdev/kit';
import { useContext, useEffect, useState, useSyncExternalStore } from 'react';
import { SettingsJumpContext } from '../context';
import { SettingRow } from './SettingRow';
import { SettingsSlots } from './coreSlots';
import styles from './Page.module.css';
import type { SectionNode } from './sectionTree';
import type { EditorSlot, PageSlotContext, RowPolicy } from './slots';
import { slotKeyOf } from '../plugins/slotIds';

type RowsProps = {
  readonly ids: readonly string[];
  readonly context: PageSlotContext;
  readonly helpAs: 'line' | 'tip';
};

type RowProps = {
  readonly id: string;
  readonly context: PageSlotContext;
  readonly helpAs: 'line' | 'tip';
  readonly policy?: RowPolicy | undefined;
  readonly divider: boolean;
};

/** A row whose field has a policy: the policy's hook is called by this row alone, for as long as the row is mounted. */
function PolicedRow({
  id,
  context,
  helpAs,
  policy,
  divider,
}: RowProps & { readonly policy: RowPolicy }) {
  const rules = policy.useRules(id, context.form);
  return (
    <EditorRow
      id={id}
      context={context}
      helpAs={helpAs}
      policy={policy}
      rules={rules}
      divider={divider}
    />
  );
}

function EditorRow({
  id,
  context,
  helpAs,
  policy,
  rules,
  divider,
}: RowProps & { readonly rules?: ReturnType<RowPolicy['useRules']> | undefined }) {
  const slots = useContext(SettingsSlots);
  const jump = useContext(SettingsJumpContext);
  const editor: EditorSlot | undefined = slots.editor(
    slotKeyOf(context.pluginId, context.form.field(id)?.spec.editor),
  );
  return (
    <SettingRow
      id={id}
      form={context.form}
      session={context.session}
      helpAs={helpAs}
      divider={divider}
      matcher={jump?.matcher}
      flash={jump?.field === id}
      concise={policy?.concise === true || editor?.concise === true}
      wide={editor?.wide === true}
      helpLine={policy?.helpLine === true}
      rollback={policy?.rollback === true || editor?.rollback === true}
      disabledReason={rules?.disabledReason}
      unavailableOption={rules?.unavailableOption}
      renderControl={
        editor === undefined
          ? undefined
          : (field, choose, standard) => editor.render({ field, choose, standard })
      }
    />
  );
}

function Rows({ ids, context, helpAs }: RowsProps) {
  const slots = useContext(SettingsSlots);
  // The last row shown leaves its divider off; a row the form hides draws nothing, so it is not counted.
  const last = useSyncExternalStore(context.form.subscribe, () =>
    ids.findLast((id) => context.form.field(id)?.visible === true),
  );
  if (ids.length === 0) {
    return null;
  }

  return (
    <div className={styles.rows} data-settings-part="rows">
      {ids.map((id) => {
        // A policy and a group slot answer to the host's field and section ids: a plugin's ids are its own, whatever they say.
        const policy = context.pluginId === undefined ? slots.policy(id) : undefined;
        return policy === undefined ? (
          <EditorRow key={id} id={id} context={context} helpAs={helpAs} divider={id !== last} />
        ) : (
          <PolicedRow
            key={id}
            id={id}
            context={context}
            helpAs={helpAs}
            policy={policy}
            divider={id !== last}
          />
        );
      })}
    </div>
  );
}

/** How many rows of the group show, and how many of them differ from their default: the header and the fold read it. */
function tally(context: PageSlotContext, ids: readonly string[]): string {
  let shown = 0;
  let changed = 0;
  for (const id of ids) {
    const field = context.form.field(id);
    if (field?.visible === true) {
      shown += 1;
      if (field.modified) {
        changed += 1;
      }
    }
  }

  return `${shown}:${changed}`;
}

type GroupProps = {
  readonly node: SectionNode;
  readonly context: PageSlotContext;
  readonly helpAs: 'line' | 'tip';
};

function Group({ node, context, helpAs }: GroupProps) {
  const slots = useContext(SettingsSlots);
  const { form } = context;
  const [shown, changed] = useSyncExternalStore(form.subscribe, () => tally(context, node.all))
    .split(':')
    .map(Number);
  // A group declared collapsed starts folded, and opens when something in it is not at its default or a search result names a row in it, in the same render so the row is there for the jump to focus.
  const jump = useContext(SettingsJumpContext);
  const names = (target: typeof jump) =>
    target?.field !== undefined && node.all.includes(target.field);
  const [open, setOpen] = useState(() => names(jump) || (changed ?? 0) > 0);
  const [seen, setSeen] = useState(jump);
  if (jump !== seen) {
    setSeen(jump);
    if (names(jump)) {
      setOpen(true);
    }
  }

  // The secret input goes with the body of a folded group and comes back empty, so nothing typed under it waits in the form behind an input that reads empty.
  const folded = node.collapsed && !open;
  useEffect(() => {
    if (!folded) {
      return undefined;
    }

    const drop = () => {
      for (const id of node.all) {
        if (form.field(id)?.secret?.changed === true) {
          form.revert(id);
        }
      }
    };

    drop();
    return form.subscribe(drop);
  }, [folded, form, node.all]);

  if (shown === 0) {
    return null;
  }

  const level = node.depth > 1 ? 4 : context.level === 'h3' ? 3 : 4;
  const content = (
    <>
      <Body node={node} context={context} helpAs={helpAs} />
      {context.pluginId === undefined ? slots.group(node.id)?.render(context) : null}
    </>
  );
  return node.collapsed ? (
    <GroupHeader
      title={node.label}
      level={level}
      collapsible
      count={changed}
      open={open}
      onOpenChange={setOpen}
      data-settings-group={node.label}
    >
      {content}
    </GroupHeader>
  ) : (
    <GroupHeader title={node.label} level={level} data-settings-group={node.label}>
      {content}
    </GroupHeader>
  );
}

function Body({ node, context, helpAs }: GroupProps) {
  return (
    <>
      <Rows ids={node.own} context={context} helpAs={helpAs} />
      {node.children.map((child) => (
        <Group key={child.id} node={child} context={context} helpAs={helpAs} />
      ))}
    </>
  );
}

/** The page's declared groups: its own rows first without a header, then each group under its titled separator, nested groups inside their parent. Nothing here knows which page it draws. */
export function Sections({
  nodes,
  context,
  helpAs,
}: {
  readonly nodes: readonly SectionNode[];
  readonly context: PageSlotContext;
  readonly helpAs: 'line' | 'tip';
}) {
  return (
    <>
      {nodes.map((node) =>
        node.depth === 0 ? (
          <Body key={node.id} node={node} context={context} helpAs={helpAs} />
        ) : (
          <Group key={node.id} node={node} context={context} helpAs={helpAs} />
        ),
      )}
    </>
  );
}
