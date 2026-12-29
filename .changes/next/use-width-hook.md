---
kind: new
area: sdk
audience: plugin-author
title: A width that is ready in the same frame
---

`@omniviewdev/kit` has `useWidth(ref, fallback)`: the width of an element that follows it and is painted in the same frame. Use it instead of setting state from a `ResizeObserver`. A plugin that uses it needs the Omniview version that brings it.
