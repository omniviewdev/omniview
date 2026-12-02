# `SourceChips`

The strip of sources for the filter row of a log (LOGS-MS 4.4, owner decisions D8 to D10; the mock's `.plog__sources` and its source chips): one toggle chip for each source while they fit the room the row leaves, and one summary button that opens the picker when they do not. It is the `sources` slot of `LogView`, and works on its own in any row.

## Props

`label` (names the strip: a group), `sources` (`LogFeedSource[]`: the listing, with `label`, `state`, `message`, `labels`), `dimensions?` (the keys the words and hue come from), `shown` (the ids that are on), `onShownChange({ on, off })`, `picker` (a `PagedPicker` element: its `trigger` is the summary's text, and the strip is where it opens from) and `menuItems?(source)` (items the host adds to a chip's menu).

## What a chip says

- **Words and hue** are the view's own: inside a `LogView` the chips read the tags of the view's registry (the same words and the same hue as the Source column, because they are the same object); a strip on its own computes them from `sources` with the same rules (the values of the dimensions that vary, joined with ` · `; one hue for each value of the first dimension that varies). A source with no tag yet (one that is only in the catalog) says its label, with a hollow swatch and no hue.
- **A state is never colour alone.** A glyph says it: the loader for connecting and reconnecting, the clock for waiting and pending (the text dimmed), a circle with a bar for ended and removed (removed is struck through), the error mark for failed; a source that streams, or is only available, has none. The tip is the label, then the state in words and the producer's reason (`Failed: Forbidden`); a hidden description carries the same for a screen reader.
- **Pressed means on**: `aria-pressed` follows `shown`. A press is shown at once and reported 300 ms after the last press as the net change (`{ on, off }`; a source pressed twice reports nothing); the host is expected to hold the new set by then, and the chip drops its local state when it reports.
- **The menu** of a chip is a context menu (right press or Shift+F10; the host mounts a `MenuHost`): Show only this, Show all (a source that is `removed` is not shown by it) and the host's `menuItems`. Show only and Show all report at once and cancel a press that was waiting.

## Chips or summary

The strip measures its own box and shows chips when all of them fit and the summary when they do not: the chip is 30 px of chrome (edge, inset, swatch) and 20 px more for a glyph, at most 240 px, with 4 px between chips. It changes back to chips only when they fit with 24 px to spare, so a box at the edge does not flip on each resize. The widths are measured from the text with the box's own font (a canvas, cached; 7 px for each character when there is none), by one `ResizeObserver` on the box and a layout effect when the sources or their words change. The summary is the picker's own button and stays while the picker is open. Focus moves with the change: a chip that held it hands it to the summary and back. A strip with no source draws nothing.

## Examples

`SourceChips.examples.tsx` has `FewSources`, `Narrow`, `ManySources`, `States` (a source in each state), `FailedAndWaiting` (with a Try again in the failed chip's menu) and `InLogView`. Each sits in a stand-in for the filter row at the width it is named for; the parts page lays the examples out in 200 px columns, so a scene scrolls sideways in its column.
