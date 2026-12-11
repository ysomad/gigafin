// Package icons finds the built-in category icons: the outline icons of Tabler 3.53.0
// (MIT license, https://tabler.io/icons), drawn from web/static/lib/tabler-sprite.svg,
// and the emojis. web/static/dist/icons/icons.json lists the icons, and emojis.json the
// emojis, for the icon picker of the UI, searched in english and russian; cmd/icons
// writes both from web/icons, see make bundle. Search ranks the icons as
// web/js/icon-picker.js does, keep the two in step.
package icons

//go:generate go run ../../cmd/icons

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"sync"

	"github.com/ysomad/gigafin/web"
)

// Default is shown for a category without an icon.
const Default = "category"

// Group is a group of the icons or of the emojis, named by Labels in the languages of
// the UI, "en" always.
type Group struct {
	Key    string            `json:"key"`
	Labels map[string]string `json:"labels"`
}

type icon struct {
	name     string
	parts    []string // the words of its name
	category []string // the words of the names of its group in all languages
	tags     []string
}

type data struct {
	icons       []icon
	byName      map[string]int
	groups      []Group
	emojis      map[string]bool // without U+FE0F, see HasEmoji
	emojiGroups []Group
}

// _load reads icons.json and emojis.json once an icon is first looked up, not as the
// app starts.
var _load = sync.OnceValue(load)

// _popular are shown before a search: the icons of common expenses and income.
var _popular = []string{
	"shopping-cart", "basket", "tools-kitchen-2", "coffee", "pizza", "glass-full",
	"car", "gas-station", "bus", "train", "plane", "brand-uber",
	"home", "bulb", "droplet", "flame", "wifi", "device-mobile",
	"first-aid-kit", "pill", "stethoscope", "dental", "heart", "barbell",
	"shirt", "shoe", "scissors", "gift", "baby-carriage", "paw",
	"school", "book", "movie", "music", "device-gamepad-2", "beach",
	"tool", "hammer", "device-laptop", "brand-netflix", "brand-spotify", "receipt",
	"cash", "credit-card", "building-bank", "coin", "pig-money", "briefcase",
	"chart-line", "receipt-tax", "users", "user", "heart-handshake", "category",
}

// load parses icons.json and emojis.json, which are embedded, so a failure is a build
// defect: the binary was built without make bundle.
func load() data {
	var icons struct {
		Groups []Group     `json:"groups"`
		Icons  [][3]string `json:"icons"`
	}
	var emojis struct {
		Groups []Group `json:"groups"`
		Emojis [][]any `json:"emojis"`
	}
	for name, v := range map[string]any{"icons.json": &icons, "emojis.json": &emojis} {
		b, err := web.FS.ReadFile("static/dist/icons/" + name)
		if err != nil {
			panic("read " + name + ", run make bundle before go build: " + err.Error())
		}
		if err := json.Unmarshal(b, v); err != nil {
			panic("parse " + name + ": " + err.Error())
		}
	}
	d := data{
		icons:       make([]icon, len(icons.Icons)),
		byName:      make(map[string]int, len(icons.Icons)),
		groups:      icons.Groups,
		emojis:      make(map[string]bool, len(emojis.Emojis)),
		emojiGroups: emojis.Groups,
	}
	category := make(map[string][]string, len(icons.Groups))
	for _, g := range icons.Groups {
		var names []string
		for _, l := range g.Labels {
			names = append(names, l)
		}
		category[g.Key] = words(strings.Join(names, " "))
	}
	for i, r := range icons.Icons {
		d.icons[i] = icon{
			name: r[0], parts: strings.Split(r[0], "-"), category: category[r[1]], tags: strings.Fields(r[2]),
		}
		d.byName[r[0]] = i
	}
	for _, e := range emojis.Emojis {
		s, ok := e[0].(string)
		if !ok {
			panic("parse emojis.json: an emoji is no string")
		}
		d.emojis[strings.ReplaceAll(s, "\uFE0F", "")] = true
	}
	return d
}

// words returns the words of s in lowercase with ё as е, as cmd/icons writes the tags.
func words(s string) []string {
	return strings.Fields(strings.ReplaceAll(strings.ToLower(s), "ё", "е"))
}

// Groups returns the groups of the icons in the order the icon picker shows them.
func Groups() []Group {
	return _load().groups
}

// EmojiGroups returns the groups of the emojis in the order of Unicode.
func EmojiGroups() []Group {
	return _load().emojiGroups
}

// Has reports whether name is a built-in icon.
func Has(name string) bool {
	_, ok := _load().byName[name]
	return ok
}

// HasEmoji reports whether s is an emoji of the icon picker, with or without its
// variation selectors U+FE0F.
func HasEmoji(s string) bool {
	return _load().emojis[strings.ReplaceAll(s, "\uFE0F", "")]
}

// Search returns up to limit icons matching every word of query, the best first: by
// name, then by tag, then by group, then by the stem of a russian word. An empty query
// returns the icons of common expenses and income.
func Search(query string, limit int) []string {
	ws := words(query)
	if len(ws) == 0 {
		return slices.Clone(_popular[:min(limit, len(_popular))])
	}
	type hit struct {
		name  string
		score int
	}
	var hits []hit
	for _, ic := range _load().icons {
		total := 0
		for _, w := range ws {
			s := score(ic, w)
			if s == 0 {
				total = 0
				break
			}
			total += s
		}
		if total > 0 {
			hits = append(hits, hit{ic.name, total})
		}
	}
	// the shorter name first among equal scores: "car" before "car-crash"
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return len(a.name) - len(b.name)
	})
	out := make([]string, 0, min(limit, len(hits)))
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.name)
	}
	return out
}

// score rates how well ic matches word w, 0 when it does not.
func score(ic icon, w string) int {
	switch {
	case ic.name == w:
		return 100
	case strings.HasPrefix(ic.name, w):
		return 60
	case slices.Contains(ic.parts, w):
		return 50
	case slices.Contains(ic.tags, w):
		return 40
	case strings.Contains(ic.name, w):
		return 30
	case slices.ContainsFunc(ic.tags, func(t string) bool { return strings.HasPrefix(t, w) }):
		return 20
	case slices.ContainsFunc(ic.category, func(c string) bool { return strings.HasPrefix(c, w) }):
		return 10
	}
	if st := stem(w); st != w && slices.ContainsFunc(ic.tags, func(t string) bool { return strings.HasPrefix(t, st) }) {
		return 5
	}
	return 0
}

// stem cuts the ending of a russian word, so "подарки" finds "подарок".
func stem(w string) string {
	r := []rune(w)
	if len(r) <= 4 || !strings.ContainsFunc(w, func(c rune) bool { return c >= 'а' && c <= 'я' }) {
		return w
	}
	return string(r[:max(4, len(r)-2)])
}
