// Package tui implements Searcho's charm-bracelet terminal UI: type-to-
// search over the live index, ranked results with match-anchored snippets,
// highlighted hits, and a coverage status bar — the trust signal.
package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"searcho/internal/search"
	"searcho/pkg/config"
)

// reconcileDoneMsg fires after the startup sweep finishes.
type reconcileDoneMsg struct{ err error }

// Model is the bubbletea root model.
type Model struct {
	engine        *search.Engine
	cfg           *config.Config
	input         textinput.Model
	results       []search.Result
	cursor        int
	fuzzy         bool
	width, height int
	status        string
	errMsg        string
	renderedQuery string // last query we searched for (change detection)
	rootMode      bool   // true while the input is capturing a root path
}

// editorClosedMsg is returned after $EDITOR exits.
type editorClosedMsg struct{}

var (
	styleBar = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#c792ea")).
			Padding(0, 1)

	styleStatus = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#697098")).
			Padding(0, 1)

	styleSelected = lipgloss.NewStyle().
			Background(lipgloss.Color("#1e2233")).
			Padding(0, 1)

	styleNormal = lipgloss.NewStyle().Padding(0, 1)

	styleTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#82aaff"))

	stylePath = lipgloss.NewStyle().Foreground(lipgloss.Color("#697098"))

	styleScore = lipgloss.NewStyle().Foreground(lipgloss.Color("#c3e88d"))

	styleSnippet = lipgloss.NewStyle().Foreground(lipgloss.Color("#d6deeb"))

	styleHighlight = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0b0e14")).
			Background(lipgloss.Color("#c3e88d"))

	styleHelp = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#697098")).
			Padding(0, 1)

	styleErr = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#f07178")).
			Padding(0, 1)
)

// New builds the TUI model; it kicks the startup reconcile sweep in the
// background so search is usable immediately and coverage arrives shortly.
func New(engine *search.Engine, cfg *config.Config) Model {
	ti := textinput.New()
	if len(cfg.Roots) == 0 {
		ti.Placeholder = "no roots yet — ctrl+n to add your vault/repo path"
	} else {
		ti.Placeholder = "search your notes…"
	}
	ti.Prompt = "❯ "
	ti.CharLimit = 256
	ti.Width = 60
	ti.Focus()

	return Model{
		engine: engine,
		cfg:    cfg,
		input:  ti,
		status: "reconciling roots…",
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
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

	case reconcileDoneMsg:
		if msg.err != nil {
			m.status = fmt.Sprintf("reconcile failed: %v", msg.err)
		} else {
			m.status = "reconciled ✓"
		}
		m.runSearch()
		return m, nil

	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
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
				m.input.Placeholder = "path to your vault / repo — enter to add"
				m.input.SetValue("")
			} else {
				m.input.Placeholder = "search your notes…"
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
		m.input.Placeholder = "search your notes…"
		return nil
	}
	if err := m.cfg.AddRoot(path); err != nil {
		m.errMsg = fmt.Sprintf("add root: %v", err)
		return nil
	}
	m.rootMode = false
	m.input.SetValue("")
	m.input.Placeholder = "search your notes…"
	m.status = "root added — reconciling…"
	m.engine.SetRoots(m.cfg.Roots)
	return reconcileCmd(m.engine)
}

func (m *Model) runSearch() {
	query := m.input.Value()
	m.renderedQuery = query
	m.cursor = 0
	m.errMsg = ""

	results, err := m.engine.Search(query, m.fuzzy, 2)
	if err != nil {
		m.errMsg = err.Error()
		results = nil
	}
	m.results = results
	cov := m.engine.Coverage()
	m.status = fmt.Sprintf("docs %d · coverage %d/%d files · failures %d",
		cov.Docs, cov.Files-cov.Failed, cov.Files, cov.Failed)
}

func (m Model) View() string {
	var b strings.Builder

	b.WriteString(styleBar.Render("⌕ searcho") + "\n")
	b.WriteString(m.input.View() + "\n")

	if m.errMsg != "" {
		b.WriteString(styleErr.Render("⚠ "+m.errMsg) + "\n")
	}

	switch {
	case len(m.results) == 0 && len(m.cfg.Roots) == 0:
		b.WriteString(styleBar.Render(" welcome to searcho") + "\n")
		b.WriteString("  no roots configured yet — indexes nothing, searches nothing.\n")
		b.WriteString("  " + styleTitle.Render("ctrl+n") + " type a vault/repo path and press enter\n")
		b.WriteString("  or quit and run: " + styleTitle.Render("searcho index ~/your/vault") + "\n")
	case len(m.results) == 0:
		b.WriteString("  " + "no matches — try fewer words, or ctrl+f for fuzzy\n")
	default:
		maxShow := 12
		// keep the cursor visible in the window
		from := 0
		if m.cursor >= maxShow {
			from = m.cursor - maxShow + 1
		}
		to := min(from+maxShow, len(m.results))

		for i := from; i < to; i++ {
			r := m.results[i]
			line := fmt.Sprintf("%s  %s  %s",
				styleTitle.Render(r.Doc.Title),
				stylePath.Render(shorten(r.Doc.Path, 46)),
				styleScore.Render(fmt.Sprintf("%.2f", r.Score)),
			)
			snippet := renderSnippet(r)
			if i == m.cursor {
				line = styleSelected.Render(line)
			}
			b.WriteString(line + "\n")
			b.WriteString(snippetStyle(i == m.cursor).Render(snippet) + "\n")
		}
	}

	cov := m.engine.Coverage()
	status := fmt.Sprintf(" %s · docs %d · coverage %d/%d · failures %d · last reconcile %s · fuzzy %s",
		m.status, cov.Docs, cov.Files-cov.Failed, cov.Files, cov.Failed,
		cov.LastReconcile.Format("15:04:05"),
		boolish(m.fuzzy))
	help := "↑/↓ select · enter open · ctrl+n add root · ctrl+f fuzzy · esc quit"

	b.WriteString("\n")
	b.WriteString(styleStatus.Render(status) + "\n")
	b.WriteString(styleHelp.Render(help) + "\n")
	return b.String()
}

// snippetStyle picks the snippet base style; selection emphasizes via the
// line background, so snippets keep the normal tone either way.
func snippetStyle(selected bool) lipgloss.Style {
	_ = selected
	return styleSnippet
}

// renderSnippet highlights the matched byte spans inside a result snippet.
func renderSnippet(r search.Result) string {
	if len(r.Spans) == 0 {
		return styleSnippet.Render(r.Snippet)
	}
	var b strings.Builder
	pos := 0
	for _, span := range r.Spans {
		a, c := span[0], span[1]
		if a > pos {
			b.WriteString(styleSnippet.Render(r.Snippet[pos:a]))
		}
		b.WriteString(styleHighlight.Render(r.Snippet[min(a, c):c]))
		pos = c
	}
	if pos < len(r.Snippet) {
		b.WriteString(styleSnippet.Render(r.Snippet[pos:]))
	}
	return b.String()
}

// shorten truncates long paths from the left (where personal vaults are deep).
func shorten(p string, max int) string {
	if len(p) <= max {
		return p
	}
	return "…" + p[len(p)-max:]
}

func boolish(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// Run starts the TUI in alt-screen mode.
func Run(engine *search.Engine, cfg *config.Config) error {
	p := tea.NewProgram(New(engine, cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
