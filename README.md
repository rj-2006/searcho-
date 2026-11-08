# searcho

Personal search engine for your notes and repos — Obsidian vaults, code, plain text. Type what you half-remember, get the note you meant.

```
$ searcho index ~/vault ~/projects
$ searcho
 1. quantum basics   now   100%   ~/vault/quantum.md
    …highlighted snippet…
 2. shor algorithm    3d     38%  ~/projects/shor/notes.md
```

## Why it's not just "another grep"

| Commitment | How |
|---|---|
| Remembers the note, not the file | title (filename) matches score 3× body matches |
| Find it by where it lives | **folder names are searchable** — "that thing in my interview-prep folder" just works (path field, 1.5× body weight) |
| Feels like your brain | recency decay: bonus halves every 14 days, yesterday beats 2019 — and every hit wears an age chip (`now/2h/3d/2mo`) |
| Scores you can read | results show *% of the top hit*, tier-colored — not magic numbers |
| Non-English vaults work | unicode tokenizer incl. combining marks (Devanagari/Japanese tested); words split at script boundaries so mixed-script text is searchable per-script |
| "yes, THAT note" | snippets anchored to the match with highlighted spans, not doc prefixes |
| Long notes don't drown short ones | tf saturation tf/(tf+1.5) + smoothed tf-idf (scores never collapse to 0 on a small corpus) |
| Types don't block you | fuzzy search via Levenshtein (ctrl+f in TUI) |
| Trust | coverage dot in the footer: files seen vs indexed vs failed — failures are listed, never silent |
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

**First run in the TUI with no roots configured?** A welcome card appears and
**ctrl+n** lets you type a vault/repo path right there — it saves the config
and indexes immediately, no leaving the app (`esc` cancels capture).

TUI keys:

| key | action |
|---|---|
| type | live search |
| ↑/↓ | move through result cards |
| enter | open selected note in `$EDITOR` |
| ctrl+n | add a new root folder (enter adds, esc cancels) |
| ctrl+f | toggle fuzzy matching |
| esc | quit |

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

`cmd/searcho` (CLI + charm TUI) → `internal/search` (Engine facade) → `internal/index` (in-memory inverted index: body/title/path posting maps, tf-idf with title boost 3×, path boost 1.5×, recency decay, fuzzy expansion) and `internal/vaultindex` (walk, hash cache, reconciliation, root-relative folder tokenization) → `internal/storage` (bbolt, record-oriented: `docs` metadata / `content` raw bytes loaded lazily / `meta` hash-cache + coverage / `ckpt` postings checkpoint). Startup is O(metadata), not O(corpus).

## Status / roadmap

- [x] M1 — indexing, hash-based incremental, delete reconciliation, ranking fixes, TUI
- [ ] M2 — fsnotify live indexing + debounced events + rename handling
- [ ] M3 — HTTP/JSON frontend (same Engine) + Obsidian plugin hooks
- [ ] M4 — Obsidian-awareness: frontmatter fields, wikilink graph
