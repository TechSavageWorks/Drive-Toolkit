//go:build drivetoolkit

package main

import (
	"fmt"
	"strconv"

	ui "serverinventory/src/app/nativeui"
)

const flPrefRules = "organizeRules"

// sortRules reads the saved rules once.
func (s *mvScreen) sortRules() {
	h := &s.files
	if h.rules != nil {
		return
	}
	h.rules = []flSortRule{}
	var kept []flSortRule
	s.shell.Prefs.get(flPrefRules, &kept)
	for _, r := range kept {
		if len(h.rules) < flMostRules && r.Kind >= 0 && r.Kind <= len(spKindNames) && r.Age >= 0 && r.Age <= len(spAges) && r.Size >= 0 && r.Size < len(flSizes) {
			h.lastID++
			r.id = h.lastID
			h.rules = append(h.rules, r)
		}
	}
}

// ruleOptions shows the rules in the order in which they are asked. Each
// change is kept at once.
func (s *mvScreen) ruleOptions() []ui.Widget {
	h := &s.files
	s.sortRules()
	keep := func() {
		if err := s.shell.Prefs.set(flPrefRules, h.rules); err != nil {
			s.tell("Your rules could not be saved: "+err.Error(), ui.ToneBad)
		}
		s.replan()
	}
	out := []ui.Widget{mvText("The first rule that fits a file decides. Your rules are kept for every folder, and nothing moves before you press Sort.", 12.5, ui.WeightNormal, ui.ToneMuted)}
	pick := func(names []string, at int, width float64, change func(int)) ui.Widget {
		var all []ui.Option
		for i, name := range names {
			all = append(all, ui.Option{Value: strconv.Itoa(i), Text: name})
		}
		w := ui.NewSelect(all, strconv.Itoa(at), func(v string) { i, _ := strconv.Atoi(v); change(i); keep() })
		w.FixedW, w.PageLook = width, true
		return w
	}
	kinds, ages, sizes := append([]string{"All kinds"}, spKindNames[:]...), []string{"Any age"}, []string{}
	for _, a := range spAges {
		ages = append(ages, a.Name)
	}
	for _, z := range flSizes {
		sizes = append(sizes, z.Name)
	}
	for n := range h.rules {
		n, id := n, h.rules[n].id
		now := h.rules[n]
		set := func(change func(*flSortRule)) {
			for i := range h.rules {
				if h.rules[i].id == id {
					change(&h.rules[i])
				}
			}
		}
		icon := func(path, name, label string, off bool, act func()) ui.Widget {
			b := ui.NewIconButton(name, label, func() { act(); keep() })
			b.Path, b.Size, b.Plain, b.Disabled = path, 26, true, off
			return b
		}
		word := func(t string) ui.Widget { return ui.Text(t, 12.5, ui.WeightNormal, ui.ToneMuted) }
		text := s.flText(fmt.Sprintf("rule %d", id), "Words, or *.pdf", now.Text, 160, func(v string) {
			if len(v) <= 300 {
				set(func(r *flSortRule) { r.Text = v })
				keep()
			}
		})
		to := s.flText(fmt.Sprintf("rule to %d", id), "A folder, as Invoices", now.To, 170, func(v string) {
			if len(v) <= 1000 {
				set(func(r *flSortRule) { r.To = v })
				keep()
			}
		})
		browse := ui.SecondaryButton("Browse…", "folder", func() {
			go func() {
				p, err := s.eng.PickFolder("Choose the folder for these files", h.root)
				s.Post(func() {
					if err != nil {
						s.tell(err.Error(), ui.ToneBad)
					} else if p != "" {
						to.SetValue(p)
						set(func(r *flSortRule) { r.To = p })
						keep()
					}
				})
			}()
		})
		took := ""
		if n < len(h.plan.Took) && h.planErr == "" {
			took = "  ·  " + spCount(int64(h.plan.Took[n]), "file")
		}
		title := ui.Text("Rule "+strconv.Itoa(n+1)+took, 12.5, ui.WeightSemibold, ui.ToneText)
		title.Grow, title.Shrink = 1, true
		row := ui.HBox(8, text,
			pick(kinds, now.Kind, 130, func(i int) { set(func(r *flSortRule) { r.Kind = i }) }),
			pick(ages, now.Age, 150, func(i int) { set(func(r *flSortRule) { r.Age = i }) }),
			pick(sizes, now.Size, 120, func(i int) { set(func(r *flSortRule) { r.Size = i }) }),
			word("go to"), to, browse)
		head := ui.HBox(2, title,
			icon("M6 15l6-6 6 6", "", "Ask this rule earlier", n == 0, func() { h.rules[n], h.rules[n-1] = h.rules[n-1], h.rules[n] }),
			icon("M6 9l6 6 6-6", "", "Ask this rule later", n == len(h.rules)-1, func() { h.rules[n], h.rules[n+1] = h.rules[n+1], h.rules[n] }),
			icon("", "close", "Remove this rule", false, func() { h.rules = append(h.rules[:n:n], h.rules[n+1:]...) }))
		row.Wrap = true
		out = append(out, ui.VBox(4, head, row))
	}
	add := ui.SecondaryButton("Add a rule", "", func() {
		h.lastID++
		h.rules = append(h.rules, flSortRule{id: h.lastID})
		keep()
	})
	add.Disabled = len(h.rules) >= flMostRules
	foot := ui.HBox(12, add)
	if h.plan.Rest > 0 && len(h.rules) > 0 {
		foot.Children = append(foot.Children, mvText(spCount(int64(h.plan.Rest), "file")+" that no rule fits: left where they are. A rule without words, kind, age or size takes them all.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	return append(out, foot)
}
