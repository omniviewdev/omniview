---
'@omniviewdev/runtime': minor
---

A page that is left before its data came stops the work for it: the open is cancelled at the host, and a list that was still being read is dropped. A list that had come stays for 300 s, as before.
