---
title: Consistent Hashing
tags: [systems, caching]
---

# Consistent Hashing

Mapping both cache nodes and keys onto a circular hash ring minimizes key movement during cluster scaling. Virtual nodes smooth out hot spots so adding or dropping a shard only remaps roughly 1/N of existing keys.
