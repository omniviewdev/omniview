// What the Agent access page and its notice at start say of the host's policy for agents: one row for each connection (`ConnectionPolicyView` of `internal/mcprelay`), and the seam to the host.
// A saved rule follows a connection's former ids, so a connection can be restricted by a choice that was never made on it: every such restriction says which id it is saved under.

/** What agents may do on a connection, or with one tool. */
export type AgentReach = 'never' | 'read' | 'change';
export type AgentTool = {
  readonly name: string;
  readonly title: string;
  readonly reach: AgentReach;
  /** The person is asked each time. */ readonly asks: boolean;
};

export type AgentAccessRow = {
  readonly pluginID: string;
  readonly pluginName: string;
  /** The plugin that lends the connection; empty for a connection of the plugin's own. */
  readonly ownerID: string;
  readonly ownerName: string;
  readonly connectionID: string;
  readonly connectionName: string;
  /** The choice saved on the connection: `''` (the default), `allowed` or `blocked`. */
  readonly access: string;
  readonly effectiveAccess: boolean;
  /** The most that agents get on it, over every tool: the host counts it. */
  readonly reach: AgentReach;
  /** How many tools may change something there, where `reach` is reading. */
  readonly changingTools: number;
  readonly tools: readonly AgentTool[];
  readonly preset: string;
  readonly effectivePreset: string;
  /** The ids whose saved rules restrict the connection; of them, those that block it and those that match no listed connection. */
  readonly inheritedFrom: readonly string[];
  readonly inheritedReason: string;
  readonly inheritedBlockedBy: readonly string[];
  readonly inheritedUnmatched: readonly string[];
  /** The former ids that a block made now would be saved under too. */
  readonly blockAlsoBlocks: readonly string[];
  /** The ids under which the person's own block, and preset None, of this connection are saved too. */
  readonly blockSavedFor: readonly string[];
  readonly noneSavedFor: readonly string[];
  /** The id whose rule made the app save a block, and the preset None, on the connection; empty once the person has chosen. */
  readonly blockedFrom: string;
  readonly noneFrom: string;
  /** Whether the connection claims that id itself: it had it before. Otherwise the two only share an earlier id, or nothing claims either any more. */
  readonly blockedFromClaimed: boolean;
  readonly noneFromClaimed: boolean;
  /** Whether this window is told the reasons at all (the host tells the person's own window only): without it an empty one means nothing. */
  readonly reasonsTold: boolean;
  /** Whether a saved rule of another id keeps the preset None, and whether agents get some tool on the connection all the same. */
  readonly inheritedNone: boolean;
  readonly anyTool: boolean;
  /** No agent reaches any connection while the server is off, or one of this plugin while the plugin is off for agents. */
  readonly serverOff: boolean;
  /** This start took over a change the person made in the earlier version, which turned the server off or restricted something. */
  readonly takenFromEarlier: boolean;
  readonly pluginOff: boolean;
  /** The plugin that lends the connection is off for agents, which closes the loan. */
  readonly ownerOff: boolean;
  /** A saved rule of a connection that is no longer listed: it can only be removed. */
  readonly gone: boolean;
};

export type AgentAccessClient = {
  readonly list: () => Promise<readonly AgentAccessRow[]>;
  /** Sets what agents may do on the connection, or puts it back to the default, as one change. The host asks once where that opens more. */
  readonly setReach: (row: AgentAccessRow, reach: AgentReach | 'default') => Promise<void>;
  /** Switches a plugin off for agents, which ends what it lends too, or on again, after the host has asked. */
  readonly setPluginEnabled: (pluginID: string, enabled: boolean) => Promise<void>;
  /** Removes the saved rule of a gone connection, after the host has asked. */
  readonly remove: (row: AgentAccessRow) => Promise<void>;
  /** Calls `listener` whenever the host says its policy or its connections changed. Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
};

/** Whether a rule saved under another id keeps agents out of the connection, or keeps every tool from them. */
export function refusedByRule(row: AgentAccessRow): boolean {
  // The person's own block is their answer, also over an inherited rule: they are not told of it again.
  if (row.gone || row.ownerID !== '' || (row.access === 'blocked' && row.blockedFrom === '')) {
    return false;
  }

  if (!row.effectiveAccess && (row.blockedFrom !== '' || row.inheritedBlockedBy.length > 0)) {
    return true;
  }

  // A None of a rule, not the global one, that leaves no tool. One that a rule of an id matching no connection may keep is not
  // counted: it stands against every connection of the plugin, and is that rule's to answer, under the removed connections.
  return (
    row.effectivePreset === 'none' &&
    !row.anyTool &&
    (row.noneFrom !== '' ||
      (row.preset === '' && row.inheritedNone && row.inheritedUnmatched.length === 0))
  );
}

/** Whether another connection of the plugin reads as the same name. */
export function hasTwin(row: AgentAccessRow, rows: readonly AgentAccessRow[]): boolean {
  return rows.some(
    (other) =>
      other !== row &&
      !other.gone &&
      other.pluginID === row.pluginID &&
      other.ownerID === row.ownerID &&
      other.connectionName.trim() === row.connectionName.trim(),
  );
}

/** A connection's name within its plugin. The row without one is of the plugin's tools that run on no connection. */
export function titleOf(row: AgentAccessRow): string {
  if (row.connectionID === '') {
    return 'No connection';
  }

  return row.ownerID === ''
    ? row.connectionName
    : `${row.connectionName} (lent by ${row.ownerName})`;
}

/** Whether the person chose something on the connection itself. */
export const hasOwnChoice = (row: AgentAccessRow): boolean =>
  (row.access !== '' && row.blockedFrom === '') || (row.preset !== '' && row.noneFrom === '');

/** Agents are kept out, and not by the person's own word on the connection: a later default, or a rule that goes, would let them in. */
export const canKeepOut = (row: AgentAccessRow): boolean =>
  !row.pluginOff && row.reach === 'never' && (row.access !== 'blocked' || row.blockedFrom !== '');

/** The saved rules of other ids that hold the connection back, and what each makes of it. */
export function rulesOf(
  row: AgentAccessRow,
): ReadonlyArray<{ readonly id: string; readonly word: 'Never' | 'Limited' }> {
  const never = new Set(
    [row.blockedFrom, row.noneFrom, ...row.inheritedBlockedBy].filter((id) => id !== ''),
  );
  return [...new Set([...never, ...row.inheritedFrom])].map((id) => ({
    id,
    word: never.has(id) ? 'Never' : 'Limited',
  }));
}

/** How many tools may change something where the rest reads. */
export const changingText = (count: number): string | undefined =>
  count === 0 ? undefined : count === 1 ? '1 tool changes' : `${String(count)} tools change`;
