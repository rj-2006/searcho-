// Package obsidian understands vault conventions on top of plain text
// content: frontmatter (naive, no YAML dependency) so a note's declared
// title and tags become part of search and display. Personal vaults use
// small, boring frontmatter — flat key/values; that is exactly what this
// parses, honestly, instead of pretending to be a YAML engine.
package obsidian

import (
	"strings"
)

// Frontmatter is the useful subset parsed from a ---
// delimitered block.
type Frontmatter struct {
	Title string
	Tags  []string
}

// IsFrontmatter reports whether content opens with a --- delimiter line.
func Delimited(content string) bool {
	if !strings.HasPrefix(content, "---") {
		return false
	}
	rest := content[3:]
	if len(rest) == 0 {
		return false
	}
	// "---\n" or "---\r\n" both count; "---something" is content, not a delimiter.
	return rest[0] == '\n' || (len(rest) > 1 && rest[1] == '\n' && rest[0] == '\r')
}

// Parse reads the opening frontmatter of content. A truly empty block
// yields ok=false.
func Parse(content string) (fm *Frontmatter, ok bool) {
	if !Delimited(content) {
		return nil, false
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(content[3:], "\n"), "\r\n")
	lines := strings.Split(rest, "\n")
	fm = &Frontmatter{}
	sawValue := false
	for _, line := range lines {
		trim := strings.TrimRight(line, "\r")
		// end at the closing delimiter
		if strings.TrimSpace(trim) == "---" {
			break
		}
		key, val, found := strings.Cut(trim, ":")
		if !found {
			continue // not a flat key/value — out of scope for this parser
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch strings.ToLower(key) {
		case "title":
			fm.Title = unquote(val)
			sawValue = fm.Title != "" || sawValue
		case "tags":
			fm.Tags = append(fm.Tags, tagList(val)...)
			sawValue = sawValue || len(fm.Tags) > 0
		}
	}
	ok = sawValue
	return fm, ok
}

// tagList handles the three boring shapes: "[a, b]", "a, b", "a  b".
func tagList(val string) []string {
	val = strings.TrimSpace(val)
	if val == "" || val == "[]" || val == "{}" {
		return nil
	}
	val = strings.TrimPrefix(strings.TrimPrefix(val, "["), "]")
	val = strings.TrimSuffix(strings.TrimPrefix(val, "{"), "}")
	val = strings.ReplaceAll(val, `"`, "")
	val = strings.ReplaceAll(val, "[", " ")
	val = strings.ReplaceAll(val, "]", " ")

	var out []string
	for _, part := range strings.FieldsFunc(val, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	}) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
