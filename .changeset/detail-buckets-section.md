---
'@omniviewdev/runtime': minor
---

A detail page draws amounts per bucket of time: the section kind `buckets` (`DetailBucketsSection`), with the switch to a table and the inspected time it shares with the charts of the page. A host that does not know the kind leaves the section out. The page now bounds a chart: the first 24 series, the latest 10,000 points of each and 250,000 points in a view, and it says what it left out.
