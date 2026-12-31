---
kind: fixed
area: updates
audience: user
title: Windows test builds keep their window's data apart
action: A test build that you have on Windows forgets small marks once, such as the layout of a plugin's page. Its settings and connections stay.
when: after
since: 0.37.0
---

On Windows, a test build kept its window's data in the same folder as the Omniview beside it. The build of each feature channel now has a folder of its own. Omniview and Nightly keep theirs and everything in it.
