package catalog

import (
	"bytes"
	"encoding/csv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/korean"
)

// WordFilter holds the two keyword tables the client ships: Curse.csv (masked
// out of chat) and Nickname.csv (rejected inside a character name). Both are
// CP949 like the rest of the Korean-origin data, and both match without regard
// to case, as substrings.
type WordFilter struct {
	curses   [][]rune
	nickname [][]rune
}

func loadWordFilter() (*WordFilter, error) {
	curses, err := keywords("data/Curse.csv")
	if err != nil {
		return nil, err
	}
	nickname, err := keywords("data/Nickname.csv")
	if err != nil {
		return nil, err
	}
	return &WordFilter{curses: curses, nickname: nickname}, nil
}

func keywords(name string) ([][]rune, error) {
	raw, err := files.ReadFile(name)
	if err != nil {
		return nil, err
	}
	decoded, err := korean.EUCKR.NewDecoder().Bytes(raw)
	if err != nil {
		return nil, err
	}
	reader := csv.NewReader(bytes.NewReader(decoded))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}

	words := make([][]rune, 0, len(rows))
	for i, row := range rows {
		if i == 0 || len(row) < 2 {
			continue // header
		}
		if word := strings.TrimSpace(row[1]); word != "" {
			words = append(words, []rune(strings.ToLower(word)))
		}
	}
	return words, nil
}

// Mask replaces every listed curse in text with asterisks, one per character,
// so the line keeps its shape.
func (f *WordFilter) Mask(text string) string {
	if f == nil || len(f.curses) == 0 {
		return text
	}
	original := []rune(text)
	lowered := lowerRunes(original)
	hit := make([]bool, len(original))
	any := false
	for _, word := range f.curses {
		for start := indexRunes(lowered, word, 0); start >= 0; start = indexRunes(lowered, word, start+1) {
			for i := start; i < start+len(word); i++ {
				hit[i] = true
			}
			any = true
		}
	}
	if !any {
		return text
	}
	for i := range original {
		if hit[i] {
			original[i] = '*'
		}
	}
	return string(original)
}

// NicknameAllowed reports whether a proposed character name avoids every
// banned keyword and every curse.
func (f *WordFilter) NicknameAllowed(name string) bool {
	if f == nil {
		return true
	}
	if name == "" || !utf8.ValidString(name) {
		return false
	}
	lowered := lowerRunes([]rune(name))
	for _, list := range [][][]rune{f.nickname, f.curses} {
		for _, word := range list {
			if indexRunes(lowered, word, 0) >= 0 {
				return false
			}
		}
	}
	return true
}

// lowerRunes lowers rune by rune so indexes stay aligned with the original,
// which strings.ToLower does not promise.
func lowerRunes(runes []rune) []rune {
	out := make([]rune, len(runes))
	for i, r := range runes {
		out[i] = []rune(strings.ToLower(string(r)))[0]
	}
	return out
}

func indexRunes(haystack, needle []rune, from int) int {
	for i := from; i+len(needle) <= len(haystack); i++ {
		match := true
		for j, r := range needle {
			if haystack[i+j] != r {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
