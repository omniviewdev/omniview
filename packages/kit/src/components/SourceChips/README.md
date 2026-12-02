# `SourceChips`

The strip of sources for the filter row of a log (LOGS-MS 4.4, owner decisions D7 (chips while they fit one row, otherwise one control that opens a picker), D8 (turning a source off stops it, and on again resumes it) and D9 (the hue goes by the first dimension that varies, and a state is never colour alone); the mock's `.plog__sources` and its source chips): one toggle chip for each source while they fit the room the row leaves, and one summary button that opens the picker when they do not. It is the `sources` slot of `LogView`, and works on its own in any row.

## Props

`label` (names the strip: a group), `sources` (`LogFeedSource[]`: the listing, with `label`, `state`, `message`, `labels`), `dimensions?` (the keys the words and hue come from), `shown` (the ids that are on), `onShownChange({ on, off })`, `total?` (how many sources the producer has in all, from the feed's summary), `picker` (a `PagedPicker` element: its `trigger` is the summary's text, and the strip is where it opens from) and `menuItems?(source)` (items the host adds to a chip's menu).

`onShownChange` is answered by changing `shown`, and the host updates `shown` at once: the strip drops its local presses when it reports, so a host that waits for a round trip to the producer shows the chips flipping back until it answers.

## What a chip says

- **Words and hue** are the view's own: inside a `LogView` the chips read the tags of the view's registry (the same words and the same hue as the Source column, because they are the same object); a strip on its own computes them from `sources` with the same rules (the values of the dimensions that vary, joined with ` · `; one hue for each value of the first dimension that varies). A source with no tag yet (one that is only in the catalog) says its label, with a hollow swatch and no hue.
- **A state is never colour alone.** A glyph says it: the loader for connecting and reconnecting, the clock for waiting and pending (the text dimmed), a circle with a bar for ended and removed (removed is struck through), the error mark for failed; a source that streams, or is only available, has none. The tip is the label, then the state in words and the producer's reason (`Failed: Forbidden`); a hidden description carries the same for a screen reader.
- **Pressed means on**: `aria-pressed` follows `shown`. A press is shown at once and reported 300 ms after the last press as the net change (`{ on, off }`; a source pressed twice reports nothing); the host updates `shown` in the call that reports, and the chip drops its local state when it reports. A view that is hidden (`Activity`) keeps the presses it had not reported and reports them, after a new pause, when it is shown again; a strip that is taken away for good reports nothing.
- **The menu** of a chip is a context menu (right press or Shift+F10; the host mounts a `MenuHost`): Show only this, Show all (a source that is `removed` is not shown by it) and the host's `menuItems`. Show only and Show all report at once and cancel a press that was waiting.

## Chips or summary

The strip is for a catalog of more than one source. A catalog of more than 50 sources lists only the sources that are selected (LOGS-MS 3.5), so the listing is part of the catalog and its chips are not the sources there are. The host gives `total` then (`LogFeedSnapshot.sources` says the same): when `total` is more than the sources listed, the strip is the summary whatever room there is, since the picker is the way to the rest, and when it is absent or no more than the listing, the listing is the catalog.

The strip measures its own box and shows chips when all of them fit and the summary when they do not: the chip is 30 px of chrome (edge, inset, swatch) and 20 px more for a glyph, at most 240 px, with 4 px between chips (`fit.ts` holds the numbers, and `SourceChips.css.test.ts` reads them from the stylesheet, so a change of one side without the other fails). It changes back to chips only when they fit with 24 px to spare, so a box at the edge does not flip on each resize. The widths are measured from the text with the box's own font (a canvas, cached; 7 px for each character when there is none), by one `ResizeObserver` on the box and a layout effect when the sources or their words change. The summary is the picker's own button and stays while the picker is open; a picker that is taken away while it is open (the sources went) tells the strip that it closed, and the strip goes back to the chips when they fit. Focus moves with the change: a chip that held it hands it to the summary and back. A strip with no source draws nothing.

## Examples

`SourceChips.examples.tsx` has `FewSources`, `Narrow`, `ManySources`, `PartOfTheCatalog` (340 sources of which three are on: the listing is part of the catalog, so the strip is the summary at any width), `States` (a source in each state), `FailedAndWaiting` (with a Try again in the failed chip's menu) and `InLogView`. Each sits in a stand-in for the filter row at the width it is named for; the parts page lays the examples out in 200 px columns, so a scene scrolls sideways in its column.
