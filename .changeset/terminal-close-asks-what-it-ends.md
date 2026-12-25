---
"omniview": patch
---

Closing a terminal now asks before it ends a background process that left the shell, such as `(npm run dev &)`. It does not ask about the helpers of a prompt theme, nor, in bash, about a job that a startup file started (`.bashrc`, `.profile`).
