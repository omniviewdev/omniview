import type { Guide } from './catalog.ts';

export const entries = {
  EmptyState: {
    summary: 'Explains why a surface is empty and what can appear there.',
    guidance: [
      'Name what is missing in the title. Use the hint to explain what appears here and how it gets here.',
      'Offer one action only if it leads out of the empty state.',
      'Use compact in shallow surfaces to replace the icon box with a bare glyph and the caption with body text.',
      'The owning view controls placement, announcements, and focus.',
    ],
  },
  Pipeline: {
    summary:
      'Show the stages of one run, including parallel branches, joins and the outcome of each stage.',
    guidance: [
      'Give each stage a stable, unique id, a label, the current status in the source’s words and a role. Use elapsed only for a measured duration. Progress with queued is waiting, not work in flight.',
      'Put independent peers in a column. Omit from to depend on the entire preceding column, name specific ids there for a branch, or pass an empty array for an independent stage. Use GraphCanvas for arbitrary dependencies and Timeline for actual overlap.',
      'Try Live playground to edit data and play the run. Arrows explore a branch. Activate a stage to pin it, then use Follow live to return to the latest stage. Pinning selection does not stop updates.',
      'Pass selectedId and onSelect from your own state, or call usePipelineSelection(currentId) once above Pipeline, PipelineTree and Timeline. Pass following and onFollowingChange to FollowLive. Key the owner by run ID so a pin cannot leak into another run.',
      'The caller owns the clock. Set live only for current observations, never for pause, history or gaps. Up to three active loaders turn. Update only changed stages and their columns. Keep other references and callbacks stable.',
    ],
  },
  ProgressBar: {
    summary: 'A thin track for measured progress or work with an unknown total.',
    guidance: [
      'Name the work with label. It is not visible, so place any visible status beside the bar.',
      'Pass a percentage for measured work or indeterminate when progress cannot be measured. Use valueText for units such as “2 of 5 files”.',
      'Keep the last measured value when paused. The paused prop changes the fill and stops motion; supply the paused status yourself.',
      'Indeterminate progress uses a stripe by default. Set indeterminateMotion to sweep for a moving segment. Both respect reduced motion.',
    ],
  },
  ActivityTrack: {
    summary:
      'How far a piece of work of many parts is: finished, under way, failed and set aside, on one thin track.',
    guidance: [
      'Name the work with label. It is not visible, so place the name and the status beside the track.',
      'Pass total and the count of each part with its word. The parts are drawn in one order, finished first, whatever order they come in; what is left of the total stays empty. Up to 16 are drawn piece by piece, more by their share.',
      'Leave total out when nobody knows it: the track is hatched and claims no value. Use valueText for units such as “2 of 5 files”; without it the counts and their words are the value and the tip.',
      'Set still when the counts are the last that were seen, as for paused work or a source that is silent. Nothing in the track moves by itself.',
      'Use ProgressBar for one measured share, and StackBar for amounts with a legend.',
    ],
  },
  PanelBody: {
    summary:
      'The body of a panel over data that is read late: the content, or one picture of why there is none.',
    guidance: [
      'Put it in a SectionCard with rows, and pass it what useBinding returned as read. It draws loading, not shared, no access, not known, failed with Retry, and the content; the card keeps its height through all of them.',
      'Let select answer the value, absent where the data says the thing is not there, or notKnown. Do not write `?? absent` for a value you could not see: none is believed only in a read that is all there, and a record with a value left out proves nothing.',
      'Give empty as what there is none of, such as “No limits”. children draws a value; returning nothing draws not known.',
      'When the data was read, Partial and Retry stand under the content, so nothing above them moves.',
    ],
  },
  LoadingRegion: {
    summary:
      'The placeholder of a region whose content waits for data and has no table: static bars after 250 ms.',
    guidance: [
      'Put it in the body of a view and keep the view header, tabs and commands outside it, drawn in every state, so nothing moves when the data arrives. In a ViewFrame it is the body.',
      'Name what loads with label; the busy status says "Loading <label>". Give lines as many as the content has when the shape matters.',
      'The region adds the 250 ms delay, so a fast read never flashes one, and honours reduced motion.',
      'A table loads through DataTable and DataView instead: they keep their header and draw placeholder rows as tall as real rows.',
    ],
  },
  Pending: {
    summary:
      'A word or a Status that the stylesheet shows 250 ms after it mounts, so a quick read never flashes it.',
    guidance: [
      'Use it for an indicator that is mere text or a Status, such as “Reading connections…”, where the wait has no end the view needs to know about. It is in the page from the start and costs no state, no timer and no render.',
      'The stylesheet shows it 250 ms after it mounts with a 150 ms fade; under reduced motion it appears at 250 ms with no fade. A load that is faster than that never shows it.',
      'Use usePendingVisible instead where the wait has an end that decides whether the indicator shows at all. Use LoadingRegion for a region of placeholder bars.',
      'Props are closed: children only, no className and no style. data-* passes through.',
    ],
  },
  StaleIndicator: {
    summary: 'The warning glyph a page shows when its rows may be out of date.',
    guidance: [
      'Name what may be out of date and what to do about it in label. The glyph draws no text; label is its accessible name and its tooltip.',
      'Mount it for as long as the data is out of date. It appears once it has stayed mounted for graceMs (STALE_GRACE_MS by default), so a change that finishes sooner is never seen. Pass graceMs={0} when the caller already knows how long the data has been stale.',
      'Keep the rows on screen; the indicator never replaces them. It is a Tab stop so a keyboard can show its tip, and the focus passes to the next control when it goes.',
      "It is not a live region. Say the label once in the page's own status when it appears.",
    ],
  },
  Meter: {
    summary:
      'A quantity against a scale: amounts stacked from zero, lines across the track, an open end, and the value beside the bar.',
    guidance: [
      'Give the meter a label for what is measured and max for the value of a full track. Pass the same max to meters that are compared, so that equal amounts are equally long.',
      'Each part has a label with its number in words, which is the part’s tip and a piece of the accessible name. An amount that is derived or assumed is drawn as stripes with hatch. A mark is a line across the track for a bound or a peak, dashed when it is not met yet.',
      'Use end="open" when the quantity has no upper bound: the empty track and the last 16 px of the amounts fade out (so an amount that reaches the end still reads as open), and the marks stay whole. Amounts and marks beyond the track stay on it.',
      'The size is micro (4 px, one mark, no word inside), standard (12 px) or tall (24 px, where a part can print its text while it is wide enough). Put the value in valueText, in the caller’s words and unit, and give meters of one column the same valueWidth (4, 10 or 18 characters) so that their tracks end together; a longer value widens its column and is never cut.',
    ],
  },
  LevelMeter: {
    summary:
      'A level on a short scale: pips in a row, the first of them filled, and the level in words.',
    guidance: [
      'Give the meter a label for what is measured, the level, max for the steps of the scale (one to ten, one pip each) and a caption that says the level in words. It reads as a meter whose value text is the caption and the position on the scale, such as “Baseline, 2 of 3”.',
      'Pass tone for a data hue or the state the level means. The caption is what says the level, so the colour is never the only cue. A fraction of a level is rounded to a whole pip, and a level off the scale stays on it.',
      'It is as wide as its pips and its words: put it in a line of text or a table cell. Use Meter for a quantity against a scale, and ProgressBar for work that is under way.',
    ],
  },
  AxisHead: {
    summary:
      'A time axis in a column header with one line over the body of the table, moved by the pointer or by keys.',
    guidance: [
      'Imported from @omniviewdev/kit/cells. Make the cursor with useAxisCursor, give it to the head of the column and its domain to the lanes of the column.',
      'Read the time with value or subscribe: nothing renders while it moves.',
    ],
  },
  Timeline: {
    summary: 'Rows of durations, waits, windows, ticks at a cadence and marks on one axis.',
    guidance: [
      'Give the timeline a label, the domain of its axis, a format that writes the number of a tick and the unit once. Each timeline has its own axis, with three to five ticks on 1, 2 and 5 times a power of ten and the unit after the last.',
      'A row has a label, an optional code chip in meta, spans, a cadence, marks and a value at its end. A span is a bar for work, hatch for a wait or bracket for a window; set open on a span that is still going on. A window is a line through the middle of the row with a wall at each end, so it is on the line of the ticks it counts and of the marks of its row; a mark that stands at its end caps it, and the line ends in the glyph, which stays at its place. A cadence is one box that repeats a tick up to the end of the axis, however small its step (ticks closer than 4 px are thinned to every k-th check), so never build a node for each tick.',
      'For an axis that is not decimal, such as the hours of a day, give the distance of the ticks in tickEvery. Write a short word or number in a span with text, such as the count that a window allows: the span is then as high as a line. It is for the eye, so its label says the same.',
      'Give the timeline a caption to name a group of rows in the empty cell of the axis row, left of the ticks and on their line (“Start”, “Run”, “Stop”): it is for the eye and is not read, so give the label the same words. Stack timelines with a gap of 16 px, so that each axis is nearer its own rows than the rows above it.',
      'Give every span, mark and cadence words: they name the row with its label. A row is an image unless you pass onSelect, when each becomes a button. Use selectedId for the chosen row. The now line has its own label.',
      'Use visual and depth to locate a row, value and status for its verdict, and duration for elapsed time. Set live for a current observation: only one open progress glyph turns. Keep unchanged rows stable and advance now without rescaling on every update.',
      'See Live playground under Pipeline for a shared selection. Use the same IDs in each view. Durations describe observations, not dependency order: spans can overlap even when the stages occupy separate columns.',
      'For recordings, call usePlaybackStep once above the views with an observation id, durationMs, playing and onAdvance. Pass playback={{ clock, to: next.at }} even when paused. The playhead and open bars ending at now.at travel together. Pausing holds the fraction; changing speed preserves it. Keep the domain stable. Increment the id on reset, even within the first step.',
      'Only interpolate known intervals. Omit playback on gaps, snapshots and live feeds with an unknown next timestamp. Values, accessible names and verdicts change only when the next observation arrives. Reduced motion shows those observations without travel.',
      'To align stacked timelines, match labelWidth and metaWidth and use the same optional columns in each. A column appears when any row uses it. Values take 72 px, or 100 px with a status glyph. Duration adds a separate 56 px column. Spans and marks are clipped to the domain.',
    ],
  },
  Sparkline: {
    summary:
      'A line of recent samples, as small as a line of text, for the trend of a value beside its number.',
    guidance: [
      'It is an image: give it a label that says what the line is and what it spans, such as “Host CPU, last minute”. It draws no text and its name does not repeat the newest value: print the number beside it in a Readout, so a screen reader does not hear it twice.',
      'Pass the samples oldest first. The newest is on the right edge and carries a dot. A value that is not a finite number is a gap in the line, never a zero; one sample is a dot and none is the baseline, so a row keeps its shape while it waits for data. Give capacity, the length of a full series, so that a series that is not full grows from the right and the time scale never stretches.',
      'The scale is zero by default, so lines of one kind of load compare; give max for a value with a natural top, such as 100 for a percent of one core, or the next hundred above the peak for a load that can pass it. Use scale="fit" for a value that hardly moves, a size that creeps, where the slope is the news; its range is never less than a tenth of the value, so a change of a hair stays small.',
      'Use a data hue for each series, or info, success, warning or error to show a state. The label identifies the line without colour. The width is 48, 64 or 96 px and the height is a line of text; nothing moves.',
    ],
  },
  Readout: {
    summary:
      'A number in a slot of fixed width, so the values of a column, or of a row of lines, end at the same edge.',
    guidance: [
      'Use it for a value with its unit that sits in a column or beside a line: “12%”, “196 MiB”, “54 /s”. Put it before the Sparkline it belongs to: the number is read first, it sets the baseline of the row, and the lines start at the same place in every row.',
      'The slot is short (six characters, the default), medium (nine) or long (twelve): wide enough for the longest value of its kind. The figures are tabular and end at the slot’s end edge, so the values line up by their last digit. A longer value widens its slot and is never cut.',
      'It holds one line of text and is not interactive. For a label with its value use KeyValue; for a number a person edits use NumberInput.',
    ],
  },
  Stat: {
    summary:
      'One value of a dashboard: a muted label over a large number, its unit, a note under it and an optional trend; StatStrip lays several out in a row.',
    guidance: [
      'Give each value a label that says what it is and the value as a number (grouped by thousands) or its short text, such as “9.2k” or “37%”. Put the unit in unit, not in the value, so the number keeps its size and the unit stays muted. Put what the value is made of or compared with in note: “32 segments · 9 zones”, “+18% vs yesterday”.',
      'A value that is not known is absent or null: it is drawn as the dash of MissingValue, never as a zero. A tone colours the value only; the label still says what the value is.',
      'A trend is the recent samples of the value, drawn as a Sparkline under it; its label says what the line is and what it spans. A StatStrip draws trends only when every value has one, so the values of a row line up.',
      'Name the StatStrip with label. It fits as many columns as there is room for at 140 px; columns fixes 2 to 6 of them, and they step down when the strip is narrow. For facts with labels in rows use KeyValue; for a compact line of statuses, values and facts use StatusSummary.',
    ],
  },
  BarList: {
    summary:
      'Labelled horizontal bars on one scale: a label, a bar and a figure on each row, in columns the rows share.',
    guidance: [
      'Name the list with label. Give each row a label, the amount and the figure in your words and unit in valueText (the amount, grouped by thousands, by default). Sort the rows as the list reads, the largest first for a top list.',
      'The scale is max, or the largest amount when there is none. Lists that are compared pass the same max, such as 100 for percents. An amount beyond the scale fills the track.',
      'Use a state tone for a level, such as error for a nearly full pool, or a data hue for a series. The figure says the number, so the bar never says it by colour or length alone; the track is hidden from assistive technology.',
      'Set mono for labels that are identifiers. A long label is cut at its end with its whole text as the tip. Give a row to when it opens what it measures: the row is then one link. For one quantity against a bound use Meter; for the parts of one whole use StackBar.',
      'Give a row parts instead of a value to split its bar, such as errors then warnings: each part has a label, an amount and a tone, the row’s amount is their total, and its bar is named by each part’s words and figure. Put the figures in your words in valueText, such as “2 · 3”.',
    ],
  },
  StepStrip: {
    summary: 'Steps in the order they ran, each with a glyph, a count, a word and a name.',
    guidance: [
      'Give one to six steps a name that is unique, a count and a word for what became of them; give of when the count is a part, as in 1 of 6.',
      'Give a role so that a failed step has its own glyph and word as well as color. Give icon for a step that has no verdict.',
      'The strip wraps between steps and never inside one. For stages with their own details use Pipeline.',
    ],
  },
  StackBar: {
    summary:
      'The parts of a whole in one segmented bar, with an optional key under it: capacity by kind, placement by zone.',
    guidance: [
      'Name the bar with label. Give each part a label, its amount and a tone; parts are told apart by their tone and their words, so give every part its own. Put the figure in your words and unit in valueText, such as “62 tasks”.',
      'By default the parts fill the track in their proportions. Pass max for a scale of your own, such as the desired count, and the rest of the track stays empty. A part of zero has no segment and keeps its item in the key.',
      'The bar is one image named by its label and each part’s words, figure and share, which add up to 100; each segment’s tip says the same. Ask for the key with legend: row under a card’s bar, column for one item a row with its figure at the end.',
      'Use legend line, and pending while the parts are read, where the bar stands above other content: it then has one height from the first frame, whatever it holds.',
      'Use size micro, without a key, in a table cell. It draws on the track of Meter; for an amount against a bound use Meter.',
    ],
  },
  CapacityMap: {
    summary:
      'Things by what they hold and what takes it: disks with their volumes, hosts with what runs on them.',
    guidance: [
      'Give the map a label, its groups in a steady order, and a step: the size of one column, a constant of the domain such as 2 cores or 4 TB. A tile is as wide as its size, so it keeps its width while others come and go. Choose a step by which the largest unit fits; one that is wider than the map is cut and writes its amounts at its end.',
      'Give a unit its size, the amounts in your words in valueText, and its parts or the amount that is used. Parts are packed by what they take, and used without a part for all of it fills the rest plainly. Leave both out when nobody knows: the unit is hatched, never empty. More than its size is marked at its end.',
      'Give a state only to a unit that is not as usual: a label, a tone and an icon, since the colour of an edge alone is not seen by everybody. Set passing on what comes or goes. The state is part of the name of the unit.',
      'Use the form strip for some hundred units, or for a row of a list with a Meter in aside. Use dim for the units a search or a filter does not mean, and marked or faint on a part. Put a Legend under a map that uses more than one hue.',
      'Pass onSelect to make each unit a button. The map is one Tab stop: Left and Right go to the next unit, Up and Down to the row above or below. Give a group to when it is a thing with a page: its name is then the link, and is the first stop of its group. Pass cardOf for a card on rest or on keyboard focus, and show the same facts where a chosen unit is described. Keep both functions stable.',
      'For the parts of one whole use StackBar, for one amount against a bound use Meter, and for two dimensions of the same measure use Heatmap.',
    ],
  },
  WorldMap: {
    summary:
      'Places on a map of the world: land as a grid of dots and a circle for each pin, sized by its value: where requests enter, where sites are.',
    guidance: [
      'Name the map with label. Give each pin an id, a latitude, a longitude and a label, and its amount as value with your words and unit in valueText.',
      'The largest pins are labelled where a label fits without meeting another; maxLabels limits how many. Every pin says itself in its tip and in the list for assistive technology.',
      'A tone never says something alone: put the state in valueText too. The map shows latitudes 80 to -58; a pin outside it is in the list only.',
    ],
  },
  Donut: {
    summary:
      'The parts of a whole in a ring, with a figure in the middle and an optional key: members by health, access by policy.',
    guidance: [
      'Name the donut with label. Give each part a label, its amount and a tone; parts are told apart by their tone and their words, so give every part its own. Put the figure in your words and unit in valueText.',
      'Put the figure that matters in center, such as “18/22”, and a muted word under it in centerNote, such as “healthy”. A part of zero has no arc and keeps its item in the key; parts that add up to nothing draw the empty track.',
      'The donut is one image named by its label, its middle and each part’s words, figure and share, which add up to 100; each arc’s tip says the same. Ask for the key with legend: column beside the ring, row under it.',
      'Sizes are 96, 128 (the default) and 160. For the parts of a whole in a row or a table cell use StackBar; for one amount against a scale use Gauge or Meter.',
    ],
  },
  Gauge: {
    summary:
      'One amount against a scale as a half ring, with the value and a note under the arch: reservation, a score, addresses in use.',
    guidance: [
      'Name the gauge with label; it draws no heading, so put it in a card or a row that has one. Give value in the unit of max, which is 100 by default, for a percent. Put the value in your words in valueText and what the scale is in note, such as “of 42 vCPU”.',
      'The gauge does not decide what a level means: give the tone your thresholds say, success, warning or error, or a data hue. Without one it is the accent.',
      'An amount beyond the scale fills the arc; one at or below zero draws none. A value that is not a number is no reading: a muted dash, never a zero.',
      'Sizes are 120 and 160 (the default). For an amount against a bound in a row or a table cell use Meter.',
    ],
  },
  LineChart: {
    summary:
      'Values over time: a line for each series on a time axis, gaps kept, optional areas and threshold lines, with a key.',
    guidance: [
      'Name the chart with label, saying what it shows over which span, such as “Egress, last 24 hours”. Give each series an id, a label, a tone and its points; the runtime’s prepared metric points are this shape, so pass a range result’s points as they are.',
      'A null value is a gap: the line stops and starts again, and a lone sample is a dot. Never fill a gap with zero. Pass range for the window you asked for, so that missing samples at its ends show as missing.',
      'Put your unit in format; a unit every tick repeats is printed on the top tick only, and the same words are used in the tips and the name. The value axis starts at zero unless min says otherwise; use max for a percent.',
      'Use area for the series the chart is about and dashed for a second reading of the same quantity. Add thresholds for an alarm, a budget or an objective, with words that carry their figure. The key shows for two series or a threshold; set legend to change that.',
      'By default the chart is one image with a tip for each displayed instant. For a trend in a table cell use Sparkline.',
      'For linked inspection, give each chart the same timeMs and one stable onChange callback: the readings come from the series, and a chart with no sample at that time shows none. To word the readings yourself, supply a summary and increasing stops. Include explicit gaps such as “11:22 · Requests not recorded”, and put each series of a reading on its own line. The reading is printed above the plot. onChange gets the time under the pointer and null when the pointer leaves. A click or a key holds the time while the chart has the focus, so that crossing a chart does not change it. Escape lets it go. Arrow keys step through readings, ten with Shift; Page Up and Page Down go a tenth of the way; Home and End reach the extremes.',
      'Offer the readings as a table: set view to "table" and put a SegmentedControl in the card’s actions. The table lists every instant of the window, unsampled, in the words of format, and a missing value is a dash whose tip says whether the series reported a gap or has no sample. Keep view with the time and the selection, so that switching loses neither.',
      'Give annotations distinct IDs and labels that say what happened. The chart puts the time or the span first. Intervals clip to the visible window. Select a label to isolate an event, or select it again to restore all events. Charts that share selectedId isolate the same event. A chart draws the latest 12 in its window and says when it left some out. Of more than four, the latest three labels stand and a button shows the others.',
    ],
  },
  BarChart: {
    summary:
      'Amounts per bucket of time: a bar for each bucket, stacked for two series or more, with zero, not recorded and no sample told apart.',
    guidance: [
      'Supply buckets that are already added up. Each point has the start of its bucket and the amount in it, and bucketMs is the length they share. The chart never bins or adds up over time.',
      'Report a quiet bucket as zero and one that was not recorded as null. Zero is a mark on the baseline, null is a dashed band, and a bucket with no point is left empty. In a stack a band means that the bar is not the whole amount.',
      'Stack only parts of one amount, such as 4xx and 5xx. The first series is at the bottom. For amounts that do not add up, use a chart for each.',
      'Use LineChart for a level or a rate that is sampled, and BarChart for counts of what happened in a span. thresholds, annotations, view and inspection are the same as in LineChart. The cursor takes a whole bucket, whose timeMs is its start.',
    ],
  },
  Treemap: {
    summary:
      'Compare parts of a whole by area and read the exact measurements in the matching list.',
    guidance: [
      'Supply columns in display order. Their areas sum to one. Within each column the tile areas also sum to one. A tile’s share is the reported share of the whole, not its fraction of the column.',
      'Use a nonempty tile id unique across groups. Duplicate ids or invalid partitions replace the drawing with an error. Each fraction must be between zero and one, and sums must differ from one by less than 1e-9.',
      'Own selectedId and onSelect together. Omit onSelect for a read-only list. Mark unavailable actions disabled and explain why in state. Clear the selected id on removal, overflow or loss of access. Keep groups immutable and reuse them when only selection changes.',
      'Keep small items in the list even when their label cannot fit on the plot. Name the members of Other upstream. Beyond 128 groups, tiles and member names combined, offer a coarser answer through overflow.',
    ],
  },
  OutcomeStrip: {
    summary:
      'The last samples of one thing as bars: the colour a state, the height a figure, the newest at the end.',
    guidance: [
      'Imported from @omniviewdev/kit/cells. Give it a label, a fixed number of slots and the items oldest first; strips with the same number line up.',
      'A zero is a line on the baseline, a figure that was not recorded is a hollow bar and a slot with no sample is a dot. Say the state and the figure in each item’s label.',
      'With onSelect the strip takes a sample by a click, or by the arrows and Enter.',
    ],
  },
  DayStrip: {
    summary:
      'One row’s calendar days: a shade for the count, the failed share, a mark and a waiting outline.',
    guidance: [
      'Imported from @omniviewdev/kit/cells. Give it the last day as end, the number of days, the time zone and one item for each day that has something.',
      'A day with no item has no data, which is not zero: pass a count of 0 for a day with none. The shade is against the busiest day of the same row.',
      'With onSelect the strip takes a day by a click, or by the arrows and Enter.',
    ],
  },
  LaneCell: {
    summary:
      'Spans, waits and marks of one row on a shared domain, in a table cell; SpanCell places one span in a whole.',
    guidance: [
      'Imported from @omniviewdev/kit/cells. Give every lane of a column the same domain, and put an AxisHead over them.',
      'In a column that has a head the lane takes the column’s drawn width. The worst span or mark is on top.',
      'onSelect takes a span. With onSelectMark a mark that has an id is taken too, over the span under it.',
    ],
  },
  Heatmap: {
    summary:
      'Cells shaded on a ramp of one hue or coloured by state: a waffle of members, a history strip, a calendar, rows by hour.',
    guidance: [
      'Name the heatmap with label, saying what the cells add up to; the name adds the shape of labelled rows and the range of the values. Give every cell a label with its value in words: it is the cell’s tip.',
      'Give cells a value to shade them on the ramp from min (0 by default) to max (the largest value by default) in five steps of hue; a value at the bottom is the empty cell, and a missing value is an empty outline, never a zero. Give a cell a tone instead for a state, such as a run that failed.',
      'Pass cells to let them flow, columns for lines of a fixed length, or rows for labelled rows on shared columns. Put labels under the columns with ticks, and the key of the ramp with legend and format.',
      'Sizes are micro (8 px, for a table cell), standard (16 px) and tall (8 by 24 px, a history strip). Say the counts of a state strip in its label: colour is never the only cue.',
    ],
  },
  WizardSteps: {
    summary:
      'The steps of a wizard in a row: the current step, the steps done with a check, and the steps to come.',
    guidance: [
      'Name the list with label, such as “Create cluster steps”. Give each step an id and a label, and current the id of the step on screen; the steps before it are done, those after it to come.',
      'Pass onSelect to let a step be opened: by default only the steps done are buttons, since a wizard never skips a step it has not checked. Use reach all when every step is filled, as in an edit flow.',
      'Put the wizard’s buttons in FormActions under the form: Cancel on every step, Back from the second, and a primary that names the operation on the last.',
    ],
  },
  Legend: {
    summary:
      'The key of a chart: a mark in the colour of each series or part, its words and an optional figure.',
    guidance: [
      'Give each item the label of what its mark stands for and the tone its series or part is drawn in; the words name the item, so the key never relies on colour alone. Add the figure in value when the key also counts, such as “6.8 TB”.',
      'Choose the mark by what it keys: square for a part (the default), circle for a point, line for a series, dashed for a forecast or a limit, ring for a threshold.',
      'Use layout column beside a chart, with each figure at the end of its row, and layout line where nothing under the key may move: it is one line whatever it holds, and the words give way before the figures. Give label when the heading of what it explains does not name it. StackBar draws its own key with legend.',
      'Pass onSelect and selected for a key that also filters what it explains: each item is then a toggle.',
    ],
  },
  KeyHint: {
    summary: 'Displays a keyboard shortcut in the surrounding typography and color.',
    guidance: [
      'Supply the platform’s shortcut notation in keys. KeyHint keeps the chord left-to-right but does not format it or bind keys.',
      'Use spokenKeys when shortcut glyphs do not read clearly, and label when the action needs text beside the chord.',
    ],
  },
  Notice: {
    summary: 'An inline message in a box tinted by its tone.',
    guidance: [
      'Pick tone for the status glyph and colors: info, success, warning, or error. Write the message as a string; an optional title leads it.',
      'Pass icon to say what the notice is about with a glyph of its own in place of the tone’s (eye-off before the time of a view nobody observed): the tone still colours it, and the title or the description says it in words. Use the same glyph for the same meaning everywhere.',
      'Add live="alert" for a problem that appears after an action, or "status" for a result. Without live, the notice is plain content.',
      'Put at most two compact Buttons in actions, such as Retry.',
      'Keep the message to one sentence that stands alone, and put the rest in details (a label such as “More” and the text): the notice stays one line until the person opens it. Pass open and onOpenChange to own whether it is open.',
      'Pass dismiss (a label and onDismiss) to let the person close a note. The notice does not close itself: stop drawing it, and keep that where it is not to come back. Never make a warning dismissible: it says what the person has to know.',
    ],
  },
} satisfies Record<string, Guide>;
