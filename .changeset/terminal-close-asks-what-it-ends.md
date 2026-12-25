---
"omniview": patch
---

Closing a terminal now asks before it ends a background process that left the shell, such as `(npm run dev &)`. It does not ask about the helpers of a prompt theme. It also does not ask about a job that a startup file started with `setsid`, nor, in bash, about any job that a startup file started (`.bashrc`, `.profile`).
