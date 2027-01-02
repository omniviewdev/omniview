---
kind: security
area: privacy
severity: medium
title: Passwords in curl and redis-cli commands are hidden
---

The password in a `curl -u` or `redis-cli -a` command, and a key of OpenAI or Stripe, are hidden in what an agent reads and in the logs of Omniview.
