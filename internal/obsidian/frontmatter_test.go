package obsidian

import (
	"reflect"
	"testing"
)

func TestDelimited(t *testing.T) {
	if obsidianDelimited("---\n") != true || obsidianDelimited("---\r\nx") != true {
		t.Error("simple --- blocks must register")
	}
	if obsidianDelimited("hello world") || obsidianDelimited("---") || obsidianDelimited("---trailing words") {
		t.Error("non-delimiter starts must not register")
	}
}

// helper keeps the test table tidy despite the exported name.
func obsidianDelimited(s string) bool { return Delimited(s) }

func TestParseTitleAndTags(t *testing.T) {
	content := "---\ntitle: \"Quantum Basics\"\ntags: [quantum, physics, reading]\n---\n\n# body\n"
	fm, ok := Parse(content)
	if !ok {
		t.Fatal("expected frontmatter to parse")
	}
	if fm.Title != "Quantum Basics" {
		t.Errorf("title = %q, want quoted value", fm.Title)
	}
	if !reflect.DeepEqual(fm.Tags, []string{"quantum", "physics", "reading"}) {
		t.Errorf("tags = %v", fm.Tags)
	}
}

func TestParseCommaAndSpaceTagForms(t *testing.T) {
	for _, val := range []string{"interview, hr", "interview  hr", "[interview, hr]"} {
		fm, ok := Parse("---\ntags: " + val + "\n---\n")
		if !ok || !reflect.DeepEqual(fm.Tags, []string{"interview", "hr"}) {
			t.Errorf("tags %q → %v", val, fm.Tags)
		}
	}
}

func TestParseMultilineDashTags(t *testing.T) {
	fm, ok := Parse("---\ntags:\n  - quantum\n  - physics\n---\n")
	// multiline "- item" lists are NOT flat key/values; parser must not crash
	// and must not hallucinate tags from the keys.
	if ok && len(fm.Tags) > 0 {
		t.Errorf("multiline list parsing out of scope — got %v", fm.Tags)
	}
}

func TestParsePlainTitle(t *testing.T) {
	fm, ok := Parse("---\ntitle: Atomic Habits notes\n---\n")
	if !ok || fm.Title != "Atomic Habits notes" {
		t.Errorf("plain title = %q", fm.Title)
	}
}
