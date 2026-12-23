package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/gameid"
	"github.com/heroiclabs/nakama-common/runtime"
)

const MaxMessageUTF16 = 200
const MaskChar = '*'

var (
	ErrMessageTooLong = runtime.NewError("message exceeds 200 UTF-16 code units", 3)
	ErrEmptyMessage   = runtime.NewError("message text is empty", 3)
)

// DefaultWords is a small authoritative English placeholder, replaceable by
// operators through WordList configuration. Configure it before constructing
// filters; each filter snapshots the list and never reads it again.
var DefaultWords = []string{"ass", "damn", "hell", "shit"}

// WordList contains game-specific lists. Empty game IDs alias DefaultGameID;
// an explicit DefaultGameID entry takes precedence over the alias. A game with
// no entry uses DefaultWords, not another game's configured list. An explicit
// empty list disables masking for that game.
type WordList map[string][]string

type filterWords struct {
	words  []string
	folded [][]rune
}

// Filter is immutable after construction and safe for concurrent use.
type Filter struct {
	lists    map[string]filterWords
	defaults filterWords
}

func compileWords(words []string) filterWords {
	result := filterWords{words: append([]string(nil), words...)}
	for _, word := range words {
		if strings.TrimSpace(word) == "" {
			continue // Invalid direct input must never match an empty substring.
		}
		runes := []rune(word)
		for i, r := range runes {
			runes[i] = foldRune(r)
		}
		result.folded = append(result.folded, runes)
	}
	return result
}

// foldRune selects one representative from the Unicode simple-fold cycle.
// Lowercasing alone would miss equivalents such as the long s and final sigma.
func foldRune(r rune) rune {
	minimum := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		if next < minimum {
			minimum = next
		}
	}
	return minimum
}

func NewFilter(lists WordList) *Filter {
	f := &Filter{lists: make(map[string]filterWords, len(lists)), defaults: compileWords(DefaultWords)}
	for game, words := range lists {
		if game == "" {
			if _, explicit := lists[constants.DefaultGameID]; explicit {
				continue
			}
		}
		f.lists[constants.GameOrDefault(game)] = compileWords(words)
	}
	return f
}

func (f *Filter) wordSet(game string) filterWords {
	if words, ok := f.lists[constants.GameOrDefault(game)]; ok {
		return words
	}
	return f.defaults
}

// Words returns a copy so callers cannot mutate the filter's configuration.
func (f *Filter) Words(game string) []string {
	return append([]string(nil), f.wordSet(game).words...)
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// matches visits all whole-word matches, including overlapping configured words.
func (f *Filter) matches(game, text string, visit func(start, end int) bool) {
	runes := []rune(text)
	for start := range runes {
		if start > 0 && wordRune(runes[start-1]) {
			continue
		}
		for _, word := range f.wordSet(game).folded {
			end := start + len(word)
			if end > len(runes) || (end < len(runes) && wordRune(runes[end])) {
				continue
			}
			matched := true
			for i, r := range word {
				if foldRune(runes[start+i]) != r {
					matched = false
					break
				}
			}
			if matched && !visit(start, end) {
				return
			}
		}
	}
}

// Contains reports a filter match, allowing callers to choose rejection policy.
func (f *Filter) Contains(game, text string) bool {
	found := false
	f.matches(game, text, func(_, _ int) bool { found = true; return false })
	return found
}

// Mask replaces every matched UTF-16 code unit with one MaskChar.
func (f *Filter) Mask(game, text string) (masked string, changed bool) {
	runes := []rune(text)
	var marked []bool
	f.matches(game, text, func(start, end int) bool {
		if marked == nil {
			marked = make([]bool, len(runes))
		}
		for i := start; i < end; i++ {
			marked[i] = true
		}
		return true
	})
	if marked == nil {
		return text, false
	}
	var result strings.Builder
	result.Grow(len(text))
	for i, r := range runes {
		if marked[i] {
			for n := utf16.RuneLen(r); n > 0; n-- {
				result.WriteRune(MaskChar)
			}
		} else {
			result.WriteRune(r)
		}
	}
	masked = result.String()
	return masked, masked != text
}

// ValidateLength refuses blank and oversized messages without truncating text.
func ValidateLength(text string) error {
	if strings.TrimSpace(text) == "" {
		return ErrEmptyMessage
	}
	units := 0
	for _, r := range text {
		units += utf16.RuneLen(r)
		if units > MaxMessageUTF16 {
			return ErrMessageTooLong
		}
	}
	return nil
}

// ParseFilterConfig parses an operator replacement without performing storage I/O.
// The empty game key is accepted as the default-game alias described by WordList.
func ParseFilterConfig(raw []byte) (WordList, error) {
	var lists WordList
	if err := json.Unmarshal(raw, &lists); err != nil {
		return nil, fmt.Errorf("chat filter configuration: %w", err)
	}
	if lists == nil {
		return nil, fmt.Errorf("chat filter configuration must be an object")
	}
	for game, words := range lists {
		if game != "" && !gameid.ValidGameID(game) {
			return nil, fmt.Errorf("chat filter configuration: invalid game id %q", game)
		}
		if words == nil {
			return nil, fmt.Errorf("chat filter configuration: words for %q must be an array", game)
		}
		for _, word := range words {
			if strings.TrimSpace(word) == "" {
				return nil, fmt.Errorf("chat filter configuration: empty word for %q", game)
			}
		}
	}
	return lists, nil
}
