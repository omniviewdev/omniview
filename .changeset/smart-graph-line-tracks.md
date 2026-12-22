---
"@omniviewdev/kit": patch
---

`GraphCanvas`, flow layout:

- Rank lines of unrelated resources are set apart where they were drawn on top of each other, which read as a connection that does not exist. Lines with a common source or a common target still share their track. A new drawing and Tidy widen an aisle that is too full for its lines.
- Where lines run close together, the hover, the hover card and a press take the nearest one.
- A line that goes round a card stays near the cards, and Fit measures the lines as painted. A large graph opens larger: the sample cluster of 250 nodes at twice the zoom.
