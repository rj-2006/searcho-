---
title: Searcho Design Notes
tags: [go, search, architecture]
---

# Searcho Design Notes

Searcho keeps document metadata and raw bytes in separate BoltDB buckets so startup stays proportional to metadata size instead of the whole corpus. Queries and documents share one Unicode tokenizer that emits byte offsets for anchored snippets.

A debounced fsnotify watcher handles editor write-chmod-rename bursts cleanly without wasting database transactions on unchanged content hashes.
