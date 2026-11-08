// Package tui implements Searcho's charm-bracelet terminal UI: type-to-
// search over the live index, ranked result cards with match-anchored
// snippets, highlighted hits, readable %-of-top scores, recency badges —
// and a coverage footer that keeps the index honest.
package tui

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"searcho/internal/search"
	"searcho/pkg/config"
)

// ——— messages ————————————————————————————————————————————————————————————

// reconcileDoneMsg fires after a startup or add-root sweep finishes.
type reconcileDoneMsg struct{ err error }

// editorClosedMsg is returned after $EDITOR exits.
type editorClosedMsg struct{}

// ——— model ———————————————————————————————————————————————————————————————

// Model is the bubbletea root model.
type Model struct {
	engine        *search.Engine
	cfg           *config.Config
	input         textinput.Model
	spinner       spinner.Model
	results       []search.Result
	cursor        int
	fuzzy         bool
	width, height int
	status        string // transient note (right side of the footer)
	errMsg        string
	renderedQuery string // last query we searched for (change detection)
	rootMode      bool   // true while the input is capturing a root path
	reconciling   bool   // drives the header spinner
}

// New builds the TUI model; it kicks the startup reconcile sweep in the
// background so search is usable immediately and coverage arrives shortly.
func New(engine *search.Engine, cfg *config.Config) Model {
	ti := textinput.New()
	ti.Placeholder = placeholderFor(cfg)
	ti.Prompt = "❯ "
	ti.CharLimit = 256
	ti.Width = 64
	ti.Focus()

	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = styleAccent

	return Model{
		engine:      engine,
		cfg:         cfg,
		input:       ti,
		spinner:     sp,
		reconciling: true,
		status:      "first sweep…",
	}
}

func placeholderFor(cfg *config.Config) string {
	if len(cfg.Roots) == 0 {
		return "no roots yet — press ctrl+n and point me at a folder"
	}
	return "search your notes…"
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		m.spinner.Tick,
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

	case spinner.TickMsg:
		if m.reconciling {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case reconcileDoneMsg:
		m.reconciling = false
		if msg.err != nil {
			m.errMsg = fmt.Sprintf("sweep: %v", msg.err)
		} else {
			m.status = "sweep ✓"
		}
		m.runSearch()
		return m, nil

	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			return m, tea.Quit
		case tea.KeyEsc:
			if m.rootMode {
				// esc cancels root capture; it is already the global quit key.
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
					if err != nil {
						m.errMsg = err.Error()
					}
					return editorClosedMsg{}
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
				m.input.Prompt = "+ "
				m.input.Placeholder = "type a folder path — your vault, repo, notes dir"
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

// lastQuery is a tiny helper so Update can detect query changes.
func (m Model) lastQuery() string { return m.renderedQuery }

// addRootCmd registers the path typed in rootMode as a new root, saves the
// config, and launches a reconcile sweep for everything. Runs in the tea
// command goroutine (busy work stays off Update).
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
	m.status = "root added — sweeping…"
	m.engine.SetRoots(m.cfg.Roots)
	m.reconciling = true
	return tea.Batch(m.spinner.Tick, reconcileCmd(m.engine))
}

func (m *Model) runSearch() {
	query := m.input.Value()
	m.renderedQuery = query
	m.cursor = 0
	if query != "" || m.errMsg == "" {
		m.errMsg = ""
	}

	results, err := m.engine.Search(query, m.fuzzy, 2)
	if err != nil {
		m.errMsg = err.Error()
		results = nil
	}
	m.results = results
}

// ——— palette —————————————————————————————————————————————————————————————
// A cool glass-on-dark scheme: deep blue accents, jade highlights, one
// warm yellow for attention. Nothing screams; everything glows quietly.

var (
	styleAccent     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#82aaff"))
	styleLogo       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#c792ea"))
	styleRule       = lipgloss.NewStyle().Foreground(lipgloss.Color("#2a2f45"))
	styleDim        = lipgloss.NewStyle().Foreground(lipgloss.Color("#697098"))
	styleTitle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#d6deeb"))
	styleTitleSel   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff"))
	stylePath       = lipgloss.NewStyle().Foreground(lipgloss.Color("#697098"))
	styleSnippet    = lipgloss.NewStyle().Foreground(lipgloss.Color("#8b93b0"))
	styleSnippetSel = lipgloss.NewStyle().Foreground(lipgloss.Color("#d6deeb"))
	styleHighlight  = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0b0e14")).
			Background(lipgloss.Color("#c3e88d"))

	styleCardSel = lipgloss.NewStyle().
			Background(lipgloss.Color("#1e2233")).
			Padding(0, 1)

	styleFresh  = lipgloss.NewStyle().Foreground(lipgloss.Color("#c3e88d")) // jade: hours old
	styleWarm   = lipgloss.NewStyle().Foreground(lipgloss.Color("#ffcb6b")) // gold: days old
	styleStale  = lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")) // dim: months old
	styleErr    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#f07178"))
	styleChip   = lipgloss.NewStyle().Foreground(lipgloss.Color("#2a2f45"))
	styleHelp   = lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89"))
	styleDotOK  = lipgloss.NewStyle().Foreground(lipgloss.Color("#c3e88d"))
	styleDotMid = lipgloss.NewStyle().Foreground(lipgloss.Color("#ffcb6b"))
	styleDotBad = lipgloss.NewStyle().Foreground(lipgloss.Color("#f07178"))

	styleWelcome = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#3d4366")).
			Padding(1, 2)
)

func scoreStyle(pct int) lipgloss.Style {
	switch {
	case pct >= 75:
		return styleAccent
	case pct >= 35:
		return styleWarm
	default:
		return styleDim
	}
}

// ——— view —————————————————————————————————————————————————————————————————

func (m Model) View() string {
	w := m.width
	if w == 0 {
		w = 80
	}

	var b strings.Builder
	b.WriteString(m.header() + "\n")
	b.WriteString(styleRule.Render(strings.Repeat("─", min(w, 100))) + "\n")
	b.WriteString(m.input.View() + "\n")

	if m.errMsg != "" {
		b.WriteString(styleErr.Render(" ⚠ "+m.errMsg) + "\n")
	}

	switch {
	case len(m.results) == 0 && len(m.cfg.Roots) == 0:
		b.WriteString("\n")
		b.WriteString(m.welcomeCard())
	case len(m.results) == 0 && m.input.Value() != "":
		b.WriteString(styleDim.Render("   no matches — try fewer words, or ctrl+f for fuzzy") + "\n")
	case len(m.results) > 0:
		b.WriteString("\n")
		maxShow := 12
		from := 0
		if m.cursor >= maxShow {
			from = m.cursor - maxShow + 1
		}
		to := min(from+maxShow, len(m.results))
		top := m.results[0].Score
		for i, rank := from, from+1; i < to; i, rank = i+1, rank+1 {
			b.WriteString(m.card(i, rank, m.results[i], top) + "\n")
		}
	}

	b.WriteString("\n" + m.footer())
	return b.String()
}

// header renders the logo, the live spinner while sweeping, and the chips.
func (m Model) header() string {
	logo := " ⌕ " + styleLogo.Render("searcho")
	if m.reconciling {
		logo += " " + m.spinner.View() + " sweeping"
	}
	logo += "   " + m.chips() + " " + (inputHeader(m))
	return logo
}

func inputHeader(m Model) string {
	if m.rootMode {
		return styleLogo.Render("＋ adding root — esc cancels")
	}
	return ""
}

// chips summarize index state in one glanceable row.
func (m Model) chips() string {
	var parts []string

	n := len(m.cfg.Roots)
	if n == 0 {
		parts = append(parts, styleErr.Render("✗ no roots"))
	} else {
		parts = append(parts, styleAccent.Render(fmt.Sprintf("◈ %d root%s", n, plural(n))))
	}

	if cov := m.engine.Coverage(); cov.Docs > 0 {
		parts = append(parts, styleDim.Render(fmt.Sprintf("◇ %d doc%s", cov.Docs, plural(cov.Docs))))
	}

	if m.fuzzy {
		parts = append(parts, styleLogo.Render("⚡ fuzzy"))
	} else {
		parts = append(parts, styleChip.Render("⚡ fuzzy"))
	}
	return strings.Join(parts, " ")
}

// card renders one ranked hit: rank marker, title, recency badge,
// %-of-top-score, path — and the highlighted snippet on the next line.
func (m Model) card(i, rank int, r search.Result, top float64) string {
	sel := i == m.cursor

	marker := styleDim.Render(fmt.Sprintf("%d.", rank))
	if sel {
		marker = styleAccent.Render("▸")
	}
	title := styleTitle.Render(r.Doc.Title)
	if sel {
		title = styleTitleSel.Render(r.Doc.Title)
	}
	badge, badgeStyle := relBadge(r.Doc.ModTime)

	pct := 0
	if top > 0 {
		pct = int(math.Round(r.Score / top * 100))
	}
	score := fmt.Sprintf("%3d%%", pct)

	// Reserve room for rank, badge, and score columns before truncating.
	pathBudget := max(20, m.width-hudWidth(18))
	path := stylePath.Render(shorten(r.Doc.Path, pathBudget))

	head := fmt.Sprintf(" %s %s  %s  %s  %s",
		marker,
		title,
		badgeStyle.Render(badge),
		scoreStyle(pct).Render(score),
		path,
	)

	snippet := m.snippetFor(r)
	if sel {
		head = styleCardSel.Render(head)
		snippet = styleCardSel.Render("  " + snippet)
	} else {
		snippet = "  " + snippet
	}
	return head + "\n" + snippetStyle(sel).Render(snippet)
}

func snippetStyle(selected bool) lipgloss.Style {
	if selected {
		return styleSnippetSel
	}
	return styleSnippet
}

func (m Model) snippetFor(r search.Result) string {
	if len(r.Spans) == 0 {
		return r.Snippet
	}
	var b strings.Builder
	pos := 0
	for _, span := range r.Spans {
		a, c := span[0], span[1]
		if a > pos {
			b.WriteString(r.Snippet[pos:a])
		}
		b.WriteString(styleHighlight.Render(r.Snippet[min(a, c):c]))
		pos = c
	}
	if pos < len(r.Snippet) {
		b.WriteString(r.Snippet[pos:])
	}
	return b.String()
}

// welcomeCard is the first-run state: short, confident, action-first.
func (m Model) welcomeCard() string {
	body := strings.Join([]string{
		styleLogo.Render("your terminal, with a memory"),
		"",
		"  searcho indexes notes and repos on your machine — locally,\n" +
			"  no cloud, no account, instant as you type.",
		"",
		"  " + styleAccent.Render("press ctrl+n") + " and point me at a folder — a notes vault,\n" +
			"  a project repo, a documentation tree. any folder works.",
		"",
		styleDim.Render("  or from another terminal:  searcho index ~/your/notes"),
	}, "\n")
	return styleWelcome.Render(body)
}

// footer keeps the promise: coverage at a glance, last sweep, transient note.
func (m Model) footer() string {
	cov := m.engine.Coverage()

	dot, label := m.coverageDot(cov)
	sweep := relSweep(cov.LastReconcile)

	left := fmt.Sprintf(" %s %s · sweep %s", dot, label, sweep)
	if m.status != "" {
		left += "  ·  " + styleDim.Render(m.status)
	}
	help := "↑↓ select · ⏎ open · ^n root · ^f fuzzy · esc quit"
	pad := m.width - len(help) - visibleLen(left)
	if pad < 2 {
		pad = 2
	}
	return left + strings.Repeat(" ", pad) + styleHelp.Render(help)
}

func (m Model) coverageDot(cov search.Coverage) (string, string) {
	label := fmt.Sprintf("coverage %d/%d (%d failed)", cov.Files-cov.Failed, cov.Files, cov.Failed)
	if cov.Files == 0 {
		return styleDotBad.Render("●"), stylePath.Render("no coverage yet")
	}
	ratio := float64(cov.Files-cov.Failed) / float64(cov.Files)
	switch {
	case ratio >= 0.99:
		return styleDotOK.Render("●"), stylePath.Render(label)
	case ratio >= 0.90:
		return styleDotMid.Render("●"), stylePath.Render(label)
	default:
		return styleDotBad.Render("●"), stylePath.Render(label)
	}
}

// ——— helpers ——————————————————————————————————————————————————————————————

// relBadge turns a modification time into a glanceable age chip: now/2h/3d/2mo/1y.
func relBadge(modUnix int64) (string, lipgloss.Style) {
	const day = 24 * time.Hour
	d := time.Since(time.Unix(modUnix, 0))
	if modUnix == 0 {
		return "—", styleStale
	}
	switch {
	case d < 5*time.Minute:
		return "now", styleFresh
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes())), styleFresh
	case d < day:
		return fmt.Sprintf("%dh", int(d.Hours())), styleFresh
	case d < 14*day:
		return fmt.Sprintf("%dd", int(d.Hours()/24)), styleWarm
	case d < 60*day:
		return fmt.Sprintf("%dw", int(d.Hours()/(24*7))), styleWarm
	case d < 365*day:
		return fmt.Sprintf("%dmo", int(d.Hours()/(24*30))), styleStale
	default:
		return fmt.Sprintf("%dy", int(d.Hours()/(24*365))), styleStale
	}
}

// relSweep renders when the last reconcile ran, from the human's side of it.
func relSweep(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	switch {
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

// shorten truncates long paths from the left (where personal vaults are deep).
func shorten(p string, max int) string {
	if max <= 1 {
		return "…"
	}
	if len(p) <= max {
		return p
	}
	return "…" + p[len(p)-max:]
}

// hudWidth is the fixed chrome a card reserves (rank + badge + score + gaps).
func hudWidth(extra int) int { return 20 + extra }

// visibleLen approximates printable width (we only use ASCII in the footer).
func visibleLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0x2500 { // box-drawing glyphs count as one cell
			n += 1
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

// Run starts the TUI in alt-screen mode.
func Run(engine *search.Engine, cfg *config.Config) error {
	p := tea.NewProgram(New(engine, cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
