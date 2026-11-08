# searcho

Personal search engine for your notes and repos — Obsidian vaults, code, plain text. Type what you half-remember, get the note you meant.

Designed with the **Codex CLI TUI Design System** — minimal, monochrome, adaptive, text-forward, with cosine-wave shimmer animations, 10 startup animation variants, and clean line-gutter (`▌`, `│`, `└`) output patterns.

```
$ searcho index ~/vault ~/projects
$ searcho
  ▌  1. quantum basics   now   100%
  │  …state vector collapse in superposition…
  │  ~/vault/quantum.md  #physics #notes
  │
  ▌  2. shor algorithm    3d    38%
  │  …period finding on quantum circuits…
  │  ~/projects/shor/notes.md
  └ ✓ 2 results found
```

## Why it's not just "another grep"

| Commitment | How |
|---|---|
| Remembers the note, not the file | title (filename or frontmatter `title:`) matches score 3× body matches |
| Find it by where it lives | **folder names are searchable** — "that thing in my interview-prep folder" just works (path field, 1.5× body weight) |
| Frontmatter & tags | Obsidian YAML frontmatter parsed without heavy deps (`title:` overrides base name, `tags:` indexed with title boost) |
| Feels like your brain | recency decay: bonus halves every 14 days, yesterday beats 2019 — and every hit wears an age chip (`now/2h/3d/2mo`) |
| Scores you can read | results show *% of the top hit*, bold and readable — not magic numbers |
| Live filesystem indexing | `fsnotify` live watching: save a note in your editor and the index updates instantly via debounced single-transaction writes |
| Non-English vaults work | unicode tokenizer incl. combining marks (Devanagari/Japanese tested); words split at script boundaries so mixed-script text is searchable per-script |
| "yes, THAT note" | snippets anchored to the match with highlighted spans, not doc prefixes |
| Long notes don't drown short ones | tf saturation tf/(tf+1.5) + smoothed tf-idf (scores never collapse to 0 on a small corpus) |
| Typos don't block you | fuzzy search via Levenshtein (ctrl+f in TUI) |
| Trust | coverage dot in the footer: files seen vs indexed vs failed — failures are listed, never silent |
| Doesn't lose deletions | reconcile sweeper removes vanished files (the classic local-search bug) |

## Install & use

Requires Go 1.21+.

```bash
git clone <this repo> && cd searcho
make build

./bin/searcho index ~/Documents ~/dev/myrepo   # persists paths as roots
./bin/searcho                                   # TUI: type to search, enter opens $EDITOR
./bin/searcho query "quantum"                   # one-shot CLI search with gutter output
./bin/searcho stats                             # coverage and health report
./bin/searcho watch                             # daemon-style live fsnotify indexing
./bin/searcho serve :8787                       # HTTP/JSON API + live web dashboard
```

**First run in the TUI with no roots configured?** A rounded onboarding dialog appears and
**ctrl+n** lets you type a vault/repo path right there — it saves the config
and indexes immediately, no leaving the app (`esc` cancels capture).

### TUI keys:

| key | action |
|---|---|
| type | live search |
| ↑/↓ | move through result cards |
| enter | open selected note in `$EDITOR` |
| ctrl+n | add a new root folder (enter adds, esc cancels) |
| ctrl+f | toggle fuzzy matching |
| esc | quit (or cancel folder capture) |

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
- `searcho watch` / live TUI: `fsnotify` watches every folder under your roots. Edits, renames, and deletions are debounced and applied atomically with zero re-index delays.
- `searcho serve` runs an HTTP/JSON server on `:8787` with an embedded live web dashboard, sharing the exact same Engine and live watcher.

## Codex CLI TUI Design System

Searcho's terminal UI follows the OpenAI Codex CLI design language:
- **Palette**: Adaptive monochrome (`#e0e0e0` foreground, `#000000` background, `#808080` secondary, `#555555` muted). Color is the exception, strictly reserved for success `✓` (`#22c55e`) and errors `✗` (`#ef4444`).
- **Gutter pattern**: `▌ ` indicator on active selection, `│ ` for continuation lines (snippets, paths, tags), `└ ` for end markers. Avoids cluttering the terminal with boxes.
- **Shimmer animation**: Cosine-wave sweep moves across working/status text at constant speed, smoothly blending per-character between muted and foreground using TrueColor ANSI.
- **Startup animation**: 10 variants x 36 frames at 80ms/tick (wordmark assembly, blocks, dots, hash, shapes, lines, wave, spiral, matrix) using block characters (`▄ ▀ █ ▐ ▌ ▝ ▘ ▗ ▖`), randomly selected each session.
- **Dialogs**: Clean rounded corners (`╭ ╮ ╰ ╯`) exclusively for prompts and onboarding cards.

## Architecture

`cmd/searcho` (CLI + Charm TUI) → `internal/search` (Engine facade + live watcher coordination) → `internal/index` (in-memory inverted index: body/title/path posting maps, tf-idf with title boost 3×, path boost 1.5×, recency decay, fuzzy expansion) and `internal/vaultindex` (walk, hash cache, reconciliation, root-relative folder tokenization, live fsnotify watcher) → `internal/storage` (bbolt, record-oriented: `docs` metadata / `content` raw bytes loaded lazily / `meta` hash-cache + coverage / `ckpt` postings checkpoint). Startup is O(metadata), not O(corpus).

## Status / roadmap

- [x] M1 — indexing, hash-based incremental, delete reconciliation, ranking fixes, TUI
- [x] M2 — fsnotify live indexing + debounced events + rename handling
- [x] M3 — HTTP/JSON frontend (same Engine) + embedded live dashboard
- [x] M4 — Obsidian awareness: frontmatter parser (`title:`, `tags:`), note metadata boosting
- [x] Codex CLI TUI Design System — monochrome, adaptive, shimmer animations, 10 startup variants, line gutter output
