package chat

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

func TestFilterMask(t *testing.T) {
	f := NewFilter(WordList{"foo": {"ass", "café", "silly", "σ", "𐐀", "bad word", "bad"}, "empty": {}})
	tests := []struct {
		name, game, text, want string
		changed                bool
	}{
		{"case", "foo", "ASS Ass ass", "*** *** ***", true},
		{"boundaries", "foo", "class assassin ass2 2ass éass assé", "class assassin ass2 2ass éass assé", false},
		{"punctuation", "foo", "(ass),_ass!", "(***),_***!", true},
		{"unicode and emoji", "foo", "😀CAFÉ😀", "😀****😀", true},
		{"simple fold long s", "foo", "ſilly", "*****", true},
		{"simple fold sigma", "foo", "Σ ς σ", "* * *", true},
		{"non BMP match", "foo", "𐐨!", "**!", true},
		{"overlap", "foo", "bad word", "********", true},
		{"per game", "foo", "hell silly", "hell *****", true},
		{"fallback", "unknown", "hell", "****", true},
		{"empty list", "empty", "ass hell", "ass hell", false},
		{"empty text", "foo", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := f.Mask(tt.game, tt.text)
			if got != tt.want || changed != tt.changed {
				t.Fatalf("Mask = (%q, %v), want (%q, %v)", got, changed, tt.want, tt.changed)
			}
			if len(utf16.Encode([]rune(got))) != len(utf16.Encode([]rune(tt.text))) {
				t.Fatal("mask changed UTF-16 length")
			}
			if got := f.Contains(tt.game, tt.text); got != tt.changed {
				t.Errorf("Contains = %v, want %v", got, tt.changed)
			}
		})
	}
}

func TestFilterDefaultsAndAliases(t *testing.T) {
	for _, tt := range []struct {
		name             string
		lists            WordList
		game, text, want string
	}{
		{"builtin", nil, "", "hell", "****"},
		{"empty alias", WordList{"": {"custom"}}, constants.DefaultGameID, "custom", "******"},
		{"default alias", WordList{constants.DefaultGameID: {"custom"}}, "", "custom", "******"},
		{"explicit wins", WordList{"": {"alias"}, constants.DefaultGameID: {}}, "", "alias hell", "alias hell"},
		{"no cross game fallback", WordList{"": {"custom"}}, "foo", "custom hell", "custom ****"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := NewFilter(tt.lists).Mask(tt.game, tt.text)
			if got != tt.want {
				t.Fatalf("Mask = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFilterImmutableAndConcurrent(t *testing.T) {
	words := []string{"custom"}
	lists := WordList{"foo": words}
	f := NewFilter(lists)
	words[0] = "changed"
	lists["foo"] = []string{"replacement"}
	copy := f.Words("foo")
	copy[0] = "mutated"
	if got := f.Words("foo"); !reflect.DeepEqual(got, []string{"custom"}) {
		t.Fatalf("Words = %v", got)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if got, changed := f.Mask("foo", "CUSTOM"); got != "******" || !changed {
					t.Errorf("Mask = (%q, %v)", got, changed)
				}
				if !f.Contains("foo", "custom") {
					t.Error("missing match")
				}
				_ = f.Words("foo")
			}
		}()
	}
	wg.Wait()
}

func TestValidateLength(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       error
	}{
		{"199", strings.Repeat("a", 199), nil},
		{"200", strings.Repeat("a", 200), nil},
		{"201", strings.Repeat("a", 201), ErrMessageTooLong},
		{"199 with pair", strings.Repeat("a", 197) + "😀", nil},
		{"200 with pair", strings.Repeat("a", 198) + "😀", nil},
		{"201 with pair", strings.Repeat("a", 199) + "😀", ErrMessageTooLong},
		{"100 pairs", strings.Repeat("😀", 100), nil},
		{"empty", "", ErrEmptyMessage},
		{"whitespace", " \t\n\r\u2003", ErrEmptyMessage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidateLength(tt.text); got != tt.want {
				t.Fatalf("ValidateLength = %v, want %v", got, tt.want)
			}
		})
	}
	if ErrEmptyMessage.Code != 3 || ErrMessageTooLong.Code != 3 {
		t.Fatal("validation errors must use InvalidArgument (3)")
	}
}

func TestParseFilterConfig(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		valid     bool
	}{
		{"games", `{"cuvara":["hell"],"foo":["café"]}`, true},
		{"default alias", `{"": ["custom"]}`, true},
		{"empty lists", `{"foo":[]}`, true},
		{"empty object", `{}`, true},
		{"malformed", `{`, false},
		{"null", `null`, false},
		{"array", `[]`, false},
		{"invalid game", `{"Bad-ID":["word"]}`, false},
		{"reserved game", `{"map":["word"]}`, false},
		{"empty word", `{"foo":[""]}`, false},
		{"blank word", `{"foo":[" \t"]}`, false},
		{"wrong list type", `{"foo":"word"}`, false},
		{"wrong word type", `{"foo":[12]}`, false},
		{"null list", `{"foo":null}`, false},
		{"null word", `{"foo":[null]}`, false},
		{"trailing value", `{} {}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lists, err := ParseFilterConfig([]byte(tt.raw))
			if (err == nil) != tt.valid {
				t.Fatalf("ParseFilterConfig = %v, want valid %v", err, tt.valid)
			}
			if tt.valid {
				f := NewFilter(lists)
				for game, words := range lists {
					if got := f.Words(game); len(got) != len(words) {
						t.Fatal("lost configured words")
					}
				}
			}
		})
	}
}
