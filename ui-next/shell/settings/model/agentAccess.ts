// What the Agent access page and its notice at start say of the host's policy for agents: one row for each connection (`ConnectionPolicyView` of `internal/mcprelay`), the sentences about the saved rules that restrict it, and the seam to the host.
// A saved rule follows a connection's former ids, so a connection can be restricted by a choice that was never made on it: every such restriction says which id it is saved under.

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
  /** A saved rule of a connection that is no longer listed: it can only be removed. */
  readonly gone: boolean;
};

export type AgentAccessClient = {
  readonly list: () => Promise<readonly AgentAccessRow[]>;
  /** Saves the choice. The host asks in its consent window before it opens a connection to agents, and rejects when it will not save it. */
  readonly setAccess: (row: AgentAccessRow, access: string) => Promise<void>;
  /** Sets the preset of the connection (`''`: the default), after the host has asked where that opens more. */
  readonly usePreset: (row: AgentAccessRow, preset: string) => Promise<void>;
  /** Lifts the None that the connection has from an earlier id, and nothing else, after the host has asked. */
  readonly liftNone: (row: AgentAccessRow) => Promise<void>;
  /** Removes the saved rule of a gone connection, after the host has asked. */
  readonly remove: (row: AgentAccessRow) => Promise<void>;
  /** Calls `listener` whenever the host says its policy or its connections changed. Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
};

/** A sentence, with each id it names apart from its words: what a plugin names cannot read as part of what Omniview says. */
export type Note = ReadonlyArray<string | { readonly id: string }>;

const named = (ids: readonly string[]): Note => ids.flatMap((id, index) => (index === 0 ? [{ id }] : [', ', { id }]));

// An id that the connection does not claim itself may be another connection's: the two then only share an earlier one.
const relationTo = (claimed: boolean): string => (claimed ? 'this connection had that id before' : 'it shares an earlier id with this connection');

/** Why agents are kept out of a connection, and what the person can do about it. */
export function blockNotes(row: AgentAccessRow): readonly Note[] {
  const { access, blockedFrom, blockSavedFor, inheritedBlockedBy, inheritedUnmatched } = row;
  if (access === 'blocked' && !row.reasonsTold) {
    return [['This connection is blocked.']];
  }

  const notes: Note[] = [];
  const byApp = access === 'blocked' && blockedFrom !== '';
  if (byApp) {
    notes.push([{ id: blockedFrom }, ` was blocked, and ${relationTo(row.blockedFromClaimed)}, so it is still blocked. Choose Allowed to open it.`]);
  } else if (access === 'blocked') {
    notes.push(blockSavedFor.length === 0
      ? ['You blocked this connection.']
      : ['You blocked this connection. The block is also saved for ', ...named(blockSavedFor), ', so Default leaves it blocked.']);
  }

  const rules = inheritedBlockedBy.filter((id) => !byApp || id !== blockedFrom);
  const former = rules.filter((id) => !inheritedUnmatched.includes(id));
  const unmatched = rules.filter((id) => inheritedUnmatched.includes(id));
  if (former.length > 0) {
    const one = former.length === 1;
    const reach = access === 'allowed'
      ? ', after you allowed it.'
      : `. Every connection that had ${one ? 'this id is blocked by it' : 'these ids is blocked by them'}, unless you allowed it.`;
    notes.push([`Agents are blocked from this connection by ${one ? 'a rule' : 'rules'} saved for `, ...named(former), reach]);
  }

  if (unmatched.length > 0) {
    const which = unmatched.length === 1 ? 'a saved rule that matches' : 'saved rules that match';
    notes.push([`Agents are blocked from this connection by ${which} no listed connection: `, ...named(unmatched), '.']);
  }

  if (rules.length > 0 && access === '') {
    notes.push([`Choose Allowed to lift ${rules.length === 1 ? 'it' : 'them'}; Default leaves it blocked.`]);
  }

  return notes;
}

/** What saved rules restrict without keeping agents out. */
export function restrictionNotes(row: AgentAccessRow): readonly Note[] {
  const { preset, noneFrom, noneSavedFor, inheritedFrom, inheritedBlockedBy } = row;
  const notes: Note[] = [];
  if (preset === 'none' && noneFrom !== '') {
    const stays = row.anyTool ? '' : ' Allowing it does not give agents its tools.';
    notes.push([{ id: noneFrom }, ` was set to None, and ${relationTo(row.noneFromClaimed)}, so it is None too.${stays}`]);
  } else if (preset === 'none' && noneSavedFor.length > 0) {
    notes.push(['The preset None is also saved for ', ...named(noneSavedFor), '.']);
  }

  const restricting = inheritedFrom.filter((id) => !inheritedBlockedBy.includes(id) && id !== noneFrom);
  if (restricting.length > 0) {
    notes.push(['Rules saved for ', ...named(restricting), ' also restrict what agents may do on this connection.']);
  }

  return notes;
}

/** What agents get on a connection now. */
export function stateOf(row: AgentAccessRow): string {
  if (!row.effectiveAccess) {
    return row.reasonsTold && row.access === '' && row.ownerID === '' && row.inheritedBlockedBy.length === 0 ? 'Agents are blocked by default.' : 'Agents are blocked.';
  }

  if (row.effectivePreset !== 'none') {
    return 'Agents may use it.';
  }

  if (row.anyTool) {
    return 'Preset None: agents get only the tools you turned on.';
  }

  // Only a window that is told the reasons is told which tools are left.
  return row.reasonsTold ? 'Agents get no tools on it.' : 'Preset: None.';
}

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
  return row.effectivePreset === 'none' && !row.anyTool && (row.noneFrom !== '' || (row.preset === '' && row.inheritedNone && row.inheritedUnmatched.length === 0));
}

/** Whether a choice saved on the connection, or a rule of another id, keeps agents out of it: these are shown first. The default is not one. */
export function blockedByChoice(row: AgentAccessRow): boolean {
  if (row.gone || row.ownerID !== '') {
    return false;
  }

  return (!row.effectiveAccess && (row.access === 'blocked' || row.inheritedBlockedBy.length > 0)) || (row.preset === 'none' && row.noneFrom !== '' && !row.anyTool);
}

/** Whether another connection of the plugin reads as the same name. */
export function hasTwin(row: AgentAccessRow, rows: readonly AgentAccessRow[]): boolean {
  return rows.some((other) => other !== row && !other.gone && other.pluginID === row.pluginID && other.ownerID === row.ownerID && other.connectionName.trim() === row.connectionName.trim());
}

/** A connection's name within its plugin. */
export function titleOf(row: AgentAccessRow): string {
  return row.ownerID === '' ? row.connectionName : `${row.connectionName} (lent by ${row.ownerName})`;
}
