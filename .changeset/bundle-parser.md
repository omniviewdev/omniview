---
"@omniviewdev/runtime": minor
---

One reader of a bundle's dependency list. The new shell reads what a `System.register` bundle imports before it runs it, and now refuses a list it cannot read in full: more than 256 names, a name over 512 characters, a name with a control or format character or a backslash, or anything in the list that is not a quoted name. A Rollup build in the `system` format writes none of these. The message for a bundle that imports names the app does not serve now shows at most 8 of them.
