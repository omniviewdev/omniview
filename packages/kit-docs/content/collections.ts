import type { Guide } from './catalog.ts';

export const entries = {
  DataTable: {
    summary:
      'Compare records in a virtualized native table with sticky headers, predictable row heights, and optional sorting and selection.',
    guidance: [
      'Name the scroll region with label. Use stable getRowKey values and keep the columns array stable across renders.',
      'Use fit="id" for the column that names each record and provide text for sampled widths on id and flex columns. Use lines={2} for a second metadata line.',
      'A last column with fit="fixed" and hideHeader is the row\'s commands: when the table scrolls sideways (a narrow page, a quick view beside it) it stays at the end edge and the other columns pass under it.',
      'Own sort and selection in the caller. Use sortKey to make a column sortable, and give each selection checkbox a row-specific name.',
      'Pair onRowActivate with a Link or Button in the row: row clicks do not add a keyboard tab stop. Where rows only open something elsewhere, set rowKeys: the table is then a grid whose rows take the focus, the arrows and Enter.',
      'Set pending while the first rows are on their way. The header stays as it will be and eight placeholder rows as tall as real rows fill the body after 250 ms, so nothing around the table moves when the rows arrive. A table that has rows keeps them: pending draws no placeholder over them.',
      'Use DataView when the table needs collection states, filters, and a footer. Use ListRows for short summaries that do not need sortable columns.',
    ],
  },
  DataView: {
    summary:
      'Compose a collection workspace with fixed controls and counts around one scrolling results body.',
    guidance: [
      'Use a plural label such as “Jobs.” It names the scroll region and appears in loading, empty, and failure messages.',
      'Use loading for the first load: the header, strip, toolbar, table header and footer stay, and only the rows are placeholders. Render the toolbar in every state: its SearchField and ListFilterBar take pending from the DataView, so they are in place and unavailable while the rows load, and nothing is passed to them. When the rows of an earlier read are on screen, keep them in the ready state and say "Refreshing…" in the footer status instead of loading.',
      'Use empty when there is nothing to list, and no-match when filters hide everything. Keep the filter reset in the toolbar.',
      'Use error when a failure leaves no rows. The view announces the failure as an alert, hides the footer, and offers Retry only when you pass onRetry.',
      'Use DataTable directly when the surrounding view already owns controls, counts, and result states.',
    ],
  },
  LogView: {
    summary:
      'Follow a bounded stream of log lines with find, level filtering, and a status strip for stream state and dropped lines.',
    guidance: [
      'Give each session a distinct label and a stable LogFeed with one reader. Replacing the feed starts with an empty buffer.',
      'Set maxLines to the history users need. The view evicts older lines at the cap and reports drops instead of implying the buffer is complete. It also holds no more than 32 Mi characters of line text, whatever maxLines says, and counts what that drops the same way.',
      "A feed that has a line's time as a number passes atUs, microseconds since the Unix epoch, and may leave timestamp empty: the view orders by the number, shows its clock and writes it in the tip.",
      'Use arrows, Page Up, Page Down, Home, and End to move through the focused list. In find, Enter and Shift+Enter move between matches.',
      'Use createLogViewControls for external follow, pause, clear, and copy commands. Use DataTable for structured records that need sorting instead of tailing.',
      'A feed whose access ended says revoked in its snapshot: the view lets go of its lines, source names and copies at once. A writer of LogViewRows asks revoked() and gives up its file.',
      'Set excerpt to the most rows when the last lines of a log are a part of another page, such as why a process ended. It is as high as its lines, without the find bar, the filters and the status strip. Put a way to the whole log beside it.',
      'Use createPushLogFeed when the stream already exists elsewhere: the producer pushes lines with their own numbers and times, calls drop for the lines it lost and setState when the stream ended or failed, and the view reads at its own pace.',
      'Every level has a glyph, a word and a colour of its own, trace quietest to fatal loudest; a fatal is never folded into an error. A feed gives a line its level, or the view reads one from the text (FATAL, panic and critical are fatal). The level choice (All, Debug+, Info+, Warn+, Error+) keeps the lines at or above it, and a line that says no level counts as info.',
    ],
  },
  CollectionFooter: {
    summary:
      'Show the result count, optional selection count, and a note when available width hides columns.',
    guidance: [
      'Pass shown after filtering, with exact for a known whole count, estimate for an approximation, or unknown for a partially loaded collection.',
      'With unknown totals, pass loaded when more items have loaded than are shown. Supply the singular noun and plural explicitly.',
      'Use one footer per collection. Count and selection changes are announced through a status region; keep actions in WorkspaceToolbar.',
      'Pass hiddenColumns only for columns hidden at this width, not columns the user turned off. Offer the hidden columns in the Columns chooser.',
    ],
  },
  ListRows: {
    summary:
      'Present a short list of titles with optional detail, leading glyphs, and aligned trailing metadata.',
    guidance: [
      'Give the list a label such as “Recent warnings” and each row a stable id. The component renders nothing for an empty array.',
      'Keep title and detail brief: both clip to one line. Give to for a row that opens a thing, onActivate for a command and panel for what the row has no room for: the whole row is then the control. to takes a page, a resource, or the handle of a linked row.',
      'A row of a thing that is gone takes removed: its title is struck and muted, and a Badge in meta or the row’s tip says when and how. A state is drawn this way, not written in a sentence.',
      'Use DataTable for comparable records that need column headers or sorting, or KeyValue for labeled facts about one record.',
    ],
  },
  ProblemList: {
    summary:
      'List the problems a tool found in one thing: the severity, what is wrong in the tool’s words, and where it is.',
    guidance: [
      'Give the list a label such as “Problems of orders-api” and each problem a stable id: a row is kept by it, so a problem that is still there keeps its row and its text selection when the list is read again.',
      'Pass message as plain text in the tool’s own words: it wraps and is never cut. Pass location as a path with its line and column: it gives way at its start when it does not fit, so the file and the place stay.',
      'A row is text: the list has no tab stop and no command. Keep what to do about a problem (open it, copy it) in the caller, and say what no problems means there: with none the list draws nothing.',
      'The severity is said in words to assistive technology, and the glyph never carries it alone. Use DataView for conditions that need columns, filters and a page of their own.',
      'Severity is error, warning or info: the steps of the severity scale of the same names, drawn with the glyph and the word the scale gives them. A problem has no trace, debug or fatal level, so pass a fatal failure as error.',
    ],
  },
  KindTile: {
    summary: 'Mark a resource kind with a decorative glyph beside its visible name.',
    guidance: [
      'Map each kind to its icon and tone in the owning view. Use distinct glyphs so kinds do not differ by color alone.',
      'Use the default 20 px box in lists and 16 px in dense trees. Both use the same 16 px glyph. The 32 px box, with a 24 px glyph, is the one a page header draws beside its title and its identity line.',
      'Keep the kind name in text because the tile is hidden from assistive technology. Use Status for a condition, not KindTile.',
    ],
  },
  BrandMark: {
    summary:
      'Mark a kind that is one brand’s product with the brand’s own mark, or with its glyph where the kit has no mark for the brand.',
    guidance: [
      'Pass the brand id the view maps the kind to as brand, and the kind’s icon and tone as the fallback. An id the kit has no mark for, or none, draws the same tile as KindTile, so a kind is never left without a visual.',
      'Only brands whose guideline lets a product show the mark are in BRAND_MARK_IDS (docs/ui-next/brand-marks). Never recolour, crop, outline or place another mark on it, and never use it for a generic kind such as a plain login or a connection string.',
      'The version follows the theme where the owner publishes one for each: the blue mark on a light surface and the white one on a dark surface for PostgreSQL; the owner’s colour icon on both for Kubernetes. The box is the tile’s: 20 px in a list, 16 px in a dense tree and 24 px in a card, with the mark at 16, 16 and 20.',
      'Keep the kind name in text beside it, because the mark is hidden from assistive technology and says no affiliation. Use PluginIcon for a plugin, not BrandMark.',
    ],
  },
  PluginIcon: {
    summary:
      'Draw a plugin by its own image, with a fallback glyph and the state it is in as a badge on the icon.',
    guidance: [
      'Pass the address the host serves the plugin’s icon at as src, and the glyph that stands for the plugin until it has an image as fallback. A missing or unloadable image draws the fallback in the same box.',
      'Use tint for the tile in a list or a header, and tone to give the fallback glyph a hue. The plugin’s own image keeps its colors and takes neither.',
      'Say a fault, work under way or a warning with status, which draws a badge on the corner of the icon and never replaces it. The badge is not announced: say the state in words beside the icon, or give the icon a label.',
      'Without a label the icon is decoration and hidden from assistive technology, so keep the plugin name in text beside it. Use KindTile for a resource kind, not a plugin.',
    ],
  },
  ResourceGlyph: {
    summary:
      'Draw the glyph the host resolved for a resource, its type, a connection, or a folder, with a fixed icon as the fallback.',
    guidance: [
      'Pass the object key as visual, its type key as type, and an icon as fallback. The object visual wins, then the type default, then the fallback.',
      'Wrap the window in one VisualSourceProvider that reads the host store. Without a provider, every glyph draws its fallback.',
      'Pass the visible name or kind as label. A resolved identity is announced only when that text does not already say it.',
      'Use badge to mark a tool glyph, such as a terminal, with the resource it belongs to. Use KindTile when the view chooses the glyph itself.',
    ],
  },
  QuickFilters: {
    summary: 'Deprecated, gone with 0.40: a strip of counted filters.',
    guidance: [
      'Use ListFilterInspector or ListFilterBar to filter a list, Select for one choice beside other controls, and SegmentedControl to switch a view.',
    ],
  },
  FilterList: {
    summary:
      'Offer groups of independent checkbox choices to narrow a view, each with the glyph of what it stands for, a note and a count.',
    guidance: [
      'Pass groups, each with an id, a heading and its choices, and name the whole list with label. The caller owns every checked state: onChange reports the group, the choice and the state asked for, and nothing changes until the caller says so.',
      'Name a choice in the user’s words and pass visual (a VisualRef) to draw the glyph the window resolved for what it stands for, the same one a row or a node draws. Counts are the caller’s: omit one that is not known, because zero is a count and prints as 0.',
      'A choice that cannot be changed takes a disabledReason: it stays a Tab stop, is muted, and says why to a screen reader and in its tip. Draw why in the row as a mark (a glyph and a name, such as eye-off and “Not recorded”) rather than a sentence; a note is for a short word that qualifies the choice.',
      'Each row is one native checkbox and one Tab stop, named by its whole row. Use QuickFilters for one choice among a few counted states, and ListFilterBar for the filters of a table.',
    ],
  },
  FieldChanges: {
    summary:
      'What a change does, line by line, for the review before it is sent: what was, struck, and what will be; or what a thing that is made or removed says.',
    guidance: [
      'Name the lines with label and give each a label. Pass before and after for a line that changes; pass one of them alone for a thing that is made or removed.',
      'A side that holds nothing is an empty text or an empty list, and reads “none”. Do not leave it out: a side left out says the thing is made or removed.',
      'Several values are a list, one to a line. Set mono for identifiers and code. Nothing is cut: a review shows all of what is sent.',
      'For one value in a line of text use ValueChange; to compare two whole records, with what did not change, use DiffView.',
    ],
  },
  KeyValue: {
    summary:
      'Show labeled facts about one item in a native description list that reflows with its own width.',
    guidance: [
      'Use columns for up to three pairs across and wide for a value that needs the full width. Use mono for IDs or selectors.',
      'Omit unavailable values to get a dash with an accessible name such as “No owner.” Keep explicit values such as 0.',
      'Give a row a stable id if its label can change. The list adds no tab stops; Link and other controls inside values keep their own.',
      'Use DataTable to compare the same fields across records or ListRows for a stream of named items.',
    ],
  },
  Matrix: {
    summary:
      'Rows and columns are things, and each cell is one mark of how a row relates to a column.',
    guidance: [
      'Give the matrix a label for what it relates and a corner that names the rows. Rows and columns are headers with stable ids, and cell is called with the two ids for every pair on every render, so keep it cheap and free of effects.',
      'A mark has a label in words, which is its accessible name and its tip, a glyph and a short text for the eye, and a tone for a state. A state is never colour alone: choose glyphs that differ. Return null for no relation and the cell is a dash.',
      'Return an array for several marks in one cell: three are drawn and the rest are counted, and their words are the tip of the count.',
      'A header may be a link (to) and may have a glyph (visual). A column name longer than twelve characters turns every column name upright; an upright name that does not fit is cut in its middle, so that its end, which tells names that begin alike apart, stays whole, and the whole name is its tip. The matrix is as wide as its content and scrolls in its region, which is a Tab stop, with the row names kept in view. It is for tens of rows and columns; use DataTable for a collection.',
    ],
  },
  PipelineTree: {
    summary:
      'Inspect nested stages and their results, with a count of issues inside collapsed branches.',
    guidance: [
      'Use one stable id per row, unique across the run. Provide the native status word, its role and an optional visual and elapsed time. Mark the actual issue, not each of its ancestors.',
      'Own collapsedIds and accept updates from onCollapsedIdsChange. The outline reveals the selected path without changing your saved folds. While the keyboard is in the tree, a selection from another view waits to scroll until focus leaves.',
      'Share selectedId and onSelect with Pipeline and Timeline. Try Live playground under Pipeline. The optional usePipelineSelection hook follows a moving ID until someone selects a row. If children have no stage of their own, map their IDs to the parent for Pipeline.',
      'Set live for current observations, independently of which row is pinned. Only the selected working row can turn. Leave waiting work queued and reuse unchanged branches.',
    ],
  },
  ObjectTree: {
    summary:
      'Show an object as a tree of its fields, with search, copy and an optional field model, for a record the page did not shape.',
    guidance: [
      "Pass the value and a label. The value may be any JavaScript value from anywhere: the tree reads it once into a snapshot of its own within OBJECT_TREE_BUDGETS (50,000 entries, 64 levels, 4 MiB of text) and never reads it again. It reads own enumerable data members only and runs none of the value's code: a getter is [accessor], a member that holds a group above it is [circular], and what is over a budget is [not shown: N more], or [not shown] once a budget is spent. A Proxy runs its traps when it is read; a trap that throws makes that member [unreadable]. The read is kept for the value's identity: pass the same value until it changes, not a new object on every render.",
      'A value is one line, cut with … after 160 characters, with line breaks as ↵ and control and bidi formatting characters as escapes. A value JSON cannot hold (a bigint, NaN, a date, a typed array, a function, a symbol) is drawn and copied as one stated text.',
      'Pass field(path) to show what a schema says of each field: its type, a star when it is required, a lock when it is read-only and a tip. A field it does not describe carries a quiet mark. Give an array of objects listKeys to draw it as a table. Keep the function stable.',
      'The tree reaches no clipboard: onCopy gets the JSON Pointer of a path or the whole value, and the caller writes it. Put a MenuHost above it for the row menu.',
    ],
  },
  PathTree: {
    summary:
      'Absolute paths as a filesystem tree: a line for each segment, the name first and the type after it, facts in columns that line up, lines that open.',
    guidance: [
      'Give the tree a label and rows that have absolute paths. A line is drawn for each segment of a path, nested and indented under its parent with a guide for each level; nothing is folded into one label. A row that names the root (“/”) puts the whole tree under it, and the whole path of a line is its tip.',
      'Each row has a type after the name and cells at the end of the line, by the id of a column: declare the columns once (id, a label that a reader hears, and align) and every cell of a column lines up whatever the depth of its line. A directory that no row names is muted and has no type or cells.',
      'A line with lines under it opens and closes them with a toggle before its name, open to begin with. A row with details opens and closes what is under it the same way, closed to begin with; use it for the contents of what the row stands for. The toggles are Tab stops, and the tree remembers what was opened when its rows change.',
      'The tree follows the order of the rows, so pass them sorted by path to have it sorted. A name longer than its line is cut in the middle and read whole. Where the tree is narrow the cells of a line stand under its name.',
    ],
  },
  SectionGrid: {
    summary:
      'Lay the sections of a page out in as many columns as the width holds, and stack them where it is narrow.',
    guidance: [
      'Pass the sections in order, each with an id and its content (a SectionCard, a table). The sections that take one column share the width in columns of 20 rem at the least, so two split it in half and three in thirds; a section with span="full" takes a row of its own between them.',
      'A section that has nothing to draw takes no cell and leaves no gap, so a page can pass every section and let the ones with nothing to say drop out. Sections are as high as they are and are not stretched to the height of the tallest in their row.',
      'Use it for the sections of one page or tab. Use CardGrid for cards of a collection and Stack for a layout that is not a grid of sections.',
    ],
  },
  WorkspaceToolbar: {
    summary:
      'Arrange search and view commands in one wrapping lane, with an optional trailing group.',
    guidance: [
      'Place search and active filter actions in children. Pass secondary view commands such as Columns to end.',
      'Give the group a purpose-driven label such as “Search and filter jobs.” Name each control too; the group uses ordinary Tab order.',
      'Keep result counts in CollectionFooter. Use QuickFilters for counted state choices, or Stack for a layout without a named command group.',
    ],
  },
  IdentityCell: {
    summary: 'The identity of a row: a lead, the name, marks, and a muted detail line.',
    guidance: [
      'Use it as the cell of the fit="id" column of a DataTable. A detail line needs lines={2} on the table.',
      'Pass an Avatar or 16 px KindTile as lead. The name gives way with an ellipsis, and its full text is the tooltip while it is cut; the lead and the marks never shrink.',
      'Use to to make the name a Link, which needs a LinkProvider. It is the cell’s only Tab stop.',
      'Each mark is a 12 px glyph with a one-word label, which is its tooltip and accessible name.',
    ],
  },
  CellView: {
    summary:
      'Draw one value of the closed cell vocabulary: sixteen kinds in one component, the same pixels in a list, a section and a document.',
    guidance: [
      'Use it when the value is data that arrives from elsewhere: a row model, a section of a page, a document. Pass cell, a plain object with a kind. When you know at write time what a cell shows, use its part (Status, Meter, Link) directly.',
      'The kinds are text, status, age, elapsed, time, ref, none, number, quantity, ratio, tags, bool, finding, mark, sparkline and stackbar, and each is one kit part: status is Status, ref a Link around the name, none MissingValue, ratio Meter, tags ChipRow (the first eight, and every tag after them as one +N), finding a Status with a Count, sparkline Sparkline, stackbar StackBar on the micro track. A text is one span; one of more than 64 units keeps its end with MiddleEllipsis.',
      'A cell is data: never a function, a node or a colour. A status has one of the seven roles, a tag has a Chip tone, and a ratio takes the tone of the highest threshold its value has reached. Amounts are in the base unit of the signal vocabulary (bytes, seconds, cores, a ratio of 0 to 1) and are scaled here for the eye, so 1048576000 bytes of a quantity reads 1,000 MiB. An instant is epoch milliseconds.',
      'age is one unit kept current by the page’s one age clock, with the instant and the span in words as its tip, read when the cell mounts. elapsed counts a run that has no until and stays fixed once it has one. time is the wall clock of the viewer. Only a cell that keeps time subscribes to the clock.',
      'A missing value is the none cell, never an empty string, a zero or a phrase. It is drawn as the dash of MissingValue; give it state for a value that is not told: unknown, refused where it is not shared with the plugin, forbidden where the person has no access. Each is a quiet glyph with its word as the tip: keep a status with the role attention for what a person can do something about. A value no formatter can read is drawn as the dash too, and so is a tags, sparkline or stackbar cell with nothing in it. A cell refused at a boundary is drawn the same way by the caller, and a kind the part does not know draws nothing: check what comes from outside with admitCell of the runtime before it is drawn.',
      'State is shown by marks and by the platform’s own word, never by a sentence: the glyph of a role, a check or a dashed check, the worst severity with its count. A ref or a tag with to is a link and needs the LinkProvider of the page.',
      'The part adds no element of its own, so a column of thousands of cells costs the elements of its parts: a text is one span, a status is the status part, a running span is a text node. The column gives the width and the cell is cut at its edge, whole in its tip.',
    ],
  },
  ResourceCard: {
    summary: 'The card for one thing in a collection: identity, up to three facts, and commands.',
    guidance: [
      'Give it a title, an optional lead, a status, and one muted meta line. Add up to three metrics, each with a label and a value.',
      'The card itself is never a control. Use to to make the title a Link, and put commands in actions as sibling buttons, each its own Tab stop.',
      'tone="warning" or "error" colors the border; say the same state in words through status.',
      'Pass menu with the id from useMenu and this card’s key to make it a context trigger. The card registers no menu, and only a title link or action lets the keyboard reach it, so give such a card a to or actions.',
      'Use inside CardGrid so cards in a row match in height. Use DataTable to compare many fields across records.',
    ],
  },
  CardGrid: {
    summary: 'A responsive grid of cards, optionally in titled groups.',
    guidance: [
      'Pass items or groups, a stable getKey for each item, and a renderCard that returns a ResourceCard. Name the list with label.',
      'Keep item objects and renderCard stable so a change to one item draws one card.',
      'Columns are at least 280 px wide and fill the available width; a narrow box shows one column. Groups are labelled sections with headings; set level to fit the page’s outline.',
      'The grid has no Tab stop or state. It holds the whole collection in the page, so window a collection of thousands instead.',
    ],
  },
  HistoryList: {
    summary:
      'Read the versions of one thing over time, newest first, with every stretch in which nothing was observed kept in line.',
    guidance: [
      'Pass rows in the order to be read, newest first. The list never sorts. Instants are TimeInstant text, as the host’s history client returns them (decimal microseconds since the epoch); from a Date, use instantFromDate.',
      'Give every stretch in which nothing was observed its own gap row. A gap is never folded and never reads as “nothing changed”: it is a hatched divider that draws how long it lasted and nothing else, and its tip and accessible name say from when to when, why you give, and that changes in that time are unknown, not absent.',
      'A change that was found after a gap, with no known time, uses between instead of at and sits at its gap: its time is a tilde, and the span it lies in is the tip of the tilde and part of the row’s name. The start of the history is its own row: a tick with its time, whose tip says why it begins there.',
      'Use state="loading" for the first read, state="empty" with why (observed, not-observed or before-start) and a title, state="failed" with onRetry, and truncated for a partial result. The sentence of an empty list (text) and the message of a failed one are optional: a surface that carries no prose leaves them out, and the glyph, the title and the one action are all it draws. The footer is the count (5 versions), with a plus after how many exist when the list holds part (500 of 1,204+ versions).',
      'A version whose rail sign and chips already say what its title says (a ≠ and Restarts 1 → 2 under “Changed”) sets showTitle to false: the chips are the row’s content, and the title stays its accessible name and its copy. A version with no chips, or that is an event (first recorded, removed), keeps its title.',
      'Comparing is a mode: pass compare and onCompareChange and Space marks version A and then B. The caller keeps the marks and draws the DiffView.',
      'Pass zone (local or utc) and timeZone the way you pass them to TimeAxis, so the day groups and clocks read in the zone the screen uses. Use ChangeList for the changes of many things.',
    ],
  },
  EventList: {
    summary:
      'Scan many events in a window, one row each: time, severity, reason, subject, how often, and the message.',
    guidance: [
      'Pass each id once, newest first, and replace an entry with a new object when its version changes: only that row is drawn again.',
      'Give the list a box with a height. It mounts only the rows around the viewport, so tens of thousands cost a screenful.',
      'Reasons, messages and subjects are shown as text. A row shows one line of the message.',
      'Pass selectedId for the event a detail shows. Say beside the list that events are loading, failed or ended; emptyText is for none.',
      'Use ChangeList for what was created, removed and updated over days; an event is a report, not a change.',
    ],
  },
  ChangeList: {
    summary:
      'Scan the changes of many things in a window, grouped by day, with the same gap and truncation rows as HistoryList.',
    guidance: [
      'Each row names its subject (a type and a name) and says what changed; a row’s visual takes the same visual reference a resource glyph takes.',
      'The list draws only the rows around the viewport once it holds a few hundred. Give every row a stable id, and keep the rows array stable across renders.',
      'Set noun and plural for the footer and the states, for example “event” and “events”.',
      'Pass onSelect to make rows choosable, onGapActivate to move the time to the start of a gap, and truncated with onLoadMore when more rows exist than were read.',
      'Use HistoryList for the versions of one thing; the two share one row, gap, state and keyboard model.',
    ],
  },
  DiffView: {
    summary:
      'Compare two versions of one thing as groups of added, removed and changed facts, with unchanged facts counted and listed on request.',
    guidance: [
      'Compare each group’s two records with diffRecords: objects key by key, lists as sequences, and the kind of a value must match (1 and "1" are different). Pass the result as a group and add a note to a row for what you know that the records do not say.',
      'A value that is not recorded is a cell with kind "unknown" and a reason. It is never drawn as equal, as empty or as removed.',
      'Fail as a whole: when either version could not be read, use state="failed". Never draw half a comparison.',
      'Mark an end that was not observed with state "not-observed". An empty comparison with such an end says so instead of saying there are no differences.',
      'Keep showUnchanged in the caller with onShowUnchangedChange when the choice must persist, and answer onShowOmitted by giving the group more rows.',
    ],
  },
  GraphCanvas: {
    summary:
      'Explore a neighbourhood in rings or trace a directed graph through groups. Pan, zoom and select by keyboard, or read the same resources and connections as a list.',
    guidance: [
      'Try Smart Graph with a dependency cycle, release tree or network path. Choose Right or Down in the toolbar. Select a resource or connection to inspect it, or choose List to read every original in a dense graph.',
      'Activate Live Changes and select the live account. Replace an instance to reuse its place, then choose Scale up. One arrival fits beside its siblings. Choose List to inspect the other two while they wait, or choose the waiting count to make room. Reset restores the starting graph and camera.',
      'In Flow, Fit changes the camera only. Tidy closes gaps and places waiting resources in sibling order. A dot on Tidy suggests when to use it. Re-arrange draws the current graph from scratch. Live changes never refit the view. If your selection goes off screen, use its marker to find it.',
      'In Smart Graph, choose Grouping. Follow the cart from Entry through Services to Stores. Markers show where requests enter Shop and Billing. The two Team Checkout outlines identify services owned by the same team. Collapse Shop, then choose List to read all four order stores. Return to Graph and expand Shop to see the stack again.',
      'In Forms and Zoom, compare the last four characters of the canary names. Full shows cards, docked pills and a dot. Compact keeps names and status marks. Overview shows status blocks and group names. The camera changes, not the layout. Switch the preview theme to compare light and dark.',
      'In Card Facts, the checkout application shows two of its five chips, the two its line has room for, and counts the rest. The badge on its right corner is its open findings at the highest step of the severity scale, and each instance holds one step from trace to fatal. Rest the pointer on a card or a line for half a second, or move the keyboard to one: the hover card says what the inspector says once you select it. Read again changes the chips and the findings in place, and no card moves.',
      'A flow uses cards by default. Set form to dot or pill where a smaller shape makes sense. Pass the original members of a stack or closed group, not a synthetic count. Enter opens a stack or summary; handle onCollapse to keep the choice in your groups.',
      'Pass chips (id, text, tone, icon, tip) in priority order: a present card draws as many of the first three as its line has room for (two chips of ordinary words and the count, or three of a few characters), each whole and cut at fourteen characters, with the whole text in its tip, in its name and in the list, and counts the rest as +N. Put the chips that matter first: none is skipped for a shorter one after it. Pass findings ({ count, severity }) for a resource’s open findings: the badge draws the step as the severity scale does everywhere, and says neither healthy nor failed. Every card is 184 by 64, so a chip or a count that arrives moves nothing.',
      'Give renderNodeHover and renderEdgeHover, inside a HoverCardHost, to open a card for a present original and for a connection of its own; make the content from the same facts as your inspector. A stack, a folded group and a merged line have none. onVisibleNodes names the cards on screen in a live flow at full detail, where a card draws its chips (below it, none), for a host that asks for live values only for those.',
      'Set equivalent: true on a connection whose two ends are one resource seen from two places: its line is drawn double, and a merged line only when every connection in it is equivalent.',
      'Pass nodes, edges, a kinds record (label, hue and glyph for each kind key), nouns (what a node and a connection are called, in lower case, once and for several: “resource”, “resources”), centreId and an accessible label that says what is drawn, how much, around what and when. Keep each resource’s id stable across updates. Give a replacement its own id. In Flow, leave fit unchanged during live updates so surviving resources keep their places.',
      'Own selection and view. Pass onViewChange for Graph and List, onLayoutChange for Rings and Flow, and onDirectionChange for Right and Down in Flow. The canvas puts available choices in one toolbar. Omit controls that do not apply to the host. Use onViewportChange to persist the viewport.',
      'Select a node or a connection, not both. Omit onSelectEdge for a node-only graph. Choose rings for distance from a centre or flow for a hierarchy or directed process.',
      'For a run, share selectedId and onSelect with Pipeline. Its Live playground maps the same stages to multiple views. With usePipelineSelection, clearing a node resumes following. Keep separate selection state if you also let people pick edges.',
      'Set activity and stateLabel from the same observation. Keep edges and kinds stable when only a verdict changes. Use time="past" for history and time="gap" when observations stop. Neither a badge nor motion grants permission to open a node.',
      'A ring’s word (“2 steps”, or the text of ringLabels) is drawn on its ellipse where it covers no name, no slot and no other word, and a ring with no such place is drawn without its word. The rings are decoration: say nothing in a ring’s word that the person has to read.',
      'In Flow, hover or select a connection at full detail to see its label. In Rings, labels move along the line to avoid covering names and other labels. The list and text alternative keep the words even when the drawing has no room for them.',
      'A connection runs from `from` to `to`. Flow and reference arrows point to `to`; hierarchy branches have no head. Pass directed: false only when the sense is unknown. The line has no arrow, the list reads it from either end (“Connected to Release, owns”), and the key may show an edge with the same flag.',
      'Give a node visual (a VisualRef) to draw the glyph or picture the host resolved for it, through the window’s VisualSourceProvider; without one it draws the glyph of its kind.',
      'Say a state with words as well as colour: state, mark and the kinds record feed the text alternative. Pass view="list" for the same nodes and connections as a table; graphRows gives a host those rows. Press L to switch views.',
      'Use slots to say that a node has no connections on one side (“No dependants”), and hiddenConnections for the connections that were left out: the “+N” pill asks for them with onExpand.',
      'Draw banners over the canvas with overlay; the part adds nothing to them. The time prop says what the frame shows: past tints it, and gap (a time nobody observed, or one before the history starts) draws one quiet signal, a band of hatching about 10 px wide in the warning colour round the frame (the same hatch as the gaps of the axis and the list) with the inside left plain, so that a last known state is never taken for an observed one and its labels stay readable. Draw the nodes of such a time as last-seen and put the reason in the banner: in a gap a node last seen carries no clock (it would be on every node), while a node whose state differs from the others (removed, not observed) keeps its badge. Give the key a frame row for the band, and pass its time to a GraphKey drawn on its own.',
      'A host with a very large graph may pass engine, a drawing engine that draws the scene the part makes; the part keeps the layout, selection, focus, keyboard and text alternative, and draws the graph itself when the engine fails.',
      'For a graph with no centre, pass layout="flow" and omit centreId. The default spine follows hierarchy and flow connections, right or down. Pass spine to follow different roles. Use tier to order peers, or pass lanes with a tier and label to pin and name each band.',
      'Give each node a groupId to place it in a frame. Pass groups with an id and label. Use parentId to nest frames, and arrange to align tiers or pack frames separately. Two levels are drawn; deeper names join the label. Set kind to scope or network to mark connections crossing the frame.',
      'Use boundaries for sets that can overlap, such as teams and zones. Pass an id, label, kind and memberIds for each. Choose Boundaries to hide one outline before showing another. Up to three sets appear at once, without moving cards. Separate runs repeat the label and part count. The list names each resource’s frame, lane and boundaries even when the frame is closed.',
      'Host Engine draws the same straight, rounded and curved connections as the built-in view. Use graphPathData for SVG and the absolute box on each flow node. Routes already end on those faces. Rings use the node centre and radius instead.',
      'Mark connections with role: hierarchy, flow, reference or placement. An omitted role means reference. The drawing can fold repeated leaves, dock references, close groups and bundle parallel lines. Choose a reduction count to inspect its original members in the list.',
      'Give the structure as data, never as a name: role, tier, groupId, groups, lanes, boundaries and spine. The canvas reads no resource or relationship name. In the app, the runtime builds that data for you: sceneOf for a neighbourhood and projectGraph for any graph, from @omniviewdev/runtime/ui/v2, each through a lens such as Ownership, Traffic, Placement or Dependencies. A plugin’s visual pack can advise the same fields for its own types (tier, fold, form, a grouping fact and chips). A person’s own choice wins over the lens, and the lens over the pack.',
      'A cycle places every resource, and the connection that closes it is drawn back against the ranks. The status line counts these connections, each original once, for example “1 connection loops back”.',
      'Set status ({ role, label }) on a present node to draw the word you recorded with the glyph and ink of its role, and status ({ role }) on a failing connection. Read it from the same observation as stateLabel. Leave status out for anything that was not read or is not current: a node with no status draws no mark and is never taken for healthy. A stack or a closed group shows its worst role and how many of its members have a problem, and the accessible name and the list say the role in words.',
      'Pass animate to play the changes of a live flow as one short sequence. What leaves fades out, what arrives fades in and its line draws in, and a status cross-fades. Tidy, Re-arrange and closing or opening a frame move the cards that stay; a change that arrives never does. A batch plays in at most 600 ms with at most 60 moving elements. Nothing plays for rings, for a past time, with a host engine or under either reduced-motion setting, and animate defaults to off.',
    ],
  },
} satisfies Record<string, Guide>;
