// Command icons writes web/dist/icons/icons.json and emojis.json, the icons and emojis
// of the icon picker of a category, which the server searches in english and russian,
// and tabler-sprite.svg, which it takes the icons it inlines in pages from. Run by go generate
// in internal/icons, from the files of web/icons and the translations of
// web/locales/icons:
//
//   - tabler.json: the Tabler icons as [name, category, tags], from icons.json of
//     @tabler/icons 3.53.0 (MIT license, https://tabler.io/icons);
//   - tabler-sprite.svg: their outline icons as <symbol id="tabler-name">, copied as is;
//   - web/locales/icons/ru.json: the russian names of the categories, the russian words of the
//     words of the icon names, and more russian words of some icons;
//   - emojibase: compact.json and messages.json of emojibase-data 18.0.0 for en and ru
//     (MIT license, https://emojibase.dev).
//
// icons.json is {"groups": [group], "icons": [[name, group key, words]]}, the words the
// tags and the russian words in lowercase. emojis.json is {"groups": [group], "emojis":
// [[emoji, group key, {lang: name}, words]]}, in the order of Unicode, without the skin
// tone components. A group is {"key", "labels": {lang: name}}.
package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// _out is under web/dist, embedded but not served, built and not committed, see make
// generate.
const _out = "../../web/dist/icons/"

// _in holds the source files it reads, _locales their translations: those of the
// emojis come with emojibase, so they stay in _in.
const (
	_in      = "../../web/icons/"
	_locales = "../../web/locales/icons/"
)

// _firstGroups lead the icon groups: those of common expenses and income. The others
// follow by name.
var _firstGroups = []string{
	"E-commerce", "Food", "Vehicles", "Buildings", "Health", "Sport", "Currencies", "Devices", "Animals", "Nature",
}

type group struct {
	Key    string            `json:"key"`
	Labels map[string]string `json:"labels"`
}

func main() {
	if err := os.MkdirAll(_out, 0o755); err != nil { //nolint:gosec // public static files
		log.Fatal(err)
	}
	if err := writeIcons(); err != nil {
		log.Fatal(err)
	}
	if err := writeEmojis(); err != nil {
		log.Fatal(err)
	}
	sprite, err := os.ReadFile(_in + "tabler-sprite.svg")
	if err != nil {
		log.Fatal(err)
	}
	if err := writeFile("tabler-sprite.svg", sprite); err != nil {
		log.Fatal(err)
	}
}

func writeIcons() error {
	rows, err := readJSON[[][3]string](_in + "tabler.json")
	if err != nil {
		return err
	}
	ru, err := readJSON[tablerRU](_locales + "ru.json")
	if err != nil {
		return err
	}

	var rest []string
	icons := make([][3]string, 0, len(rows))
	for _, r := range rows {
		name, cat := r[0], r[1]
		if _, ok := ru.Groups[cat]; !ok {
			return fmt.Errorf("locales/icons/ru.json: no russian name of group %q", cat)
		}
		if !slices.Contains(_firstGroups, cat) && !slices.Contains(rest, cat) {
			rest = append(rest, cat)
		}
		words := strings.Fields(strings.ToLower(r[2]))
		for part := range strings.SplitSeq(name, "-") {
			words = append(words, strings.Fields(ru.Words[part])...)
		}
		words = append(words, strings.Fields(ru.Icons[name])...)
		icons = append(icons, [3]string{name, cat, strings.Join(unique(words), " ")})
	}
	slices.Sort(rest)
	var groups []group
	for _, g := range append(slices.Clone(_firstGroups), rest...) {
		groups = append(groups, group{Key: g, Labels: map[string]string{"en": g, "ru": ru.Groups[g]}})
	}
	return writeJSON("icons.json", map[string]any{"groups": groups, "icons": icons})
}

// tablerRU is web/locales/icons/ru.json.
type tablerRU struct {
	Groups map[string]string `json:"groups"`
	Words  map[string]string `json:"words"`
	Icons  map[string]string `json:"icons"`
}

// emoji is an emoji of compact.json; Group, a number, is empty for the regional
// indicators, the letters of the flags, which are no emojis of their own.
type emoji struct {
	Group   jsontext.Value `json:"group"`
	HexCode string         `json:"hexcode"`
	Label   string         `json:"label"`
	Order   int            `json:"order"`
	Tags    []string       `json:"tags"`
	Unicode string         `json:"unicode"`
}

type messages struct {
	Groups []struct {
		Message string `json:"message"`
		Order   int    `json:"order"`
	} `json:"groups"`
}

// _components is the emojibase group of the skin tone components, not emojis of their own.
const _components = "2"

func writeEmojis() error {
	ru, err := readJSON[[]emoji](_in + "emojibase/ru.json")
	if err != nil {
		return err
	}
	en, err := readJSON[[]emoji](_in + "emojibase/en.json")
	if err != nil {
		return err
	}
	ruMsgs, err := readJSON[messages](_in + "emojibase/ru.messages.json")
	if err != nil {
		return err
	}
	enMsgs, err := readJSON[messages](_in + "emojibase/en.messages.json")
	if err != nil {
		return err
	}

	enByHex := make(map[string]emoji, len(en))
	for _, e := range en {
		enByHex[e.HexCode] = e
	}
	slices.SortFunc(ru, func(a, b emoji) int { return a.Order - b.Order })
	var emojis [][4]any
	for _, r := range ru {
		if len(r.Group) == 0 || string(r.Group) == _components {
			continue
		}
		e := enByHex[r.HexCode]
		words := append(strings.Fields(strings.ToLower(r.Label+" "+e.Label)), r.Tags...)
		words = append(words, e.Tags...)
		emojis = append(emojis, [4]any{
			r.Unicode, string(r.Group), map[string]string{"en": e.Label, "ru": r.Label}, strings.Join(unique(words), " "),
		})
	}
	ruGroups := make(map[int]string, len(ruMsgs.Groups))
	for _, g := range ruMsgs.Groups {
		ruGroups[g.Order] = g.Message
	}
	var groups []group
	for _, g := range enMsgs.Groups {
		if strconv.Itoa(g.Order) == _components {
			continue
		}
		ru, ok := ruGroups[g.Order]
		if !ok {
			return fmt.Errorf("ru.messages.json: no group %d", g.Order)
		}
		groups = append(groups, group{
			Key:    strconv.Itoa(g.Order),
			Labels: map[string]string{"en": capitalize(g.Message), "ru": capitalize(ru)},
		})
	}
	return writeJSON("emojis.json", map[string]any{"groups": groups, "emojis": emojis})
}

// unique returns words in lowercase with ё as е, each once, in their order.
func unique(words []string) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.ReplaceAll(strings.ToLower(w), "ё", "е")
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func readJSON[T any](path string) (T, error) {
	var v T
	b, err := os.ReadFile(path) //nolint:gosec // the files of web/icons and web/locales/icons
	if err != nil {
		return v, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

func writeJSON(name string, v any) error {
	// map keys sorted, so the files change only with their sources
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("marshal %s: %w", name, err)
	}
	return writeFile(name, append(b, '\n'))
}

func writeFile(name string, b []byte) error {
	// an unchanged file is left alone: no rebuild by a watcher, no write to a dist
	// another user owns
	if old, err := os.ReadFile(_out + name); err == nil && bytes.Equal(old, b) { //nolint:gosec // our own output
		return nil
	}
	if err := os.WriteFile(_out+name, b, 0o644); err != nil { //nolint:gosec // a public static file
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}
