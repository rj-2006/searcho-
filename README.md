# searcho

Personal search engine for your notes and repos — Obsidian vaults, code, plain text. Type what you half-remember, get the note you meant.

```
$ searcho index ~/vault ~/projects
$ searcho
❯ quantum basics
  quantum basic  …/vault/quantum.md  13.20
  …
```

## Why it's not just "another grep"

| Commitment | How |
|---|---|
| Remembers the note, not the file | title (filename) matches score 3× body matches |
| Feels like your brain | recency decay: bonus halves every 14 days, yesterday beats 2019 |
| Non-English vaults work | unicode tokenizer incl. combining marks (Devanagari/Japanese tested); words split at script boundaries so mixed-script text is searchable per-script |
| "yes, THAT note" | snippets anchored to the match with highlighted spans, not doc prefixes |
| Long notes don't drown short ones | tf saturation tf/(tf+1.5) + tf-idf |
| Types don't block you | fuzzy search via Levenshtein (ctrl+f in TUI) |
| Trust | coverage bar: files seen vs indexed vs failed — failures are listed, never silent |
| Doesn't lose deletions | reconcile sweeper removes vanished files (the classic local-search bug) |

## Install & use

Requires Go 1.21+.

```bash
git clone <this repo> && cd searcho
make build

./bin/searcho index ~/Documents ~/dev/myrepo   # persists paths as roots
./bin/searcho                                   # TUI: type to search, enter opens $EDITOR
./bin/searcho query "gahri larning"             # one-shot CLI search
./bin/searcho stats                              # coverage report
```

Config: `~/.config/searcho/config.json` (created on first index):

```json
{
  "storage_path": "/home/you/.config/searcho/searcho.db",
  "roots": ["/home/you/Documents"],
  "fuzzy_default": false,
  "max_fuzzy_distance": 2
}
```

## Keeping it fresh

- `searcho index` re-sweeps all configured roots. Change detection: mtime/size pre-filter → SHA-256 content hash; unchanged files cost a stat, not a re-index.
- Live watching (fsnotify) is the next milestone — the engine API (`Reconcile`, `UpdateFile` single-file path with one-transaction persistence) is already shaped for it.

## Architecture (one paragraph)

`cmd/searcho` (CLI + charm TUI) → `internal/search` (Engine facade) → `internal/index` (in-memory inverted index: body + title posting maps, tf-idf with title boost/recency decay, fuzzy expansion) and `internal/vaultindex` (walk, hash cache, reconciliation) → `internal/storage` (bbolt, record-oriented: `docs` metadata / `content` raw bytes loaded lazily / `meta` hash-cache + coverage / `ckpt` postings checkpoint). Startup is O(metadata), not O(corpus).

## Status / roadmap

- [x] M1 — indexing, hash-based incremental, delete reconciliation, ranking fixes, TUI
- [ ] M2 — fsnotify live indexing + debounced events + rename handling
- [ ] M3 — HTTP/JSON frontend (same Engine) + Obsidian plugin hooks
- [ ] M4 — Obsidian-awareness: frontmatter fields, wikilink graph
