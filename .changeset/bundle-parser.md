---
"@omniviewdev/runtime": minor
---

One reader of a bundle's dependency list, `@omniviewdev/runtime/internal/bundle-v1`. The new shell reads what a `System.register` bundle imports before it runs it, now from the registration SystemJS links and with the escapes a build writes, line continuations among them, decoded. It refuses a list with more than 256 names, a name over 512 characters, a name with a control or format character, or an escape other than `\x`, `\u`, a quote, a backslash or a line continuation, and a bundle whose brackets nest deeper than 10,000. The message for a bundle that imports names the app does not serve now shows at most 8 of them.
