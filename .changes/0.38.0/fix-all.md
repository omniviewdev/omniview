---
kind: new
area: problems
title: Fix all
highlight: 4
media: fix-all.webp 1600x1000 83182 sha256:7906de706756da30199a87a8dceaa995683d3a0ac149614a8b898dec996b3863
alt: A finding for a paused Deployment rollout, with a button to preview the fix and a Fix all 5 button.
---

When a check finds the same problem on several resources, you can now fix them together. Open one of the findings in **Problems** and select **Fix all**. This covers every finding of that check on the connection, in all namespaces, except those you've snoozed or suppressed. Before anything changes, Omniview lists what will change on each resource and what is left out, and why. If something changes before the fixes start, it asks again. You can stop at any time. Fixes that support it can be rolled back one by one until you quit Omniview.

With version 0.23.0 of the Kubernetes plugin, Fix all is available for paused Deployment rollouts. To list them, select **info** in Problems. Rolling back pauses the rollout again, but doesn't undo changes that have already rolled out. Up to 64 findings are fixed at a time. If there are more, the button shows how many, such as **Fix 64 of 80**.
