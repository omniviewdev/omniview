import type { Guide } from './catalog.ts';

export const entries = {
  HoverCard: {
    summary:
      'HoverCardHost shows a named, non-modal dialog for supplementary detail and actions attached to a trigger.',
    guidance: [
      'Mount one HoverCardHost at the application root, under any providers its content needs. Use hoverCard(key) on a focusable trigger and hoverCardAnchor() on an ancestor when the card should align to the whole item.',
      'Return a label and React content from render(key), or undefined when no card exists. Put hooks and subscriptions in a component inside the content, not in render.',
      'Hover and keyboard-visible focus normally open the card after 500 ms, without moving focus into it. For interactive content, opt in with arrow: down and supply a short announcement explaining how to reach the actions. Escape closes the card and returns focus from inside it.',
      'The native popover stays in the React tree but draws in the browser top layer. It opens below the anchor or flips above; it caps its width at 336 px and scrolls its body if height is constrained.',
    ],
  },
  TabTooltip: {
    summary:
      'TabTooltip is the body of the card a tab opens on hover and keyboard focus: its name, the plugin and connection it belongs to, a path and its states.',
    guidance: [
      'Return it from the render function of HoverCardHost, with the tab’s key on the tab through hoverCard(key). It draws the content only; the host places, labels and closes the card.',
      'Give title the tab’s full name whatever the tab draws, plugin and connection as the names a person knows, and path as the page’s crumbs from the root. An empty connection name draws no row: never put a key or an id in it.',
      'status draws each state as its role’s glyph and its word, so a state is never colour alone. Add rows for the caller’s own facts, note for a sentence under them, and children for the card’s actions.',
    ],
  },
  Popover: {
    summary:
      'Popover is a button whose press opens a non-modal panel of the caller’s content: the state of something at a glance in the face, and its detail in the panel.',
    guidance: [
      'Name it with label, a name and not a sentence: it names both the trigger and the panel. The face is what the eye reads, glyphs and short values such as an Icon and a count; say the same to a screen reader with description, a short phrase such as “capturing CPU, 2 clients” that is said after the name and never drawn. With a description the popover owns its tooltip, the name and then the description, so give it no tip of its own. The panel is for what a person looks up; anything they must read belongs in the page.',
      'The panel draws only while open and holds anything a view composes from the kit: a KeyValue, a SectionCard, a list of rows with their own controls. It is a named dialog but not modal: nothing else is made inert and a press or the focus elsewhere closes it.',
      'The focus moves into the panel when it opens. Escape, from the panel or from the trigger, closes it and returns the focus to the trigger. Use onOpenChange to learn when the detail is on screen: the owner can keep its content current only while the panel is open.',
      'The panel is placed with the menus’ placement: below the trigger or above it, wherever there is room, lined up with its start edge or, with align="end", its end edge, and it scrolls when the window is too short. The widths are narrow (280 px), standard (360 px) and wide (480 px).',
      'busy turns the glyph that starts the face for work under way, where motion is allowed; reduced motion stills it, and aria-busy is not set, because it tells a screen reader to wait for the button. A glyph that turns is drawn again every frame for as long as the work runs: leave busy off for work that is long and has its own progress. For a command that opens a menu use Menu, and for a read-only preview on hover use HoverCard.',
    ],
  },
  ColumnChooser: {
    summary:
      'ColumnChooser is the Columns command of a table: a button that opens a panel listing every column the table declares, to show, hide and reorder them.',
    guidance: [
      'Pair it with a DataTable: pass the table’s own columns, give both the same layout, and give the chooser onLayoutChange. The chooser keeps no state of its own. It says the whole next layout once for each change (a column shown, hidden or moved, or the choice reset), and the page keeps it and gives it back. Name it with label, normally “Columns”, and put it at the end of the toolbar lane over the table.',
      'Each row is a native checkbox named by the column’s header. The list is one Tab stop: the arrows, Home and End move between the rows and Space shows or hides a column. A column the person cannot hide (the identity column, or one marked required) has no box and says “Required”. A column moves by drag, or by Alt with Up or Down on its row; the identity column, what is declared before it and the row’s commands column (the last one, fixed and with no header word, which is not listed) keep their places.',
      'The first change writes every column the person has seen into the layout’s order, so a column hidden by default stays hidden and a column added later does not undo what they chose. An id the layout holds that the table does not declare now is listed under Unavailable: it can be hidden, not shown, and comes back where it was when the table declares it again. Reset forgets what is drawn and in which order, and keeps the widths.',
      'With more than 12 columns the panel has a search field. Give columns a group (“Fields”) to list them under headings and let each move among its own; the kit names no group. The panel is drawn only while it is open, so a closed chooser costs the table nothing, and opening it or searching in it commits nothing outside it.',
    ],
  },
  Guide: {
    summary:
      'Guide is the one details popover of a surface: the small i at the end of its toolbar, and behind it the words the surface does not carry.',
    guidance: [
      'Put the explanation here and nowhere else on the surface: what each glyph and hatch means, what a limit is, what is not known and why. The surface itself carries names, numbers, times and labels of a few words, and a person who wants a sentence opens the guide. A surface has one guide; the tips and accessible names of its marks carry the rest.',
      'Name it with label, a name and not a sentence ("About this view"): it names the button, the panel and the button’s tip. Fill it with GuideHeading (a heading of a few words), GuideRow (a mark and the sentence that says what it means) and GuideNote (a sentence with no mark).',
      'A row’s mark is drawn, never read: it is hidden from assistive technology, because the sentence beside it says the same. Use an Icon, a drawn sample, or a Badge that is not a Tab stop (focusable={false}). The glyph in a row is the glyph the surface draws for that meaning, so a person finds the same mark on the page.',
      'It is a Popover: the panel is a named dialog in the top layer, placed against the button, the focus moves into it, and Escape gives the focus back. It lines up with the end of its button by default and is 480 px wide.',
    ],
  },
  Menu: {
    summary:
      'MenuHost renders command dropdowns and context menus on demand from delegated triggers.',
    guidance: [
      'Mount one MenuHost per document. Pass static definitions in its menus prop, keyed by ID, or call useMenu(definition, revision?) in a descendant for live commands. Use the returned ID with menuTrigger. Resolvers run only on open, and the menu keeps that opening’s items. Change the optional revision when an open snapshot becomes stale.',
      "Spread menuTrigger(id, contextKey?) onto a native button, Button, or IconButton. Give icon-only buttons an accessible name that identifies their target. Share one definition across repeated rows and pass each record’s stable key, not its position. For a context menu, use menuTrigger(id, contextKey, 'context') on a keyboard-focusable target. Use data-ov-menu-label to name the popup separately.",
      'Use actions, checkboxes, radio groups, groups, separators, and submenus for commands, not as a substitute for a value picker. Give entries stable IDs unique among siblings. Shortcut labels and key hints describe existing bindings; they do not create them. Use explicit verbs for destructive actions. A disabled item can explain why it is unavailable without becoming actionable.',
      'Enter, Space, or Down opens a dropdown at its first available item; Up opens at the last. Use the Context Menu key or Shift+F10 on a context trigger. Pointer opening focuses the menu itself unless the trigger sets data-ov-menu-pointer-focus="first". Within a menu, use Up and Down to wrap, Home and End to jump, and typeahead to find a label. Arrow, page and typeahead navigation also stop at unavailable items, which say why; they never activate.',
      'Use the inline forward and back arrows to enter and leave submenus. Escape closes one level at a time. Tab closes the menu and continues from the trigger. Selection closes the menu and returns focus before running the action. A removed or recycled trigger does not regain focus.',
      'The host mounts only the open menu and its open submenu branch. It uses the top layer where supported while keeping the popup inside its containing dialog or popover. Placement follows the trigger or context point and constrains the popup to the viewport. The item list scrolls when needed.',
    ],
  },
  Sheet: {
    summary:
      'Sheet opens a modal with a named header, a Close control, a body laid out by the caller, and an optional footer.',
    guidance: [
      'Render Sheet only while open. Give it a visible title and handle onClose by unmounting it. Escape and Close request dismissal; pressing outside does not.',
      'The native dialog enters the browser top layer without a portal and makes the rest of the page inert. Tab wraps inside. Focus the opener before mounting if pointer activation does not focus it; Sheet restores it on close if focus is otherwise lost and the opener still exists.',
      'Close is the first control; content can take initial focus when the task calls for it. Keep draft state above Sheet if it must survive closing and reopening.',
      'size is narrow (440 px), standard (640 px, the default), or wide (900 px), each as tall as its content up to the window, or settings, a fixed 1060 × 640 px frame. In the dialog sizes the body is padded and is the one scroller; in settings it fills the frame, clips, and its content scrolls itself.',
      'Add icon for a glyph before the title, meta for a short muted line under it, and footer for the dialog’s actions, usually a FormActions, which stays in place while the body scrolls. Use describedBy to name the body element that says what the dialog is for.',
    ],
  },
  TooltipHost: {
    summary:
      'TooltipHost shows plain-text hints and full values for clipped text through a single native popover.',
    guidance: [
      'Mount TooltipHost once at the application root. Add tip(text) to an existing trigger, or use data-ov-clip on text that should show a tip only when it clips.',
      'Name icon-only controls independently and keep essential facts available without a tooltip. Use HoverCard for links and buttons; tooltips contain only text and preserve line breaks.',
      'Pointer hover normally waits 500 ms; data-ov-tip-delay="0" opens immediately. Keyboard-visible focus opens immediately too. Escape hides the tooltip without swallowing the key. For a tip that repeats the trigger’s aria-label, or its aria-label and its description together, the host does not add a second description.',
      'The popover draws in the browser top layer rather than a portal. Text wraps within a 300 px cap or a narrower viewport, and the text body scrolls if height is constrained.',
    ],
  },
  DocumentLayout: {
    summary:
      'DocumentLayout gives a long document the width of its pane, with facts and the outline of the text beside it.',
    guidance: [
      'Call useMarkdownOutline in the page, and give its answer to the layout and to the Markdown among the children. The layout draws the Outline itself.',
      'Give it a parent with a height. The text scrolls in a region of its own, named by label, and the side keeps its place.',
      'facts is a function that returns SectionCards. It is told whether the outline keeps 14 rows beside the open cards: where it does not, start those that a person needs less closed.',
      'In a pane under 720 px the facts stand above the text and scroll with it, and there is no outline.',
    ],
  },
  Outline: {
    summary:
      'Outline lists the headings of a Markdown document that is drawn elsewhere on the page, and marks the section in view.',
    guidance: [
      'Call useMarkdownOutline in the page, and give its answer to one Markdown and to one Outline.',
      'Give it a parent with a height: the list scrolls by itself, so that the marked heading stays in sight. A press scrolls the document to a heading.',
      'A single heading of the first level at the top is left out, as the page has that name already. Of more than 1,000 headings the deepest are left out, and the list says how many.',
      'Tab enters the list once, and the arrows, Home and End move in it. Nothing is drawn while there is no heading to go to.',
    ],
  },
  NavList: {
    summary:
      'NavList is a vertical list of entries that switches one panel, in groups under headings: the master list of a tool window.',
    guidance: [
      'Give the list an accessible label and each entry a stable id. Own selected and onSelect in the calling view, and give NavList and TabPanel the same base id and selected value, as with Tabs: the panel takes its name from the selected entry and remains a Tab stop.',
      'Group entries under a heading, or leave a group without a label for a lead entry. Set order="sequence" on a group of steps: they are numbered from 1 and joined by a line.',
      'An entry has a label cut in the middle, a muted second line in detail, the glyph of what it stands for in visual, the role and word of its state in status, and up to two marks. The state is a glyph with its word as the tip, never a colour alone; set queued on a state that waits to start and it draws the clock.',
      'Tab enters the list once, on the selected entry. Up and Down move across groups and wrap, Home and End jump to the ends, and a letter goes to the next entry that starts with it. Moving focus with those keys also selects the entry.',
    ],
  },
  Tabs: {
    summary:
      'Tabs switches sections within one page and pairs with a single caller-rendered TabPanel.',
    guidance: [
      'Give the tablist an accessible label and each tab a stable id. Own selected and onSelect in the calling view, and give Tabs and TabPanel the same base id and selected value.',
      'Use the panel to render the selected content. It takes its accessible name from the selected tab and remains a Tab stop even if its content is only text.',
      'Tab enters the strip once. Left and Right wrap, and Home and End jump to the ends. Moving focus with those keys also selects the tab. The strip scrolls horizontally without wrapping and brings the focused tab into view.',
      'Use text labels; an icon or count can supplement the label. Zero is a visible count, not an absent count.',
    ],
  },
  RovingGroup: {
    summary:
      'RovingGroup makes a named set of controls one Tab stop while leaving their appearance and activation to the children.',
    guidance: [
      'Provide a label for the set. Compose buttons, links, or supported custom items; use role="toolbar" for a toolbar that should expose its orientation.',
      'Left and Right move through a row; Up and Down move through a column. They stop at the ends. Home and End jump to the ends, and Tab leaves the group. Use wrap and align for layout, not to change keyboard order.',
      'The last focus position takes precedence, then a current, selected, or pressed item, then a checked item, then the first. Reasoned aria-disabled controls stay reachable; natively disabled controls and items with hidden set are skipped.',
      'Only the gap has tokens here. Focus rings, fills, and typography belong to the controls inside the group.',
    ],
  },
  RailItem: {
    summary:
      'RailItem is one cell of a vertical rail of places: an icon-only button that fills the rail’s width and keeps its accent while its place is open.',
    guidance: [
      'Provide a label that names the place. The glyph is decorative; the label is the accessible name and the tip, which opens at once.',
      'Pass current for the open place. A 2 px accent bar marks its leading edge without recolouring the artwork. Other items have a neutral hover fill.',
      'Use problem for a place that cannot be opened: the reason follows the label in the tip. For a cell that opens a menu, such as an overflow cell, pass aria-haspopup="menu" and menuTrigger(...).',
      'Put the cells in a RovingGroup so the rail is one Tab stop, and make them reorderable with useSortable.',
      'The 40 px cell centres 28 px artwork or a 24 px fallback glyph. The whole cell is the target. The focus ring is drawn inside the cell.',
    ],
  },
  Sortable: {
    summary:
      'useSortable lets a person reorder a row or a column of items by dragging, or with Alt and the arrow keys, and says where the item went. The owner of the order changes it.',
    guidance: [
      'Mark each item with sortableItem(id) and attach the ref the hook returns to the container. The hook never reorders the DOM: onMove(id, before) is called once, with before undefined for the end, and the owner renders the new order.',
      'A press that travels 6 px is a drag, so a click stays a click and the click that ends a drag is swallowed. Touch is ignored. Escape, a lost focus or a cancelled pointer ends a drag with nothing changed.',
      'The dragged item follows the pointer and a marker in the top layer shows where it will land. Style the item being dragged with data-ov-sortable-dragging and the container with data-ov-sorting.',
      'Alt with the arrows moves the focused item one place and keeps the focus on it. Use sortableStep(ids, id, step) to ask where a step lands for a menu command such as Move up.',
      'Pass order, the whole list in order, when the container draws only the first of it and the rest is in an overflow menu: a key, or a drop past the last drawn item, then moves along the whole list, and before names an item of it.',
      'enabled={false} turns the drag and the keys off, for a list the person may not change.',
    ],
  },
  Link: {
    summary:
      'Link is a native anchor for a host destination, with navigation delegated to LinkProvider.',
    guidance: [
      'Use Link for destinations and Button for commands. Place a LinkProvider above it: hrefOf supplies a real, copyable URL, and onOpen decides how to navigate for the target and activation modifiers.',
      'Enter and primary click invoke the host, as does middle click. Right click keeps the native context menu. Use link text that names the destination, not just its color or position.',
      'Provide a non-color cue for links embedded in running text. Kit Link is not underlined at rest.',
      'Normal text stays inline and inherits its type. Use mono for identifiers. In a constrained row, wrap a long name in MiddleEllipsis to keep its suffix visible and its full text accessible.',
    ],
  },
  ExternalLink: {
    summary: 'ExternalLink is a link that leaves the app, and always shows the host it opens.',
    guidance: [
      'Use it for every web address outside the app: it opens through LinkProvider’s external, and no page starts a browser by itself. Use Link for a page of the app.',
      'Give it words when there are better ones than the address. The host then stands beside them, whole and as it is opened: a look-alike letter shows as xn--. The rest of the address is in the tip.',
      'Why an address did not open is said beside the link, and its context menu copies the address. Do not add a second Copy button.',
      'Where the app cannot open addresses it is text with the same menu, so a page needs no second form for that.',
    ],
  },
  PageHeader: {
    summary:
      'PageHeader lays out the page heading, optional breadcrumb and identity details, and a responsive command lane.',
    guidance: [
      'Supply a nonblank title and keep the default level for the page’s one h1. Give path entries clear labels; the last is marked as the current page. Add a kind tile and lifecycle state only where they identify the object.',
      'Show up to four identity facts, or use a plain note for a flow without identity details. The identity line does not wrap; long text clips where space runs out while copy controls keep their size.',
      'Commands appear as primary, up to two secondary, danger, icon-only utility, and overflow. The window’s MenuHost renders overflow from additional secondary commands and commands.menu. Items already visible as buttons are omitted by ID, and the trigger is hidden when no entries remain. Keep labels short; the command lane moves below the identity at narrow container widths.',
      'Use disabledReason when a command should remain reachable while unavailable. The first reason from a visible primary, secondary, or danger command also appears in the identity line.',
      'Pass null for an idle operation slot and a record to present progress or an outcome. The slot does not add a row; below 1000 px an active inline operation takes the space of the facts and the reason, while state stays visible.',
    ],
  },
  ViewFrame: {
    summary:
      'ViewFrame gives a large view fixed chrome (header and tabs) over one scroll region, so only the active content scrolls.',
    guidance: [
      'Put the title, actions and tabs in header and tabs, and the active section in children. Never nest a second scroller around a section. Give the region its own label, not the tablist’s.',
      'Set fill when the section scrolls itself (a virtualized table, an editor, a log); the frame then adds no scrollbar. Pass resetKey (the selected tab) so a tab opens at its start.',
      'The frame fills its parent, which needs a definite height (a pane). The frame owns its 12 px inline inset and the scrollbar’s 8 px lane, so the parent adds no inline inset (the host’s frame layout).',
      'While the body is scrolled a 1 px rule shows at the chrome’s bottom edge; the chrome never changes size.',
    ],
  },
  Workbench: {
    summary:
      'Workbench is a place of work over many things of one sort: navigation, a list, the chosen thing and a panel, side by side.',
    guidance: [
      'Put a NavList in navigation, a table or a list in list, and what is chosen in detail. Each region fills its column and scrolls by itself; the workbench never scrolls.',
      'Set grows to list when the list is a table, or to detail when the detail is a page beside a short list.',
      'Say with chosen that a thing was picked, and pass back. On a narrow page the list and the detail then take turns, and back leads to the list.',
      'Use panel for what must stay in view while the detail scrolls, such as live results of a draft. Pass header when the workbench is the whole page; inside a ViewFrame leave it out.',
    ],
  },
  SectionCard: {
    summary:
      'SectionCard gives a page section a heading lane and an optional inset body, without adding a filled container.',
    guidance: [
      'Use level 2 under the page heading, or level 3 or 4 when the section is nested. The heading level changes the outline, not the visual treatment.',
      'Keep meta short, such as a count or scope. Put trailing controls in actions and prefer ghost row-size buttons to preserve the default heading lane height. Give any icon-only action an accessible label.',
      'Use pad for text, chips, or key-value rows that need a 12 px block inset. Leave it off for tables that should sit flush below the rule. A long title clips before the trailing actions.',
    ],
  },
  InspectorPanel: {
    summary:
      'InspectorPanel is the quick view of one thing for a window’s right-hand region: a header, a key-value body that can hold the owner’s own parts, a notice, and a footer with one primary action and a menu.',
    guidance: [
      'The facts are data: pass a title and onClose, and optionally an icon or a visual, a meta line, a status or a mark of the owner’s own for a state that no status role has a glyph for (stateMark), rows, a notice, a primary action, a menu and onCopy. visual is a VisualRef, the glyph the window resolved for the thing, drawn in the place of icon with icon or the reference’s fallback until the store has one. What the panel has no row for, such as labels as a TagList or related things as chips, goes in as children, in the body under the notice. There are no render props and no className. The panel fills the box it is given and draws no edge, width or landmark.',
      'lead is the owner’s own mark, such as a plugin’s icon, in the place of the icon: decoration, which wins over icon and visual. Use it where the thing is known by an image the glyph registry does not have.',
      'The region that presents it does what the panel leaves out: it names itself (the landmark), takes the focus on an element of its own (tabIndex -1) when the panel opens, closes on Escape pressed from inside it, and gives the focus back to the opener when it closes. The panel takes no key and handles no focus.',
      'A row value is text, or a list of short texts drawn as chips that wrap. An absent or empty value shows the dash named for the label. Use mono for an identifier; it applies to text, not to a list. Give a text row a copyLabel ("connection ID") and the panel one onCopy: the row gets a Copy button named "Copy connection ID", and the caller copies.',
      'status takes the platform’s own word and a role, as the state of PageHeader does. The notice sits under the facts, in a tone, for what needs a sentence. It is not a live region: a record swapped in later is not announced, so announce it where that matters.',
      'primary is the one filled command; give it a disabledReason when it cannot run, and it stays a Tab stop; busy says its request is in flight. menu names a menu the owner registered with useMenu: pass its id and the key of this thing. The panel registers nothing, and the window’s MenuHost opens it.',
      'A panel that is a form gives its whole footer instead, a FormActions: what removes the thing in lead, then Cancel and the command that saves. It takes the place of primary and menu, and never scrolls.',
      'Close asks through onClose; the panel never closes itself. The body is a Tab stop, a group named by the title, only while its content overflows it, so facts longer than the box can be scrolled from the keyboard; the header and the footer stay in place.',
    ],
  },
  PaneStack: {
    summary:
      'PaneStack divides one height between titled panes that a person can resize, close and move.',
    guidance: [
      'Use it for a sidebar that shows more trees than one, each of its own scope, or a list of sources beside a view. It takes any number of panes. Put it in a box of a definite height. For sections that unfold in a page that scrolls, use Disclosure.',
      'You own the state: keep the weight and collapsed of each pane, and take both from onChange, which is called once for a release, a key, a press or a reset and never during a drag. Give no weight until onChange says one: the pane is then no higher than what is in it, and defaultWeight is its share. A double click on an edge goes back to that.',
      'A body is not mounted while its pane is closed, and it owns its scrolling. Give a closed pane a status when something in it needs a person, and current when it holds the page on screen.',
      'note is for a few muted words after the title, such as whose the pane is. They are part of the name of the region.',
      'Give onMove to let a person change the order: a header is dragged, or moved with Alt and Up or Down on its title. You own the order: nothing moves until panes says so.',
      'actions are commands of the pane, seen with the pointer or the focus and always Tab stops. end is for what always stands there. Keep both to icon buttons.',
      'Every open body has at least 88 px. Where that is more than the height of the stack, the stack scrolls: the header of the pane in view stays at its top, the pane that takes the focus comes into view, and there are no edges to drag.',
    ],
  },
  ConfirmDialog: {
    summary:
      'ConfirmDialog asks a person to confirm one action, in a narrow Sheet with Cancel and a verb.',
    guidance: [
      'Render it only while open. Name the action in title, say what happens in one line in message, and put only the verb in confirmLabel. onCancel handles Cancel, Close, and Escape; the caller stops rendering it.',
      'Use subject to show the object’s name, kind, meta, and status above the message. Never use the message for a question or a consent checkbox.',
      'Use tier="destructive" for a cascade or an action with no way back. The subject’s name must then be typed before Confirm works, and the field takes focus.',
      'tone="danger" fills Confirm with the error role and starts focus on Cancel, so Enter is the safe answer. Set busy while the operation runs, and error to say why it failed; the dialog stays open.',
    ],
  },
} satisfies Record<string, Guide>;
