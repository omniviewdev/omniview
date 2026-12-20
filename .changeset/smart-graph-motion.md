---
"@omniviewdev/kit": minor
---

Play the changes of a live flow as motion, off until a caller asks for it with `animate`. A batch of changes is one sequence of at most 600 ms: what leaves fades out, Tidy, Re-arrange and the closing or opening of a frame or a stack move the cards that stay (a watch update never does), what arrives fades in and its line draws in, a status cross-fades, and a card that turns to error or attention pulses once. At most 60 elements move; a larger batch cross-fades, and one above 150 changes is drawn at once. A flow's progress glyph turns only while it is in view and for 30 seconds after its last change, and nothing at rest runs an animation. Either reduced-motion gate (the window's setting, or the system's preference unless the window says normal) makes every step instant; the duration tokens follow both gates and gain `exit`, `move` and `pulse`.
