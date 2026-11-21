---
title: Raft Consensus Notes
tags: [systems, distributed, consensus]
---

# Raft Consensus

Raft splits consensus into three understandable sub-problems: leader election, log replication, and safety. Whenever a follower stops receiving heartbeats for an election timeout, it increments its term and requests votes from peers.

In production systems, pairing a replicated log with fencing tokens prevents split-brain writes when a paused leader wakes up after a network partition heals.
