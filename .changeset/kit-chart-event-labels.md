---
'@omniviewdev/kit': minor
---

`LineChart` and `BarChart` put the time or the span before the label of an event (`annotations`), so give labels without it. A chart draws the latest 12 events in its window and says when it left some out; it no longer refuses more than 32. More than four labels fold to the latest three and the chosen one, with a button for the others. An event that is chosen is alone on every chart that shares `selectedId`, also on one whose window does not hold it, which draws none and offers "Show all".
