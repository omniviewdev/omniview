---
"@omniviewdev/kit": patch
---

`GraphCanvas`, flow layout:

- Rank lines of unrelated resources are no longer drawn on top of each other, which read as a connection that does not exist. Lines with a common source or a common target still share their track.
- A line that goes round a card stays near the cards, and Fit measures the lines as painted. A large graph opens larger: the sample cluster of 250 nodes at twice the zoom.
