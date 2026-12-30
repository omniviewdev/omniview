import type { DataColor, IconName, IdentityRef, StatusRole } from '@omniviewdev/kit';

/**
 * A count that is only about right: the number of entries the source estimates there are (the API's own count of a collection it did not read to the end). It is drawn with a tilde before its
 * digits ("~1,234") and named "about 1,234" (Q2a; the owner approved the tilde). `approximate` is always `true`: an exact count is a plain number, and there is no third thing to say.
 */
export type ShellApproximateCount = { readonly value: number; readonly approximate: true };

/** What the number in an entry's count slot is: the number of entries there are, or about how many. */
export type ShellCount = number | ShellApproximateCount;

/**
 * The state a row stands in, as a badge at the end of its row (KL5): the glyph the kit's `Status` draws for the role, and nothing beside it. What the glyph says is the label, which is the row's accessible text (it is read
 * after the row's name and its count) and the glyph's tooltip, so a state is never colour alone (design 13 SR1). The row of a tree is one line and its name is the room: the word is not drawn.
 */
export type ShellRowStatus = {
  /** The role of the kit's `Status` that draws the glyph. */
  readonly role: StatusRole;
  /** What the glyph stands for, in the plugin's own words ("Needs sign-in"). Never empty: a badge with no words is a glyph nobody can read. */
  readonly label: string;
};

/** A node of the sidebar's tree: an entry, or a group when it has children. */
export type ShellTreeNode = {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  /**
   * The key of the visual the window's store draws this entry as: a resource type's (`type:<provider>/<type>`, the default of every resource of it), a connection's or a folder's. The plugin gives the key and the store, fed by the backend, gives what it looks like, so a rule or a
   * pack that styles a type styles the entry in the sidebar too. `icon` is what draws until the store has a visual for it, and for an entry with no key. Absent: the entry draws `icon` as it is.
   */
  readonly visual?: string | undefined;
  /** The connection the entry is (`connectionIdentity`): its tile is drawn in place of `icon`, `visual` and `tone`, in the tree, the collapsed sidebar and its menus. */
  readonly identity?: IdentityRef | undefined;
  /** The connection of `identity` is connected: a dot in the corner of its tile, for a row that says no state. */
  readonly connected?: boolean | undefined;
  /**
   * The 12 px count slot at the end of an entry's row (ch12 SB1: every collection row has one). Absent: the row has no count and no slot. A number is drawn in grouped digits ("1,234"), an approximate
   * count with a tilde before them ("~1,234") and is named "about 1,234". `null`: a count is expected, draw nothing yet (the count is on its way, the source cannot say one, the user may not
   * read it): the row has the slot and no number in it, and the slot is held at the width of a count, so that a number which arrives moves no label. A value that is not a count (negative, a fraction, `NaN`) draws an empty slot, as `null` does.
   */
  readonly count?: ShellCount | null | undefined;
  /** A badge at the end of the row, after the count: the state the entry is in (KL5; `ShellRowStatus`). At most one. Absent: none. */
  readonly status?: ShellRowStatus | undefined;
  /**
   * The colour of the row's glyph (KL5): a hue of the kit's data palette, which is what the kit's avatars and swatches are painted from, so a row can say what it is (one connection from another) by a colour that follows the theme.
   * The hue never carries a meaning alone: the label beside it does. Absent: the glyph takes the tree's accent, else the icon colour of the theme.
   */
  readonly tone?: DataColor | undefined;
  /**
   * A group that starts open (KL7): the tree opens it once, the first time it has the group on screen (when it mounts, when the group arrives with a later answer of the plugin, or when it comes into view inside a group that was closed), and from then on what the person did with it is theirs: a group
   * they closed is not opened again by a later answer, nor by the tree coming back (the window's memory of its trees). Initial state only; a leaf has no use for it. Absent: the group starts closed, unless the host opens it or it holds the current entry.
   */
  readonly expanded?: boolean | undefined;
  readonly children?: readonly ShellTreeNode[];
};

/** The colours the design gives a plugin's glyphs: the brand roles of the token manifest (ch01 palette policy). */
export type ShellAccent = 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal';

/**
 * One contributed value describing the scope the page is read in. The host can add a picker when it draws a face.
 *
 * `role: 'connection'` (C1g) says this face is the connection the page is read in, whatever its label: the host says a connection by this face's text (its NAME) wherever it says one, and never by the key a route carries.
 * It is optional and additive: a plugin written before it is read by the face's label, Connection.
 */
export type ShellScopeFace = {
  /** What the value is, for assistive technology: read before the value. */
  readonly label: string;
  readonly icon: IconName;
  /** The connection the value names (`connectionIdentity`): its tile is drawn in place of `icon`. The host says it itself for the face of the connection the page is read in. */
  readonly identity?: IdentityRef | undefined;
  /** The value, at most 24 characters (ch16 S10). */
  readonly text: string;
  /** `connection`: this face says the connection the page is read in. Absent: the face's label says what it is (a face labelled Connection is read as the connection). */
  readonly role?: 'connection' | undefined;
  /**
   * The scope dimension this face is the control of (SC1): the host writes the face's text from what is chosen and gives it a picker of the dimension's values. The plugin's own `text` is drawn only by a host that predates it. Absent: the face is
   * what the plugin says, as it was.
   */
  readonly dimension?: string | undefined;
  /** One line beside the face, at most 40 characters, in the plugin's words: what the choice does not do on this page ("Does not filter Nodes"). Absent: none. */
  readonly cue?: string | undefined;
};
