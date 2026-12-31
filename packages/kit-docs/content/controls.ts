import type { Guide } from './catalog.ts';

export const entries = {
  Button: {
    summary:
      'Button triggers an action. Use Link for navigation and IconButton for an action presented without visible text.',
    guidance: [
      'Use a short label that says what the action does.',
      'Reserve primary emphasis for the main action in a group. Secondary is the default; use ghost for quiet toolbar commands and tone="danger" for destructive actions.',
      'Use disabledReason when an unavailable action should explain why. The button stays focusable but cannot activate; show the same reason beside it.',
      'Use pressed for an applied toggle. To open an editor without changing the choice, use aria-expanded and aria-controls instead; describe the applied condition separately.',
      'Enter and Space activate the native button. Button does not submit a form.',
      'Use size="compact" for tighter side padding or size="row" within table rows. Use icon to add a decorative glyph before the label.',
      'busy announces work immediately and replaces an existing glyph after one second. It does not block activation or change the label.',
    ],
  },
  CopyButton: {
    summary:
      'Copy a text and say that it did: a copy glyph or a labelled button that reads Copied for a moment, and never does when the clipboard refused.',
    guidance: [
      'Pass what is copied as text and name it in label without the verb (“record”, “name server ns-1.example.net”): the button is “Copy <label>”, then “Copied <label>”.',
      'Use the icon beside one value (size="row" in a table or a list); use face="words" where copying is a command of its own.',
      'PageHeader facts and InspectorPanel rows copy through their caller, and a stored secret is SensitiveValue, which copies only while the value is shown.',
    ],
  },
  IconButton: {
    summary:
      'Use an icon-only command for a familiar toolbar or row action. Use Button if visible text is needed.',
    guidance: [
      'Provide a label that names the action and its target, such as “Copy name.” The glyph is not the accessible name.',
      'Enter and Space activate it. disabledReason prevents activation without removing the tab stop; show the reason nearby.',
      'For a mode such as Match case, pass pressed and update it in onClick. Keep the label the same in both states; omit pressed for a plain command.',
      'Set popup="menu" for a menu trigger. Let the menu manage expanded state and its relationship to the trigger.',
      'Use size="row" for a compact row target. busy swaps the glyph for a loader after one second but does not block activation.',
    ],
  },
  Field: {
    summary:
      'Pair one Kit form control with a persistent label, help, and a message lane. Field does not own the value.',
    guidance: [
      'Use aligned for side-by-side forms, stacked for long controls, and row for settings. Only row accepts a trailing command or status slot.',
      'Use help for standing instructions and aside for a short note such as “optional.” The visible label names the control; help and the lane describe it.',
      'Use info for an explanation the page should not carry: an info glyph after the label shows it in a tip on hover and on keyboard focus, and the control is described by it. Keep help for a sentence that must stay in view.',
      'Use mark for a glyph that names what the field holds, such as a lock for a secret value: it stands after the label, is not a Tab stop, and the control is described by its label and detail. Use it in place of a word under the label.',
      'Set required for a required value. Use a message with kind="error" to mark supporting controls invalid; describe the problem and how to fix it.',
      'Set lane to reserve room before messages appear. For a failed check, set message.retry and supply onRetry to offer a keyboard-accessible Retry button.',
      'Use readOnly for a value users cannot edit. Use disabledReason for a change that is currently unavailable; the reason becomes a control description.',
    ],
  },
  TextInput: {
    summary:
      'Edit a single line of text. Keep draft and applied values separate when edits need an explicit commit.',
    guidance: [
      'Provide Field or a standalone label; placeholder is a hint, not a name.',
      'Update value through onValueChange. Wire onCommit for Enter and onBlur for commit on focus exit. Set dirty and onRevert to restore the applied value on Escape.',
      'Use maxLength for a length limit and allows to reject disallowed inserted text. allows does not validate the whole value or filter composition.',
      'Use mono for identifiers or addresses. Pick short, normal, wide, or fill for the available space. Use readOnly for selectable facts and disabledReason for unavailable edits.',
      'Use suffix for words that follow the text and are not typed, such as the domain of a name. They are not in value. Pass an empty text while they are not known, so the field keeps its focus when they arrive.',
    ],
  },
  TextArea: {
    summary:
      'Edit several lines of text, such as a certificate chain or notes. Keep draft and applied values separate when edits need an explicit commit.',
    guidance: [
      'Provide Field or a standalone label; placeholder is a hint, not a name.',
      'Update value through onValueChange. Enter is a line break; wire onCommit for Ctrl or Cmd with Enter and onBlur for commit on focus exit. Set dirty and onRevert to restore the applied value on Escape.',
      'A paste keeps its text and the line breaks at its end, neither trimmed nor added to; line endings become LF. The field takes no undo or redo: the engine’s undo after a paste would bring back text deleted before it, beside the paste. There is no maxLength, because a browser cuts a paste short without saying so. Set maxBytes for a limit written in UTF-8 bytes: the field says “N lines, N of LIMIT bytes” under itself and is invalid past it, with the text left whole. A paste that would take the text past it is refused whole: nothing goes in and an alert says how big the paste was and by how much it would pass. Typing can still pass the limit, and the field then says so.',
      'Use rows for the lines shown before it scrolls, mono for keys and certificates, and one of short, normal, wide or fill for the width. Use readOnly for selectable facts and disabledReason for unavailable edits.',
    ],
  },
  NumberInput: {
    summary:
      'Edit a number with a single-tab-stop spinbutton and pointer step controls. Keep the draft as a string so incomplete input stays editable.',
    guidance: [
      'Provide Field or a standalone label. Set min, max, and step for the valid grid, anchored at min or zero. Use unit for a suffix such as “px.”',
      'Up and Down change one step. Page Up and Page Down change about one tenth of a bounded range, or ten steps without both bounds.',
      'Enter and successful steps call onCommit. Use onBlur for focus-exit handling and dirty with onRevert to restore a draft on Escape.',
      'Validate the draft yourself and explain errors in Field. Typing never clamps the value; keyboard steps require a valid number, but pointer steps clamp their result to the bounds.',
    ],
  },
  Slider: {
    summary:
      'Adjust one number within a bounded range. Use NumberInput when users need to type an exact value.',
    guidance: [
      'Give the slider a Field or a standalone label. Set min, max, and step for the allowed values. Use unit to include the unit in the visible and spoken readout.',
      'Keep value at the last accepted number. The thumb and readout preview edits locally; use onValueChange only to preview the effect elsewhere.',
      'Update value in onCommit. A changed drag or key adjustment commits once on release. A standalone adjustment from assistive technology commits immediately.',
      'Escape cancels the active adjustment and restores the latest accepted value without committing.',
      'Use readOnly for a fixed value or disabledReason to explain why it cannot change. Both keep the slider focusable.',
    ],
  },
  TimeAxis: {
    summary:
      'Choose a moment on a bounded range, or two to compare, on a strip that shows when changes happened and when nothing was observed. TimeRange chooses a window with two grips on the same strip.',
    guidance: [
      'Pass label, range, now and value. Instants are decimal-microsecond strings, as the host’s history client returns them; from a Date, use instantFromDate. The part never reads a clock: now is yours, and a value of "live" follows it.',
      'Keep value in the caller and set it in onCommit at once, or the handle returns to where it was. A drag is read when the pointer is released and after 300 ms without a move, a key press after 300 ms, and Enter at once; never on every movement. onPreview reports each move before that, and Escape cancels.',
      'Pass bands for the coverage: observed, partial, not-observed and before-start stretches. A handle may rest in a gap or before the start unless restIn forbids it, and onCommit reports where it rests, with the last known time for a gap. Leave bands out when coverage could not be read: the strip says so and never draws that time as observed. A band carries no word of its own, only its hatch or outline and its tip, and where the record begins a tick crosses the strip with “History starts” and the time in its tip. Give presetRange the start of the record and its range begins with a small lead-in (a fiftieth of the record’s age, about 2% of the strip), so the tick is not at the edge.',
      'Pass density, the changes in each bucket, with bucketMinutes for the width of a bucket, and dated false for changes found after a gap, whose time is unknown. Buckets narrower than two pixels are added up, so thousands of buckets draw as a few paths.',
      'The arrows move one step and Shift ten, Page Up and Page Down a day, Home and End go to the start of the record and to now, and Alt with the left or right arrow goes to the change before or after (give changeAt).',
      'Use compareWith for a second handle, busy and loading while a read is in flight, and disabled with a reason and an action when there is nothing to choose: the reason is the name and the tip of the dimmed strip, not a sentence on the page. collapsed and onCollapsedChange let a person hide the strip. Pass timeZone, an IANA name, so that local is the zone your screen uses.',
      'The readout draws no sentence: following now is the pulsing dot and the word Live (liveDetail is the sentence of the dot’s tip: how old what is shown may be), a past time is the time, how long ago, and a mark for what is known of it when that is not the common case (not observed, partly observed, before history starts, coverage unknown), and the strip carries no key. What the hatches and bars mean is the tip of each band and the surface’s details popover (Guide, with a CoverageLegend in it); the coverage and the busiest times stay one press away as a list, behind the table glyph in the row.',
      'The pieces are exported for other pages: TimeStrip with CoverageTrack, ChangeDensity and TimeTicks draws a read-only timeline, and RangePresets, ZoneToggle, ChangeStepper, FollowLive, CoverageLegend and HandleLabel are the controls the axis is made of.',
      'Work the strip’s data out of what a record answered with the pure helpers: presetRange, presetsForRecord, presetInForce and bucketMinutesFor for the range and the width of a bucket, changeTimes, undatedChangeTimes and changeDensityOf for density, adjacentChange for changeAt, and observedBandsOf for bands. instantFromMillis, instantOf, parseInstant and MICROS move between instants as text and counts, and justBefore gives the last instant before another, for the moment a thing ended.',
    ],
  },
  SecretInput: {
    summary:
      'Set or replace a password, key, or token without loading the saved secret into the input.',
    guidance: [
      'Pass presence as set or unset, never the saved secret. Replace opens an empty input; Show reveals only the newly typed text.',
      'Send the draft to your model through onValueChange and track changed there. Set changed to false after applying or reverting a draft to clear and remask the input.',
      'Use Field or a standalone label so the input and its actions have a name. Enter calls onCommit; Escape or Cancel exits replacement and calls onRevert for a draft.',
      'onBlur fires when focus leaves the composite control, not when it moves to a Show or Replace button.',
      'Set multiline for a key or a certificate, with rows for the lines shown and maxBytes for the host’s limit in UTF-8 bytes. A CSS mask is paint and a textarea’s text is its accessibility value, so while the field is covered the textarea does not hold the secret: it holds a bullet for each unit and the line breaks, and the part holds the secret until Show. Typing, Enter, deleting and pasting work at the caret, and every other editing command of the system (transpose, substitutions, Writing Tools, yank, drop) is refused, because it would work on the bullets; a word or line deletion follows the secret’s own words and lines, not always the engine’s. Undo and redo are off, and an IME shows its text until the composition ends. A covered field cannot be copied from or dragged out of.',
      'A paste keeps its text and the line breaks at its end, neither trimmed nor added to (line endings become LF). Enter is a line break: commit with Ctrl or Cmd with Enter. A multiline secret says “N lines, N bytes” under itself, against maxBytes when given, so a covered paste can be seen to have landed; it is invalid past the limit. A paste that would pass maxBytes is refused whole, never cut: nothing goes in and an alert says how big it was and by how much it would pass. Clear empties what is typed.',
    ],
  },
  SensitiveValue: {
    summary:
      'A stored value that the page does not hold until a person asks for it: a fixed mask and its size, then Reveal, Hide and Copy.',
    guidance: [
      'Give the value a label, the name of what is stored, and a resetKey that holds everything the read depends on: where it is read from (the connection and the scope), which stored thing it is (its name and its identity, so that one made again under the same name is another), which entry of it, its version, and the context it is read for. A value that is shown is kept for as long as the key stays the same, so a part of the read that is left out of the key leaves the old value on the screen beside the new source. The names of Reveal, Hide and Copy are built from the label; a new key or another label covers a value that is shown again, in the render that carries it, and drops and cancels a read that was out.',
      'Pass reveal to allow Reveal. The part calls it once for each press and never before, and keeps what it resolves to in its own state and nowhere else: keep none of it in your own state, your queries or a log. The press is the consent, so there is no dialog. Without reveal there is no button, and the mask and the size remain.',
      'reveal is handed a signal, which is the value’s time: it is aborted when the value is covered again for whatever reason (Hide, a new resetKey, the part leaving, its page hidden). Hand it on to the call that reads, so that a read that is still out is cancelled at its source and the host does not go on to read and deliver the value; a read that honours the signal rejects with its reason, and the part takes that for no failure.',
      'The mask is fixed and says nothing of the length. The value is in no attribute, name or tip, and in nothing a tooltip copies; it is one read-only field that a keyboard can reach and select in. A value of many lines is held whole in a bounded field that scrolls.',
      'Set encoding to base64 when reveal resolves to the base64 text of the value: readable UTF-8 is shown as text, and bytes that are not text show their size while Copy writes the base64 text.',
      'Pass unavailable with the reason when the person cannot reveal the value: Reveal stays where it is, focusable, with a lock and the reason as its tip and description. A read that fails says that it failed and never why, because the cause could hold the value; give the caller’s own message through unavailable when the cause is known.',
      'The value is covered again on Hide, on a new resetKey, when the part leaves and when the page it is in is hidden (a hidden Activity). Copy is offered only while the value is shown, copies exactly it, and says Copied only after the clipboard has taken it.',
      'The part carries data-ov-sensitive. The tooltip honours it: it says nothing from the text of an element that holds the part, unless the caller named that element with data-ov-full. A snapshot or a recording of the window should leave the content out for it; none reads it yet. It is not an input: use SecretInput to set a value.',
    ],
  },
  SearchField: {
    summary:
      'Search from a toolbar with a controlled query, a clear action, and an optional in-content match count.',
    guidance: [
      'Give label a target, such as “Search items.” The placeholder defaults to that label. Keep query state and any debounce in the caller.',
      'Use onValueChange for edits and clears. Enter calls onSubmit when supplied, so a deferred search can run now.',
      'Inside a DataView the field is pending while the collection loads: it keeps its place and stays editable (focus and text work), with its edge drawn as unavailable and busy marked. What is typed is a draft: apply it when the rows arrive. Outside one, set pending yourself.',
      'Escape clears a nonempty query; empty Escape reaches the page. The pointer clear button restores input focus and adds no tab stop.',
      'Pass count for an in-content result such as “3 of 12”; pass an empty string to keep its lane reserved. For invalid queries, use invalid and put the explanation in the count lane.',
      'When a key you handle focuses a surface’s search field (with focusSearch), wrap the surface in SearchShortcutProvider and give it the keys and the surface’s ref: that field shows them while it is empty and not focused. The provider binds no key.',
    ],
  },
  Select: {
    summary:
      'Choose one value from a short list of text options. The browser supplies the menu and keyboard behavior.',
    guidance: [
      'Use Field or a standalone label. Pass options with distinct string values and plain-text labels; pass disabled on options users cannot choose.',
      'Keep value controlled and apply changes through onValueChange. Use placeholder for an unmatched value, not as a selectable option.',
      'Use width="normal" for an intrinsic settings-row width or fill to span the slot. Use mono for identifiers.',
      'readOnly and disabledReason keep the control focusable but prevent opening or changing it. Use Field help or a message to explain the restriction.',
      'Use RichSelect when each option has a mark, a second line, or a reason it cannot be chosen; Select’s options are text.',
    ],
  },
  RichSelect: {
    summary:
      'Choose one value from a short list whose options carry a glyph or an image, so a person knows each by its mark.',
    guidance: [
      'Use it where a plain text option would lose what tells the options apart, such as a plugin by its icon or a kind of credential by its glyph. Use Select for options that are only text.',
      'Inside a Field the Field’s label names the select and its list; standing alone, name it with label. Own value and apply changes through onValueChange: a choice applies at once and the list closes.',
      'Give each option a distinct string value, a plain-text label, and a visual: a registered glyph in a tone, or an image on the window’s own origin. Add a description for a second line, or disabledReason to keep an option listed but unavailable; it cannot be chosen and says why.',
      'Use placeholder while nothing is chosen. It is not an option and cannot be chosen.',
      'The list is the value picker’s popup in one-choice mode, in the top layer so it works inside a dialog. It opens on the chosen row, which is ticked; the arrows open and move, Enter and Space choose, Escape closes and returns the focus.',
      'Give search a name when there are too many options to read: the list opens on a field that narrows it by label and second line. Every character, a space too, is the field’s then, and Enter chooses. Use meta for a few muted words at the end of an option, such as its kind and place; they give way before the label.',
      'Typing the start of an option’s label goes to that option, as in a native select: a closed select chooses it and stays shut, an open list moves to it and Enter chooses. The same letter again goes on to the next option that starts with it, and an option that cannot be chosen is passed over.',
      'It is one Tab stop in every engine: it names tabindex 0, as Button does, because WebKit leaves a button that names none out of the Tab order.',
      'readOnly and disabledReason keep the control focusable but prevent opening or changing it. Use Field help or a message to explain the restriction.',
    ],
  },
  Toggle: {
    summary: 'Use a switch for a binary setting that applies immediately.',
    guidance: [
      'Keep checked in the model and apply onCheckedChange immediately. Keep the Field label or standalone label the same in both states.',
      'The switch has one tab stop. Enter and Space request the opposite state, and assistive technology reads the current checked state.',
      'Use disabledReason for an unavailable change or readOnly for a fixed value. Both keep the switch focusable without letting it change.',
    ],
  },
  SegmentedControl: {
    summary: 'Choose one option from a few joined buttons, such as a view mode.',
    guidance: [
      'Name the choice with label. Own value and update it in onValueChange. Give each option a stable value.',
      'Use text labels, with an optional icon. An icon-only option needs a tip, which is its accessible name.',
      'The group is one Tab stop. The arrows move to the next available option and choose it; Home and End go to the ends. It scrolls sideways instead of wrapping.',
      'Use disabledReason on an option to explain why it cannot be chosen. Arrows skip it, and the tooltip and description say why.',
    ],
  },
  LayoutSwitch: {
    summary: 'Switch a page between its layouts, such as cards and a table.',
    guidance: [
      'Use it where one page arranges the same things, with the same actions, in two or three ways. A choice of what a section shows is a SegmentedControl; another question is another tab.',
      'Give page its name: the group is “Layout of <page>”. Name each layout with one noun that says what it shows, with a glyph and, if useful, a one-sentence hint for its tooltip. The first layout is the default.',
      'Own value and keep it for the person; apply onValueChange at once, and keep what is open, typed or selected above the layouts. The group is one Tab stop and the arrows change the layout.',
      'Under 620 px of its nearest size container only the glyphs are drawn, with the same names: give the page, or the row the switch stands in, container-type: inline-size. Place it at the end of the page’s tab row, or before the page’s commands.',
    ],
  },
  FieldPath: {
    summary: 'A dotted object path as code, which keeps its last part when room is short.',
    guidance: [
      'Give the path with keys in brackets. Give more the other paths the same thing names: they are counted and listed in the tooltip.',
      'Short of room, the containers give way first, then the domain of a key, then the end of a long key; the fit never cuts the last part.',
      'It is one line high and fits a table cell or a sentence. For a file path or a name use MiddleEllipsis.',
    ],
  },
  SwatchPicker: {
    summary: 'Choose one color from a short row of data-palette swatches.',
    guidance: [
      'Give each option a color from the data palette and a name such as “Blue” as its label. Name the group with label, or put it in a Field.',
      'Own value; null means the default color and checks nothing. onValueChange is not called for the color that is already chosen.',
      'Give palette for another set of hues: tone for the eight visual tones, identity for the fills of an identity. Give auto for the choice of no color of one’s own, which shows the color that would then be used.',
      'The chosen swatch shows a ring and a check mark, so color is never the only cue. The group is one Tab stop; arrows only move focus, and Enter or Space chooses.',
      'A swatch with disabledReason stays reachable and explains itself in its tooltip and description. Offer the command that returns to the default color beside the picker.',
    ],
  },
  GlyphPicker: {
    summary: 'Choose one glyph from a searchable grid, with pictures of your own beside them.',
    guidance: [
      'Offer the glyphs that make sense in glyphs; without it the whole registry is offered. Add a picture as a choice before them or trailing after them, each with an id that is no glyph’s name and a label.',
      'Own value; null checks nothing. onValueChange is not called for the value already chosen. Give tone to draw the glyphs in the color chosen for them.',
      'Name the group with label, or put it in a Field, which also describes and locks it. The grid is one Tab stop; arrows only move focus, and Enter or Space chooses.',
      'A choice with disabledReason stays reachable and explains itself. Give search the name of the search field, and actions for commands beside it.',
    ],
  },
  ChoiceCards: {
    summary:
      'Choose one thing among many from a gallery of cards in titled groups, each card a tile, a title and one line.',
    guidance: [
      'Use it where the choice is the whole of a step and a plain list would lose what tells the options apart: a kind to make, a template to start from. For a few options that are only words use SegmentedControl or Select; for a choice among many options with a mark on each use RichSelect.',
      'In a form, set layout="form" for a few choices that each need a word of what they do: compact cards of 160 px at the least with a plain glyph, the chosen one filled. A single group needs no title there; the label names it.',
      'Name the group with label. Own value (an empty text is none) and apply onValueChange. Group the cards by what they are, give each a stable value, a plain-text title and one line that says what the choice is, and a visual: a registered glyph in a tone, or an image on the window’s own origin. A mark of your own, such as a brand mark, goes in lead.',
      'The group is one Tab stop: the chosen card, else the first that can be chosen. The arrows, Home and End move through all the cards in the order of the page and choose the card they reach; Space or a click chooses; Enter or a double click chooses and calls onActivate, for the step that goes on with the choice.',
      'The chosen card has a ring and a check mark, so color is never the only cue. A card with disabledReason stays in its group, reachable by the arrows, and says why in place of its description and in its tooltip; it is never chosen.',
      'Search belongs to the caller: pass the groups that match, and show an empty state when none does. A group with no card draws nothing, and no card at all draws nothing.',
    ],
  },
  Checkbox: {
    summary: 'A native checkbox for a choice that is kept with a form’s other values.',
    guidance: [
      'Own checked and apply onCheckedChange. A click on a mixed box asks for true. Use "mixed" for a choice that covers some of a set.',
      'Give it a label. Without one the box is bare, and a Field’s label names it.',
      'Use readOnly for a fixed value, or disabledReason for an unavailable change. Both keep the box focusable without letting it change; show the same reason where the user reads the page.',
      'Use Toggle for a setting that applies at once.',
    ],
  },
  FileButton: {
    summary: 'A button that opens the system file picker.',
    guidance: [
      'Label it with a verb in sentence case, such as “Import image…”. It is one Tab stop and reads like a button.',
      'accept filters the picker; it is not a check. Validate, read, and limit the files in onFiles, which receives at least one file and never none.',
      'Use multiple to allow more than one file. The same file can be picked twice in a row.',
      'Use busy while the caller works on the files, and disabledReason to explain why the button is unavailable. Either stops the picker from opening.',
    ],
  },
  ScopePicker: {
    summary: 'Search and switch the active scope of a workspace or view from its toolbar.',
    guidance: [
      'Use useScopePicker to connect your trigger to the popup. Mount ScopePicker only while the hook supplies popup props.',
      'Give each option a stable ID and a meaningful label. Supply its current state and the reason when a choice is unavailable.',
      'For multiple scopes, supply many.chosen and update it in many.onChange. Name the All choice explicitly; an empty selection represents that choice.',
      'Use ValuePicker instead when the choices filter results rather than change the scope of the view.',
    ],
  },
  ValuePicker: {
    summary:
      'Choose several values from a list that may be long, with a trigger, a search field, and checkable options.',
    guidance: [
      'Name what is chosen with label. Own value, the chosen values in the order they were chosen, and replace it in onValueChange. Each change applies at once and the popup stays open.',
      'Use allOption for a filter that means no narrowing, such as “All platforms”. It is the first row and the trigger’s text while nothing is chosen; otherwise the trigger says “None selected”.',
      'Give options a description for a second line, or disabledReason to keep an option listed but unavailable. The search reads label, description, or the reason.',
      'Focus stays in the search field: Up and Down move through options, Enter chooses, Escape closes and returns focus. Turn searchable off for a short list.',
      'Use Select to choose one value. Use disabledReason on the picker when it cannot change.',
    ],
  },
  ListFilterBar: {
    summary:
      'Search and filter a list from one row, with a shared panel for editing several fields at once.',
    guidance: [
      'Give each field a stable ID and a readable label. Use a visual or a description when it helps people distinguish fields or choices.',
      'Own the search, selection and pins. Use the primary field for the most common question. Pinned and applied fields occupy the available row; the Filter button always opens the full catalog.',
      'Inside a DataView the bar is pending while the collection loads (or set pending yourself): the Filter button and the pinned fields stay where they will be, unavailable and still Tab stops, open no panel, change and remove no filter, and an open panel is dismissed. The search beside it stays editable (see SearchField).',
      'Provide the editor for each field. Keep controls available for additional values while other fields are open. Clearing filters must not change scope or pin preferences.',
      'Return only selections the reader can still see. The preview distinguishes keys, conditions and exact values, including an empty string; do not decorate literals with quotes or expose withheld operands in a tooltip.',
    ],
  },
  PagedPicker: {
    summary:
      'Choose some of the rows of a catalog too big to hold, from a button that opens a dialog that asks for one page of rows at a time.',
    guidance: [
      'Name what is chosen from with label, and say the choice in trigger, such as “20 of 340 items”. Own selection, and replace it in onApply: the draft is reported on Apply, and when the dialog closes by a press or the focus leaving it, never on Escape or Cancel.',
      'Answer loadPage with a page of rows, a next cursor, and on the first page the total, the matching count and the first values of each dimension. The picker never holds the catalog; every query and every page is a call, and the signal aborts a call that is no longer wanted.',
      'A selection is small however many rows it chooses: rules (a text and filters), include for rows named, and exclude for rows left out. Evaluate the same rules in your catalog when you resolve it. A selection names at most 5,000 rows.',
      'Give dimensions to filter by, with loadFacetValues for a dimension that has more values than come with the first page, and states for a state filter. Add limit, raiseLimit and footer when the choice is held to a number.',
      'rowActions gives a row a menu on right press or Shift+F10; mount a MenuHost for it. Use ValuePicker for a short list held in memory.',
    ],
  },
  SourceChips: {
    summary:
      'A strip of toggle chips for the sources of a log, one for each while they fit the row, and one summary button that opens a picker when they do not.',
    guidance: [
      'Give sources and shown, the ids that are on, and answer onShownChange by changing shown at once. A press is reported 300 ms after the last as the net change, on and off; Show only this and Show all report at once, with an action that says which.',
      'Pass a PagedPicker as picker: its trigger is the summary’s text and the strip is where it opens from. Give total when the listing is only part of the catalog, or partial when the producer cannot count it; the strip is then the summary at any width.',
      'Inside LogView, give the strip as the sources slot: its chips say the same words in the same hue as the Source column. A state is never colour alone: a glyph and the producer’s reason say it.',
      'Right press a chip, or press Shift+F10, for its menu, and add entries with menuItems; mount a MenuHost for it.',
    ],
  },
  SchemaForm: {
    summary:
      "Draw a form from a schema's fields, for an object the page did not shape. The caller owns the draft; the form reports it and sends nothing.",
    guidance: [
      'Pass fields (the field model), value (the draft, an object of JSON data) and onValueChange. The form keeps no store and makes no call: it reports the next draft at every change, and to onSubmit the draft (value) and what the person changed (changes: a set or a remove by JSON Pointer; a field that is not drawn keeps in value what it held or what the person left in it before it was hidden, and is never a change, nor is a member no field describes). As a JSON Patch, set is add and remove is remove; a list that had an element added or removed is one set of the whole list, whatever its final length, and a list edited in place gives one change per changed element by index. As a merge patch, set is the member and remove is the member set to null; a change under a list index means writing the whole list from value, since a merge patch cannot address an index. Pass the draft it last gave you, not a new copy on every render, and keep fields stable until the schema changes: each is read once for its identity.',
      "The field model, the draft and the errors are untrusted and are each read once into data of the form's own within SCHEMA_FORM_BUDGETS. A getter is refused and never runs, an inherited member is not read, and an inconsistent shape (a name twice, a field both read-only and write-only, a condition with no test, a choice of the wrong type, a draft that holds itself) is refused with a sentence that says where. Nothing is cut: a model or a draft over a budget is refused whole. Text a caller wrote is drawn with a control or bidi formatting character as its escape.",
      'Read-only fields are not drawn. A write-only field, and every field under it, is a secret: a text is a secret input, any other value is not edited here, a list of secrets is not edited here, and no default is drawn or kept. A list whose element is a secret is not edited (no Add or Remove) and counts as a secret. A secret the draft holds is never put in the document: the input says "Saved · hidden", the draft keeps the caller\'s value until a replacement is typed, and Escape or emptying the field goes back to it (a supplied null stays null). A saved secret has a Clear command, the one way to drop it: the member is removed, or set to null when the field is required and may be null; Keep saved undoes it. A secret is a change only once replaced or cleared, and an error on a secret is drawn as "This value was not accepted.", since the caller\'s sentence may quote it.',
      'Any other default is the placeholder of its field and is never put in the draft: the draft has a value only once one is typed. An empty text is a value, apart from no value: an optional field that has a value, and an optional object or list that is there, has an Unset command that takes the member away with everything the form held under it (typed text, rows, errors). An element of a list that is cleared stays, and goes only with Remove; the elements keep their identity, their typed text and their errors when one before them is removed, and a list emptied of what the person added is absent again when the draft did not have it. Members of the draft that no field describes are kept as they are.',
      'Give an object field additional (and the form itself the additional prop, for the top) to take members by name, as JSON Schema additionalProperties does: each is a row of a name and a value, with Add and Remove. A name is checked (not empty, not a field of the object, not used twice); a value is entered once its name can be used, and a row counts against SCHEMA_FORM_BUDGETS.controls from the moment it is added. An error under a write-only field is drawn as "This value was not accepted." whether or not the field has anything to draw. A field with no types takes any JSON value, typed as JSON text and checked as it is typed; a number in it that a JavaScript number cannot keep exactly is refused. A text field of several lines sends with Ctrl+Enter or Cmd+Enter.',
      'A number is kept as it is typed (1. on the way to 1.5, and -0), and one a JavaScript number cannot keep exactly (9007199254740993, and any whole number past the safe range, such as 1000000000000000100) is refused with a sentence and holds the submit back: the form never rounds a value. The same holds for a number in a JSON value, whose text is refused before it is read when it is longer than SCHEMA_FORM_BUDGETS.valueText.',
      'A conditional field is drawn while one of its conditions holds in the draft (paths are from the top of the draft). The value of a field that is not drawn stays in the draft: the form edits only what it draws. A field the form cannot edit, or a value that is not what the schema says, is named and left alone.',
      'Pass errors by JSON Pointer of the field. Each is drawn on its field and named to a screen reader; one that no drawn field takes is drawn above the form. Pass submit for the lane at the end, or draw your own command: the form does not submit anything itself. Enter in a field and the command go through one gate: nothing is submitted while the command has a disabledReason or is busy, and a submit with a required field empty (empty text counts) or the text of a number that is not one, among the fields that are drawn, is held back with the focus on the first such field.',
      'The draft the form hands out is frozen and shares what did not change with the draft before it. A list has Add and Remove; a new element is empty text, 0, the first choice, an empty object or an empty list. A draft that needs more than SCHEMA_FORM_BUDGETS.controls fields drawn (every element of a list counted with what it holds) is refused with a sentence, and Add is unavailable once the next element would pass it.',
    ],
  },
  FormActions: {
    summary: 'The lane of commands at the end of a dialog, drawer, or form.',
    guidance: [
      'Pass the form’s main command as primary, up to two secondary commands, and cancel. They render in that order, with the primary last and filled.',
      'Label commands with sentence-case verbs, never with a count. Use disabledReason on a command that cannot run; it stays in the Tab order. busy marks a command in flight without changing its label.',
      'Use tone="danger" when the primary removes or loses something. Use lead for a short muted note or operation state at the start of the lane.',
      'autoFocus is for dialogs only: use cancel where the safe answer should be under Enter. The lane has no label; the dialog or form around it provides one.',
    ],
  },
} satisfies Record<string, Guide>;
