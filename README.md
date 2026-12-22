# searcho

A local, full-text search engine for Markdown notes, Obsidian vaults, and code repositories. Written in Go with zero external services — everything lives in a single binary and a local BoltDB file.

![searcho terminal demo](demo/demo.gif)

## Quick start

Requires Go 1.27+ (see `go.mod`).

```bash
git clone <this-repo> && cd searcho
make build

./bin/searcho index ~/Documents ~/dev/myrepo   # index folders and save them as roots
./bin/searcho                                  # open the interactive TUI
./bin/searcho query "quantum"                  # run a one-off search from the shell
./bin/searcho watch                            # keep the index updated in the background
./bin/searcho serve :8787                      # start the JSON API and web dashboard
```

### Try it without touching your files

The demo harness runs inside a temporary `HOME` against sample notes in `demo/vault`:

```bash
make demo               # index sample notes and run a few queries
./demo/run.sh tui       # launch the TUI against demo/vault
./demo/run.sh serve     # open the dashboard at http://localhost:8787
```

Sample output from `make demo`:

```text
▌ Search: "interview fencing"
│
│   1. Raft Consensus Notes  now  100%
│      …peers. In production systems, pairing a replicated log with fencing tokens prevents split-brain writes when a paused leader wakes up after a network partition heals.
│      …/demo/vault/interview-prep/raft-consensus.md  #systems #distributed #consensus
│
│   2. Consistent Hashing  now   72%
│      --- title: Consistent Hashing tags: [systems, caching] --- # Consistent Hashing Mapping both cache nodes and keys onto a circular hash ring…
│      …/demo/vault/interview-prep/consistent-hashing.md  #systems #caching
│
└ ✓ 2 results found
```

## Features

- **Field-aware ranking:** titles (filename or frontmatter `title:`) weigh 3× body text; folder names weigh 1.5× so searching by directory works.
- **Obsidian frontmatter:** parses `title:` and `tags:` from YAML frontmatter without pulling in a YAML library.
- **Small-corpus friendly scoring:** smoothed IDF keeps scores meaningful even when a term appears in most notes, paired with TF saturation (`tf / (tf + 1.5)`) and a 14-day recency half-life.
- **Relative scores and age labels:** hits display `% of top match` alongside a short age label (`now`, `2h`, `3d`, `2mo`).
- **Match-anchored snippets:** excerpts center on the matched term with highlighted spans rather than the first few lines of a file.
- **Fuzzy matching:** optional Levenshtein matching (toggle with `ctrl+f` in the TUI, or `?fuzzy=1` on the HTTP API).
- **Unicode tokenization:** preserves combining marks (tested with Devanagari and Japanese) and splits at script boundaries for mixed-script text.
- **Live updates & deletions:** `fsnotify` watches configured directories with debounced, atomic writes; reconciliation prunes files that were deleted from disk.
- **Incremental indexing:** checks `mtime`/size before hashing content with SHA-256, so unchanged files are skipped cheaply.
- **Failure visibility:** `searcho stats` and the TUI footer report seen, indexed, and failed files instead of silently dropping errors.
- **Minimal TUI:** monochrome terminal interface with line-gutter output, subtle shimmer/startup animations, and an onboarding prompt if no roots are configured yet.

## Usage

### Commands

| Command | Description |
|---|---|
| `searcho` | Launch the interactive TUI |
| `searcho index [paths...]` | Sweep configured roots (and save any new paths passed in) |
| `searcho query <terms>` | Search from the CLI with ranked snippets |
| `searcho stats` | Show document, term, coverage, and failure counts |
| `searcho watch` | Watch configured roots and update the index live |
| `searcho serve [:addr]` | Run the HTTP/JSON API and embedded web dashboard (default `:8787`) |

### TUI shortcuts

| Key | Action |
|---|---|
| type | Search live |
| `↑` / `↓` | Move between results |
| `enter` | Open the selected file in `$EDITOR` |
| `ctrl+n` | Add a new root folder (`enter` to save, `esc` to cancel) |
| `ctrl+f` | Toggle fuzzy matching |
| `esc` | Quit (or cancel adding a folder) |

### HTTP API

When running `searcho serve`, the same search engine is exposed over `net/http`:

- `GET /` — embedded web dashboard
- `GET /api/search?q=<terms>&fuzzy=0|1` — ranked JSON results with snippet spans
- `GET /api/stats` — index and coverage counts
- `POST /api/reindex` — trigger a full reconcile sweep

## Configuration

Defaults are created on first index at `~/.config/searcho/config.json`:

```json
{
  "storage_path": "/home/you/.config/searcho/searcho.db",
  "roots": ["/home/you/Documents"],
  "fuzzy_default": false,
  "max_fuzzy_distance": 2
}
```

Leading `~` in paths is expanded automatically.

## Architecture

```mermaid
flowchart LR
  CLI["CLI / TUI / HTTP"] --> Engine["internal/search (Engine)"]
  Engine --> Index["internal/index (in-memory inverted index)"]
  Engine --> Vault["internal/vaultindex (reconcile + fsnotify watcher)"]
  Vault --> Tok["internal/tokenizer (Unicode + script boundaries)"]
  Vault --> FM["internal/obsidian (frontmatter title/tags)"]
  Vault --> Store["internal/storage (bbolt)"]
  Engine --> Store
  Store --> DB[("docs | content (lazy) | meta | ckpt")]
```

- `docs` stores lightweight metadata loaded eagerly; `content` stores raw bytes loaded lazily per hit, so startup is proportional to metadata size rather than corpus size.
- `meta` holds the SHA-256 change-detection cache and coverage report; `ckpt` holds the gob-encoded postings checkpoint.
- Single-file watcher updates commit metadata, content, cache, and checkpoint inside one atomic `bbolt` transaction.

## Benchmarks

Run locally with `make bench` (`go test -bench=. -benchmem -run='^$' ./internal/search`). Measured on a synthetic 1,000-note Markdown corpus (`linux/amd64`, Intel Core Ultra 9 275HX):

| Benchmark | Latency | Memory / op | Allocs / op |
|---|---:|---:|---:|
| Cold index (1,000 notes) | 396.7 ms | 93.7 MB | 275,998 |
| Warm no-op reconcile (1,000 notes) | 26.0 ms | 31.5 MB | 11,891 |
| Exact search (`quantum consensus latency`) | 2.19 ms | 1.08 MB | 3,233 |
| Fuzzy search (`quantm consnsus`, dist ≤ 2) | 2.20 ms | 0.91 MB | 3,502 |

## Development

```bash
make build   # compile bin/searcho
make test    # go test -race ./...
make vet     # go vet ./...
make bench   # run search benchmarks
make demo    # run isolated demo against demo/vault
```

## Notes & limitations

- Single-writer by design: `bbolt` holds an exclusive lock during writes (`index`, `watch`, `serve`, TUI), while `query` and `stats` open the database read-only.
- Single-file watcher updates currently rewrite the gob postings checkpoint in full. That stays fast for personal vaults (a few thousand files), but a larger corpus would benefit from incremental segment writes.
- Fuzzy search scans the in-memory vocabulary linearly (`O(q × V)`); a BK-tree or trigram index is the natural next step if vocabularies grow large.
- Frontmatter parsing intentionally covers flat `title:` and `tags:` entries only, rather than full YAML.
