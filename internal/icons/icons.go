// Package icons finds the built-in category icons: the outline icons of Tabler 3.53.0
// (MIT license, https://tabler.io/icons) and the emojis, which the icon picker of the UI
// pages through and searches in english and russian here, on the server. cmd/icons
// writes them from web/icons to web/dist/icons, see make bundle: icons.json lists the
// icons, emojis.json the emojis and tabler-sprite.svg draws the icons. None of them is
// served, pages get the icons they show inline.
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
	group    string
	parts    []string // the words of its name
	category []string // the words of the names of its group in all languages
	tags     []string
}

// Emoji is an emoji of the icon picker, named by Labels in the languages of the UI.
type Emoji struct {
	Value  string
	Labels map[string]string
	group  string
	tags   []string
}

type data struct {
	icons       []icon // in the order of their groups, as the picker lists them
	byName      map[string]int
	groups      []Group
	emojis      []Emoji             // in the order of Unicode
	hasEmoji    map[string]struct{} // without U+FE0F, see HasEmoji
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
		b, err := web.FS.ReadFile("dist/icons/" + name)
		if err != nil {
			panic("read " + name + ", run make bundle before go build: " + err.Error())
		}
		if err := json.Unmarshal(b, v); err != nil {
			panic("parse " + name + ": " + err.Error())
		}
	}
	d := data{
		icons:       make([]icon, 0, len(icons.Icons)),
		byName:      make(map[string]int, len(icons.Icons)),
		groups:      icons.Groups,
		emojis:      make([]Emoji, 0, len(emojis.Emojis)),
		hasEmoji:    make(map[string]struct{}, len(emojis.Emojis)),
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
	for _, g := range icons.Groups {
		for _, r := range icons.Icons {
			if r[1] != g.Key {
				continue
			}
			d.byName[r[0]] = len(d.icons)
			d.icons = append(d.icons, icon{
				name: r[0], group: r[1], parts: strings.Split(r[0], "-"), category: category[r[1]],
				tags: strings.Fields(r[2]),
			})
		}
	}
	for _, e := range emojis.Emojis {
		value, ok1 := e[0].(string)
		group, ok2 := e[1].(string)
		names, ok3 := e[2].(map[string]any)
		tags, ok4 := e[3].(string)
		if len(e) != 4 || !ok1 || !ok2 || !ok3 || !ok4 {
			panic("parse emojis.json: an emoji is not [emoji, group, {lang: name}, words]")
		}
		labels := make(map[string]string, len(names))
		for lang, n := range names {
			labels[lang], _ = n.(string) //nolint:errcheck // a name is a string, cmd/icons writes it
		}
		d.emojis = append(d.emojis, Emoji{Value: value, Labels: labels, group: group, tags: strings.Fields(tags)})
		d.hasEmoji[strings.ReplaceAll(value, "\uFE0F", "")] = struct{}{}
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

func Has(name string) bool {
	_, ok := _load().byName[name]
	return ok
}

// HasEmoji reports whether s is an emoji of the icon picker, with or without its
// variation selectors U+FE0F.
func HasEmoji(s string) bool {
	_, ok := _load().hasEmoji[strings.ReplaceAll(s, "\uFE0F", "")]
	return ok
}

// _svg reads the sprite once an icon is first drawn, not as the app starts.
var _svg = sync.OnceValue(loadSVG)

// loadSVG maps the name of every icon of the sprite to the markup inside its
// <symbol>. The sprite is embedded, so a failure is a build defect, as in load.
func loadSVG() map[string]string {
	b, err := web.FS.ReadFile("dist/icons/tabler-sprite.svg")
	if err != nil {
		panic("read tabler-sprite.svg, run make bundle before go build: " + err.Error())
	}
	const open = `<symbol id="tabler-`
	s := string(b)
	m := make(map[string]string, strings.Count(s, open))
	for {
		_, after, ok := strings.Cut(s, open)
		if !ok {
			return m
		}
		name, rest, _ := strings.Cut(after, `"`)
		_, rest, _ = strings.Cut(rest, ">")
		body, rest, ok := strings.Cut(rest, "</symbol>")
		if !ok {
			panic("parse tabler-sprite.svg: symbol " + name + " is not closed")
		}
		m[name] = body
		s = rest
	}
}

// SVG returns the paths of icon name, drawn in a 24x24 viewBox with a 2 wide round
// stroke of currentColor and no fill, or "" for an unknown name.
func SVG(name string) string {
	return _svg()[name]
}

// Search returns up to limit icons matching every word of query, the best first: by
// name, then by tag, then by group, then by the stem of a russian word. An empty query
// returns the icons of common expenses and income.
func Search(query string, limit int) []string {
	ws := words(query)
	if len(ws) == 0 {
		return slices.Clone(_popular[:min(limit, len(_popular))])
	}
	names := rank(_load().icons, ws, score, func(ic icon) string { return ic.name })
	out := make([]string, 0, min(limit, len(names)))
	for _, ic := range names[:min(limit, len(names))] {
		out = append(out, ic.name)
	}
	return out
}

// Icons returns the page of the icon picker of up to limit icons from offset: those
// matching every word of query, the best first, as Search ranks them, or without
// one those of group, all of them without a group. more reports whether any follow.
func Icons(query, group string, offset, limit int) (names []string, more bool) {
	var found []icon
	if ws := words(query); len(ws) > 0 {
		found = rank(_load().icons, ws, score, func(ic icon) string { return ic.name })
	} else {
		found = inGroup(_load().icons, group, func(ic icon) string { return ic.group })
	}
	page, more := pageOf(found, offset, limit)
	names = make([]string, len(page))
	for i, ic := range page {
		names[i] = ic.name
	}
	return names, more
}

// Emojis returns the page of the icon picker of up to limit emojis from offset, as
// Icons does: by tag, then by the stem of a russian word.
func Emojis(query, group string, offset, limit int) (emojis []Emoji, more bool) {
	var found []Emoji
	if ws := words(query); len(ws) > 0 {
		found = rank(_load().emojis, ws, emojiScore, func(e Emoji) string { return e.Value })
	} else {
		found = inGroup(_load().emojis, group, func(e Emoji) string { return e.group })
	}
	return pageOf(found, offset, limit)
}

// rank returns the items matching every word of ws by their total score, the best first,
// the shorter key first among equal scores: "car" before "car-crash".
func rank[T any](items []T, ws []string, score func(T, string) int, key func(T) string) []T {
	type hit struct {
		item  T
		score int
	}
	var hits []hit
	for _, it := range items {
		total := 0
		for _, w := range ws {
			s := score(it, w)
			if s == 0 {
				total = 0
				break
			}
			total += s
		}
		if total > 0 {
			hits = append(hits, hit{it, total})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return len(key(a.item)) - len(key(b.item))
	})
	out := make([]T, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

// inGroup returns the items of group, all of them for an empty one.
func inGroup[T any](items []T, group string, of func(T) string) []T {
	if group == "" {
		return items
	}
	var out []T
	for _, it := range items {
		if of(it) == group {
			out = append(out, it)
		}
	}
	return out
}

func pageOf[T any](items []T, offset, limit int) (page []T, more bool) {
	offset = min(max(offset, 0), len(items))
	end := min(offset+limit, len(items))
	return items[offset:end], end < len(items)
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

// emojiScore rates how well e matches word w, 0 when it does not: the emoji itself, typed
// or pasted, then a tag.
func emojiScore(e Emoji, w string) int {
	switch {
	case strings.ReplaceAll(e.Value, "\uFE0F", "") == strings.ReplaceAll(w, "\uFE0F", ""):
		return 100
	case slices.Contains(e.tags, w):
		return 30
	case slices.ContainsFunc(e.tags, func(t string) bool { return strings.HasPrefix(t, w) }):
		return 10
	}
	if st := stem(w); st != w && slices.ContainsFunc(e.tags, func(t string) bool { return strings.HasPrefix(t, st) }) {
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
