// Package tui implements Searcho's terminal UI, built strictly according to
// the Codex CLI Design System: minimal, monochrome, adaptive, text-forward,
// with line gutter (▌, │, └) output, cosine-wave shimmer animations, and
// 36-frame block art startup variants.
package tui

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"searcho/internal/search"
	"searcho/internal/vaultindex"
	"searcho/pkg/config"
)

// ——— messages ————————————————————————————————————————————————————————————

// reconcileDoneMsg fires after a startup or add-root sweep finishes.
type reconcileDoneMsg struct{ err error }

// editorClosedMsg is returned after $EDITOR exits.
type editorClosedMsg struct{ err error }

// animTickMsg drives the cosine-wave shimmer and startup animation.
type animTickMsg time.Time

// liveMsg wraps a watcher flash so Update can react (status + re-search).
type liveMsg vaultindex.WatchEvent

// ——— model ———————————————————————————————————————————————————————————————

// Model is the bubbletea root model for Searcho.
type Model struct {
	engine        *search.Engine
	cfg           *config.Config
	input         textinput.Model
	results       []search.Result
	cursor        int
	fuzzy         bool
	width, height int
	status        string // transient note (right side of the footer)
	errMsg        string
	renderedQuery string // last query we searched for (change detection)
	rootMode      bool   // true while the input is capturing a root path
	reconciling   bool   // drives the header shimmer animation
	startedLive   bool            // watcher armed after first reconcile
	liveCh        <-chan vaultindex.WatchEvent
	coverage      search.Coverage // cached to avoid hitting bbolt on every animation tick

	// Codex CLI animations
	animTick       int            // incremented on each tick (~60ms)
	startupVariant StartupVariant // selected randomly per session
	startupFrame   int            // 0..35 frames
	showStartup    bool           // plays on initial boot
}

func tickCmd() tea.Cmd {
	return tea.Tick(60*time.Millisecond, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

// waitForLive blocks on the next watcher flash; re-armed after each one.
func waitForLive(ch <-chan vaultindex.WatchEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return liveMsg{Action: "done"}
		}
		return liveMsg(ev)
	}
}

// watchRootCmd live-registers a root right after the add-root sweep.
func watchRootCmd(engine *search.Engine, root string) tea.Cmd {
	return func() tea.Msg {
		_ = engine.WatchRoot(root)
		return nil
	}
}

// New builds the TUI model.
func New(engine *search.Engine, cfg *config.Config) Model {
	ti := textinput.New()
	ti.Placeholder = placeholderFor(cfg)
	ti.Prompt = "❯ "
	ti.PromptStyle = StyleBold
	ti.TextStyle = StylePrimary
	ti.PlaceholderStyle = StyleMuted
	ti.CharLimit = 256
	ti.Width = 64
	ti.Focus()

	variant := RandomVariant()

	return Model{
		engine:         engine,
		cfg:            cfg,
		input:          ti,
		fuzzy:          cfg.Fuzzy,
		reconciling:    true,
		status:         "initial sweep",
		coverage:       engine.Coverage(),
		animTick:       0,
		startupVariant: variant,
		startupFrame:   0,
		showStartup:    len(cfg.Roots) > 0, // play startup animation if configured
	}
}

func placeholderFor(cfg *config.Config) string {
	if len(cfg.Roots) == 0 {
		return "no roots configured — press ctrl+n to add a folder"
	}
	return "type to search notes…"
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		tickCmd(),
		reconcileCmd(m.engine),
	)
}

func reconcileCmd(engine *search.Engine) tea.Cmd {
	return func() tea.Msg {
		_, errs := engine.ReconcileAll()
		if len(errs) > 0 {
			return reconcileDoneMsg{err: errs[0]}
		}
		return reconcileDoneMsg{}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case animTickMsg:
		m.animTick++
		if m.showStartup {
			m.startupFrame++
			if m.startupFrame >= 36 {
				m.showStartup = false
			}
		}
		return m, tickCmd()

	case reconcileDoneMsg:
		m.reconciling = false
		m.coverage = m.engine.Coverage()
		if msg.err != nil {
			m.errMsg = fmt.Sprintf("sweep: %v", msg.err)
		} else {
			m.status = "index synced"
		}
		m.runSearch()

		// Start live fsnotify watcher after initial sweep
		if !m.startedLive && len(m.cfg.Roots) > 0 {
			if err := m.engine.StartWatcher(); err == nil {
				m.startedLive = true
				m.liveCh = m.engine.LiveEvents()
				if m.liveCh != nil {
					return m, waitForLive(m.liveCh)
				}
			}
		}
		return m, nil

	case editorClosedMsg:
		if msg.err != nil {
			m.errMsg = fmt.Sprintf("editor: %v", msg.err)
		}
		return m, nil

	case liveMsg:
		switch msg.Action {
		case "done":
			m.liveCh = nil
			return m, nil
		case "added", "updated", "removed":
			m.status = fmt.Sprintf("%s %s", msg.Action, filepath.Base(msg.Path))
			m.errMsg = ""
			m.coverage = m.engine.Coverage()
			if m.input.Value() != "" {
				m.runSearch()
			}
		case "failed":
			m.errMsg = "live: " + msg.Path + ": " + msg.Detail
		}
		if m.liveCh != nil {
			return m, waitForLive(m.liveCh)
		}
		return m, nil

	case tea.KeyMsg:
		// Any interaction dismisses startup animation immediately
		if m.showStartup {
			m.showStartup = false
		}

		switch msg.Type {
		case tea.KeyCtrlC:
			return m, tea.Quit

		case tea.KeyEsc:
			if m.rootMode {
				m.rootMode = false
				m.input.Prompt = "❯ "
				m.input.Placeholder = placeholderFor(m.cfg)
				m.input.SetValue("")
				m.runSearch()
				return m, nil
			}
			return m, tea.Quit

		case tea.KeyUp:
			if m.cursor > 0 {
				m.cursor--
			}
			return m, nil

		case tea.KeyDown:
			if m.cursor < len(m.results)-1 {
				m.cursor++
			}
			return m, nil

		case tea.KeyEnter:
			if m.rootMode {
				return m, m.addRootCmd()
			}
			if m.cursor < len(m.results) {
				path := m.results[m.cursor].Doc.Path
				editor := os.Getenv("EDITOR")
				if editor == "" {
					editor = "vi"
				}
				cmd := exec.Command(editor, path)
				return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
					return editorClosedMsg{err: err}
				})
			}
			return m, nil

		case tea.KeyCtrlF:
			m.fuzzy = !m.fuzzy
			m.runSearch()
			return m, nil

		case tea.KeyCtrlN:
			m.rootMode = !m.rootMode
			if m.rootMode {
				m.input.Prompt = "❯ "
				m.input.Placeholder = "enter folder path to index…"
				m.input.SetValue("")
			} else {
				m.input.Prompt = "❯ "
				m.input.Placeholder = placeholderFor(m.cfg)
				m.input.SetValue("")
				m.runSearch()
			}
			return m, nil
		}

		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if old := m.lastQuery(); old != m.input.Value() {
			m.runSearch()
		}
		return m, cmd
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m Model) lastQuery() string { return m.renderedQuery }

func (m *Model) addRootCmd() tea.Cmd {
	path := strings.TrimSpace(m.input.Value())
	if path == "" {
		m.rootMode = false
		m.input.Prompt = "❯ "
		m.input.Placeholder = placeholderFor(m.cfg)
		return nil
	}
	if err := m.cfg.AddRoot(path); err != nil {
		m.errMsg = fmt.Sprintf("add root: %v", err)
		return nil
	}
	m.rootMode = false
	m.input.SetValue("")
	m.input.Placeholder = placeholderFor(m.cfg)
	m.status = "root added · sweeping"
	m.engine.SetRoots(m.cfg.Roots)
	m.reconciling = true
	resolved := m.cfg.Roots[len(m.cfg.Roots)-1]
	return tea.Batch(
		reconcileCmd(m.engine),
		watchRootCmd(m.engine, resolved),
	)
}

func (m *Model) runSearch() {
	query := m.input.Value()
	m.renderedQuery = query
	m.cursor = 0
	if query != "" || m.errMsg == "" {
		m.errMsg = ""
	}

	maxDist := m.cfg.MaxDistance
	if maxDist <= 0 {
		maxDist = 2
	}
	results, err := m.engine.Search(query, m.fuzzy, maxDist)
	if err != nil {
		m.errMsg = err.Error()
		results = nil
	}
	m.results = results
}

// ——— view —————————————————————————————————————————————————————————————————

func (m Model) View() string {
	w := m.width
	if w == 0 {
		w = 80
	}

	var b strings.Builder

	// 1. Startup animation or Top Header
	if m.showStartup {
		b.WriteString(m.startupVariant.Frame(m.startupFrame) + "\n\n")
	} else {
		b.WriteString(m.header() + "\n\n")
	}

	// 2. Main content area
	if m.rootMode {
		b.WriteString(m.renderAddRootDialog(w) + "\n")
	} else {
		// Input prompt
		b.WriteString("  " + m.input.View() + "\n")

		if m.errMsg != "" {
			b.WriteString("  " + StyleError.Render("✗ "+m.errMsg) + "\n")
		}

		switch {
		case len(m.results) == 0 && len(m.cfg.Roots) == 0:
			b.WriteString("\n" + m.renderWelcomeDialog(w) + "\n")

		case len(m.results) == 0 && m.input.Value() != "":
			b.WriteString("\n  " + StyleDim.Render("No matches found. Try fewer words or Ctrl+F for fuzzy matching.") + "\n")

		case len(m.results) > 0:
			b.WriteString("\n")
			maxShow := 10
			from := 0
			if m.cursor >= maxShow {
				from = m.cursor - maxShow + 1
			}
			to := min(from+maxShow, len(m.results))
			top := m.results[0].Score

			for i := from; i < to; i++ {
				b.WriteString(m.renderResultItem(i, i+1, m.results[i], top) + "\n")
			}

			// End marker per Codex gutter pattern: └ Done / End
			endMsg := fmt.Sprintf("%d results", len(m.results))
			if len(m.results) == 1 {
				endMsg = "1 result"
			}
			b.WriteString("  " + GutterEnd + StyleSuccess.Render("✓ ") + StyleDim.Render(endMsg) + "\n")
		}
	}

	// 3. Footer
	b.WriteString("\n" + m.footer())
	return b.String()
}

// header renders the minimal monochrome header.
func (m Model) header() string {
	var left strings.Builder
	left.WriteString("  " + StyleBold.Render("searcho"))

	// Status with Shimmer animation
	if m.reconciling {
		left.WriteString("  " + ShimmerWorking("Sweeping notes...", m.animTick))
	} else if m.status != "" {
		left.WriteString("  " + StyleDim.Render(m.status))
	}

	// Meta info
	nRoots := len(m.cfg.Roots)
	cov := m.coverage
	var meta []string
	if nRoots == 0 {
		meta = append(meta, StyleMuted.Render("0 roots"))
	} else {
		meta = append(meta, fmt.Sprintf("%d root%s", nRoots, plural(nRoots)))
	}
	if cov.Docs > 0 {
		meta = append(meta, fmt.Sprintf("%d docs", cov.Docs))
	}
	if m.fuzzy {
		meta = append(meta, StyleBold.Render("fuzzy"))
	}

	if len(meta) > 0 {
		left.WriteString("  " + StyleMuted.Render("· "+strings.Join(meta, " · ")))
	}

	return left.String()
}

// renderResultItem renders one hit using the Codex Line Gutter pattern:
//
//	▌ 1. Document Title     100%   now
//	│ …matching snippet with highlight…
//	│ path/to/document.md  #tag1
func (m Model) renderResultItem(i, rank int, r search.Result, top float64) string {
	sel := i == m.cursor

	var gutter string
	if sel {
		gutter = GutterActive // ▌ in Primary
	} else {
		gutter = GutterEmpty // 2 spaces
	}

	// Title line
	var titleStyle lipgloss.Style
	if sel {
		titleStyle = StyleBold
	} else {
		titleStyle = StylePrimary
	}

	pct := 0
	if top > 0 {
		pct = int(math.Round(r.Score / top * 100))
	}

	// Recency badge (monochrome, bold for recent)
	badge, badgeStyle := formatRecency(r.Doc.ModTime)

	// Score
	scoreStr := fmt.Sprintf("%3d%%", pct)
	var scoreStyle lipgloss.Style
	if pct >= 80 {
		scoreStyle = StyleBold
	} else {
		scoreStyle = StyleDim
	}

	line1 := fmt.Sprintf("  %s%s %s  %s  %s",
		gutter,
		StyleDim.Render(fmt.Sprintf("%2d.", rank)),
		titleStyle.Render(r.Doc.Title),
		badgeStyle.Render(badge),
		scoreStyle.Render(scoreStr),
	)

	// Continuation line for snippet
	contGutter := "  "
	if sel {
		contGutter += GutterCont // │ in Muted
	} else {
		contGutter += "  "
	}

	snippet := m.formatSnippet(r, sel)
	line2 := contGutter + snippet

	// Metadata line (path + tags)
	pathBudget := max(24, m.width-30)
	shortPath := shorten(r.Doc.Path, pathBudget)
	var metaParts []string
	metaParts = append(metaParts, shortPath)
	if len(r.Doc.Tags) > 0 {
		for _, tag := range r.Doc.Tags[:min(3, len(r.Doc.Tags))] {
			metaParts = append(metaParts, "#"+tag)
		}
	}

	line3 := contGutter + StyleMuted.Render(strings.Join(metaParts, "  "))

	return line1 + "\n" + line2 + "\n" + line3
}

// formatSnippet highlights matched tokens cleanly in monochrome (bold white).
func (m Model) formatSnippet(r search.Result, selected bool) string {
	if r.Snippet == "" {
		return StyleDim.Render("…")
	}

	var baseStyle lipgloss.Style
	if selected {
		baseStyle = StylePrimary
	} else {
		baseStyle = StyleDim
	}

	if len(r.Spans) == 0 {
		return baseStyle.Render(r.Snippet)
	}

	highlightStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff"))

	var b strings.Builder
	pos := 0
	for _, span := range r.Spans {
		a, c := span[0], span[1]
		if a > pos && a <= len(r.Snippet) {
			b.WriteString(baseStyle.Render(r.Snippet[pos:a]))
		}
		if a < len(r.Snippet) && c <= len(r.Snippet) && a < c {
			b.WriteString(highlightStyle.Render(r.Snippet[a:c]))
		}
		pos = max(pos, c)
	}
	if pos < len(r.Snippet) {
		b.WriteString(baseStyle.Render(r.Snippet[pos:]))
	}
	return b.String()
}

// renderAddRootDialog renders the rounded dialog for adding a root path.
func (m Model) renderAddRootDialog(width int) string {
	body := "Add a folder to index (notes vault, repo, documents):\n\n  " + m.input.View()
	options := []string{
		"[Enter] Add",
		"[Esc] Cancel",
	}
	return RenderDialog("Add Folder", body, options, width)
}

// renderWelcomeDialog renders the onboarding dialog when no roots are indexed.
func (m Model) renderWelcomeDialog(width int) string {
	body := "Searcho indexes your Obsidian vaults, code repositories,\n" +
		"and documents locally. Zero cloud. Fast as you type.\n\n" +
		"Get started by pointing searcho at a folder."
	options := []string{
		"[Ctrl+N] Add folder",
		"[Ctrl+F] Fuzzy",
		"[Esc] Quit",
	}
	return RenderDialog("Welcome to Searcho", body, options, width)
}

// footer renders the minimal bottom status line.
func (m Model) footer() string {
	cov := m.coverage

	// Coverage indicator: green dot for full, red dot for issues
	var dot string
	if cov.Files > 0 && cov.Failed == 0 {
		dot = StyleSuccess.Render("●")
	} else if cov.Failed > 0 {
		dot = StyleError.Render("●")
	} else {
		dot = StyleMuted.Render("○")
	}

	covLabel := fmt.Sprintf("coverage %d/%d", cov.Files-cov.Failed, cov.Files)
	if cov.Files == 0 {
		covLabel = "no roots"
	}

	left := fmt.Sprintf("  %s %s", dot, StyleMuted.Render(covLabel))

	help := "↑↓ select  ⏎ open  ^n root  ^f fuzzy  esc quit"
	gap := m.width - visibleLen(left) - len(help) - 4
	if gap < 2 {
		gap = 2
	}

	return left + strings.Repeat(" ", gap) + StyleMuted.Render(help)
}

// formatRecency outputs clean monochrome age text.
func formatRecency(modUnix int64) (string, lipgloss.Style) {
	if modUnix == 0 {
		return "—", StyleMuted
	}
	d := time.Since(time.Unix(modUnix, 0))
	const day = 24 * time.Hour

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
		return s, StyleSuccess // subtle green for fresh items
	}
	if d < 7*day {
		return s, StylePrimary // foreground white for recent
	}
	return s, StyleMuted // dimmed for older
}

// shorten truncates strings from the left on rune boundaries.
func shorten(p string, max int) string {
	if max <= 1 {
		return "…"
	}
	runes := []rune(p)
	if len(runes) <= max {
		return p
	}
	return "…" + string(runes[len(runes)-max:])
}

func visibleLen(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		if r == 0x1b {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		n++
	}
	return n
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Run starts the Bubbletea program.
func Run(engine *search.Engine, cfg *config.Config) error {
	p := tea.NewProgram(New(engine, cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
