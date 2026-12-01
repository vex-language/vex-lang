package lexer

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

var (
	grammarEscape = regexp.MustCompile(`\\.`)
	grammarWord   = regexp.MustCompile(`[a-z]+`)
)

// Collects the words of every `match` and `begin` pattern in a TextMate
// grammar node.
func grammarWords(node any, words map[string]bool) {
	switch n := node.(type) {
	case map[string]any:
		for key, v := range n {
			if s, ok := v.(string); ok && (key == "match" || key == "begin") {
				s = grammarEscape.ReplaceAllString(s, " ")
				for _, w := range grammarWord.FindAllString(s, -1) {
					words[w] = true
				}
				continue
			}
			grammarWords(v, words)
		}
	case []any:
		for _, v := range n {
			grammarWords(v, words)
		}
	}
}

// Checks that the editor grammar highlights every keyword.
func TestGrammarHasEveryKeyword(t *testing.T) {
	data, err := os.ReadFile("../../editors/vscode/syntaxes/vex.tmLanguage.json")
	if err != nil {
		t.Fatal(err)
	}
	var grammar any
	if err := json.Unmarshal(data, &grammar); err != nil {
		t.Fatal(err)
	}
	words := map[string]bool{}
	grammarWords(grammar, words)
	for _, k := range Keywords() {
		if !words[k] {
			t.Errorf("editors/vscode/syntaxes/vex.tmLanguage.json doesn't highlight the keyword %q", k)
		}
	}
}
