// Command searcho is a personal search engine for your notes and repos.
//
// Subcommands:
//
//	searcho                   launch the TUI (type to search, enter to open)
//	searcho index [paths...]  run a reconcile sweep over the given paths
//	searcho query <terms>     search from the shell with ranked results
//	searcho stats             coverage report: docs, terms, files, failures
//	searcho watch             daemon-style live fsnotify indexing
//	searcho serve [:addr]     HTTP API and dashboard
package main

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"searcho/internal/search"
	"searcho/internal/server"
	"searcho/internal/tui"
	"searcho/pkg/config"
)

// ——— Codex CLI Palette & Styles ———————————————————————————————————————————

var (
	cliFg      = lipgloss.NewStyle().Foreground(lipgloss.Color("#e0e0e0"))
	cliBold    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e0e0e0"))
	cliDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("#808080"))
	cliMuted   = lipgloss.NewStyle().Foreground(lipgloss.Color("#555555"))
	cliSuccess = lipgloss.NewStyle().Foreground(lipgloss.Color("#22c55e"))
	cliError   = lipgloss.NewStyle().Foreground(lipgloss.Color("#ef4444"))
	cliWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("#eab308"))

	// Gutter markers
	gutterHead = cliBold.Render("▌ ")
	gutterCont = cliMuted.Render("│ ")
	gutterEnd  = cliMuted.Render("└ ")
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fatal("config: %v", err)
	}
	if err := cfg.EnsureStorageDir(); err != nil {
		fatal("storage dir: %v", err)
	}

	command := "tui"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	switch command {
	case "help", "--help", "-h":
		usage()
		return

	case "query", "stats":
		engine, err := search.OpenReadOnly(cfg.StoragePath)
		if err != nil {
			fatal("%v", err)
		}
		defer engine.Close()
		runReader(engine, command, cfg)

	case "serve":
		engine, err := search.Open(cfg.StoragePath)
		if err != nil {
			fatal("%v", err)
		}
		defer engine.Close()

		addr := ":8787"
		for _, arg := range os.Args[2:] {
			if info, err := os.Stat(arg); err == nil && info.IsDir() {
				if err := cfg.AddRoot(arg); err != nil {
					fatal("add root: %v", err)
				}
				continue
			}
			if strings.HasPrefix(arg, ":") || !strings.Contains(arg, "/") {
				addr = arg
				continue
			}
			if err := cfg.AddRoot(arg); err != nil {
				fatal("add root: %v", err)
			}
		}
		engine.SetRoots(cfg.Roots)
		displayURL := "http://localhost" + addr
		if !strings.HasPrefix(addr, ":") {
			displayURL = "http://" + addr
		}
		fmt.Printf("\n%sStarting server...\n", gutterHead)
		fmt.Printf("%sDashboard: %s\n", gutterCont, displayURL)
		fmt.Printf("%sAPI:       %s/api\n", gutterCont, displayURL)
		fmt.Printf("%s%sServer running · Press Ctrl+C to stop\n\n", gutterEnd, cliSuccess.Render("✓ "))
		if err := server.Run(engine, addr); err != nil {
			fatal("serve: %v", err)
		}

	case "tui", "search", "", "index", "watch":
		engine, err := search.Open(cfg.StoragePath)
		if err != nil {
			fatal("%v", err)
		}
		defer engine.Close()
		engine.SetRoots(cfg.Roots)
		runWriter(engine, command, cfg)

	default:
		fmt.Printf("unknown command: %s\n\n", command)
		usage()
		os.Exit(1)
	}
}

// runReader handles query and stats on read-only engines.
func runReader(engine *search.Engine, command string, cfg *config.Config) {
	switch command {
	case "query":
		query := strings.Join(os.Args[2:], " ")
		if query == "" {
			fmt.Println("usage: searcho query <terms>")
			os.Exit(1)
		}
		results, err := engine.Search(query, cfg.Fuzzy, cfg.MaxDistance)
		if err != nil {
			fatal("search: %v", err)
		}

		fmt.Printf("\n%sSearch: %s\n%s\n", gutterHead, cliBold.Render(fmt.Sprintf("%q", query)), gutterCont)
		if len(results) == 0 {
			fmt.Printf("%sNo matches found. Try fewer words or searcho index <path>\n", gutterCont)
			fmt.Printf("%s%s0 results\n\n", gutterEnd, cliMuted.Render("• "))
			return
		}

		top := results[0].Score
		for i, r := range results {
			pct := 0
			if top > 0 {
				pct = int(math.Round(r.Score / top * 100))
			}
			badge, badgeStyle := relBadge(r.Doc.ModTime)
			fmt.Printf("%s %2d. %s  %s  %s\n",
				gutterCont,
				i+1,
				cliBold.Render(r.Doc.Title),
				badgeStyle.Render(badge),
				scorePct(pct),
			)
			if r.Snippet != "" {
				fmt.Printf("%s     %s\n", gutterCont, cliDim.Render(r.Snippet))
			}
			shortPath := shortenPath(r.Doc.Path, 72)
			if len(r.Doc.Tags) > 0 {
				tags := make([]string, 0, len(r.Doc.Tags))
				for _, t := range r.Doc.Tags {
					tags = append(tags, "#"+t)
				}
				shortPath += "  " + strings.Join(tags, " ")
			}
			fmt.Printf("%s     %s\n%s\n", gutterCont, cliMuted.Render(shortPath), gutterCont)
		}
		fmt.Printf("%s%s%d results found\n\n", gutterEnd, cliSuccess.Render("✓ "), len(results))

	case "stats":
		cov := engine.Coverage()
		fmt.Printf("\n%sCoverage Report\n%s\n", gutterHead, gutterCont)
		fmt.Printf("%sDocs           %s\n", gutterCont, cliBold.Render(fmt.Sprintf("%d", cov.Docs)))
		fmt.Printf("%sTerms          %s\n", gutterCont, cliFg.Render(fmt.Sprintf("%d", cov.Terms)))
		fmt.Printf("%sFiles          %s\n", gutterCont, cliFg.Render(fmt.Sprintf("%d", cov.Files)))
		if cov.Failed > 0 {
			fmt.Printf("%sFailed         %s\n", gutterCont, cliError.Render(fmt.Sprintf("%d", cov.Failed)))
		} else {
			fmt.Printf("%sFailed         %s\n", gutterCont, cliMuted.Render("0"))
		}

		dot, dotStyle := coverageDot(cov)
		fmt.Printf("%sCoverage       %s %d/%d\n", gutterCont, dotStyle.Render(dot), cov.Files-cov.Failed, cov.Files)
		if !cov.LastReconcile.IsZero() {
			fmt.Printf("%sLast sweep     %s\n", gutterCont, cliDim.Render(relAgo(cov.LastReconcile)))
		}
		for _, f := range cov.Failures {
			fmt.Printf("%s%s %s: %s\n", gutterCont, cliError.Render("✗"), f.Path, f.Err)
		}
		fmt.Printf("%s\n", gutterCont)
		if cov.Failed == 0 && cov.Files > 0 {
			fmt.Printf("%s%sIndex healthy\n\n", gutterEnd, cliSuccess.Render("✓ "))
		} else {
			fmt.Printf("%s%sIndex updated with warnings\n\n", gutterEnd, cliWarn.Render("! "))
		}
	}
}

// runWriter handles TUI, index, and watch commands.
func runWriter(engine *search.Engine, command string, cfg *config.Config) {
	switch command {
	case "tui", "search", "":
		if err := tui.Run(engine, cfg); err != nil {
			fatal("tui: %v", err)
		}

	case "watch":
		if _, errs := engine.ReconcileAll(); len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%sInitial sweep warning: %v\n", gutterCont, errs[0])
		}
		if err := engine.StartWatcher(); err != nil {
			fatal("watcher: %v", err)
		}

		nRoots := len(engine.Roots())
		fmt.Printf("\n%sWatching %d root%s (fsnotify live indexing)\n", gutterHead, nRoots, plural(nRoots))
		fmt.Printf("%sSave a note anywhere in your roots to index live\n", gutterCont)
		fmt.Printf("%sPress Ctrl+C to stop\n%s\n", gutterCont, gutterCont)

		for ev := range engine.LiveEvents() {
			base := ev.Path
			if i := strings.LastIndexByte(base, '/'); i >= 0 {
				base = base[i+1:]
			}
			switch ev.Action {
			case "failed":
				fmt.Printf("%s%s %s: %s\n", gutterCont, cliError.Render("✗"), ev.Path, ev.Detail)
			case "watched":
				fmt.Printf("%s%s %s (watching)\n", gutterCont, cliMuted.Render("•"), ev.Path)
			default:
				fmt.Printf("%s%s %s %s\n", gutterCont, cliSuccess.Render("✓"), cliBold.Render(ev.Action), cliDim.Render(base))
			}
		}

	case "index":
		paths := os.Args[2:]
		if len(paths) == 0 {
			if len(cfg.Roots) == 0 {
				fmt.Println("no roots configured. usage: searcho index <path> [...]")
				os.Exit(1)
			}
			paths = cfg.Roots
		}

		for _, p := range paths {
			if err := cfg.AddRoot(p); err != nil {
				fatal("add root: %v", err)
			}
		}
		engine.SetRoots(cfg.Roots)

		fmt.Printf("\n%sReconciling %d root%s...\n%s\n", gutterHead, len(paths), plural(len(paths)), gutterCont)
		sums, errs := engine.ReconcileAll()
		for _, s := range sums {
			if s.Root == "" {
				continue
			}
			fmt.Printf("%s  %s\n", gutterCont, cliBold.Render(s.Root))
			fmt.Printf("%s    files %d  added %d  updated %d  skipped %d  removed %d  failed %d (%dms)\n",
				gutterCont, s.Files, s.Added, s.Updated, s.Skipped, s.Removed, s.Failed, s.ElapsedMillis)
			for _, f := range s.Failures {
				fmt.Printf("%s    %s %s: %s\n", gutterCont, cliError.Render("✗"), f.Path, f.Err)
			}
		}
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "%s%s %v\n", gutterCont, cliError.Render("✗"), e)
		}
		fmt.Printf("%s\n%s%sSweep completed\n\n", gutterCont, gutterEnd, cliSuccess.Render("✓ "))
	}
}

// scorePct returns formatted score percentage.
func scorePct(pct int) string {
	s := fmt.Sprintf("%3d%%", pct)
	if pct >= 80 {
		return cliBold.Render(s)
	}
	return cliDim.Render(s)
}

// relBadge formats the modification age badge.
func relBadge(modUnix int64) (string, lipgloss.Style) {
	const day = 24 * time.Hour
	if modUnix == 0 {
		return "—", cliMuted
	}
	d := time.Since(time.Unix(modUnix, 0))
	var s string
	switch {
	case d < 5*time.Minute:
		s = "now"
	case d < time.Hour:
		s = fmt.Sprintf("%dm", int(d.Minutes()))
	case d < day:
		s = fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*day:
		s = fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 60*day:
		s = fmt.Sprintf("%dw", int(d.Hours()/(24*7)))
	case d < 365*day:
		s = fmt.Sprintf("%dmo", int(d.Hours()/(24*30)))
	default:
		s = fmt.Sprintf("%dy", int(d.Hours()/(24*365)))
	}
	if d < 2*time.Hour {
		return s, cliSuccess
	}
	if d < 7*day {
		return s, cliFg
	}
	return s, cliMuted
}

func relAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case t.IsZero(), d < 0:
		return "never"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func coverageDot(cov search.Coverage) (string, lipgloss.Style) {
	if cov.Files == 0 {
		return "○", cliMuted
	}
	if cov.Failed > 0 {
		return "●", cliError
	}
	return "●", cliSuccess
}

func shortenPath(p string, max int) string {
	if max <= 1 {
		return "…"
	}
	runes := []rune(p)
	if len(runes) <= max {
		return p
	}
	return "…" + string(runes[len(runes)-max:])
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func usage() {
	fmt.Println(`
` + gutterHead + cliBold.Render("searcho") + ` — personal search engine for notes and repos
` + gutterCont + `
` + gutterCont + `  ` + cliBold.Render("searcho") + `                 TUI: type to search, enter opens in $EDITOR
` + gutterCont + `  ` + cliBold.Render("searcho query") + ` <terms>   One-shot ranked search from shell
` + gutterCont + `  ` + cliBold.Render("searcho index") + ` [paths]   Reconcile sweep over paths (saved as roots)
` + gutterCont + `  ` + cliBold.Render("searcho stats") + `           Index coverage and health report
` + gutterCont + `  ` + cliBold.Render("searcho watch") + `           Daemon-style live fsnotify indexing
` + gutterCont + `  ` + cliBold.Render("searcho serve") + ` [:8787]   HTTP/JSON API and browser dashboard
` + gutterCont + `
` + gutterEnd + cliMuted.Render("Minimal, monochrome, adaptive, instant."))
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "searcho: "+format+"\n", args...)
	os.Exit(1)
}
