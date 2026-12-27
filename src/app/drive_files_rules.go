//go:build drivetoolkit

package main

// The person's own rules for sorting loose files (rule 1011).

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const flMostRules = 20

// flSortRule sends the files it fits to a folder. Everything it names must
// fit, and one that names nothing takes every file that is left.
type flSortRule struct {
	Text string `json:"text,omitempty"` // as in spFilter
	Kind int    `json:"kind,omitempty"`
	Age  int    `json:"age,omitempty"`
	Size int    `json:"size,omitempty"` // an index of flSizes
	To   string `json:"to,omitempty"`   // a folder in the sorted one, or a full path

	id int // of the row in the window
}

var flSizes = []struct {
	Name     string
	From, To int64
}{{"Any size", 0, 0}, {"Under 1 MB", 0, growMiB}, {"Over 1 MB", growMiB, 0}, {"Over 100 MB", 100 * growMiB, 0}, {"Over 1 GB", growGiB, 0}}

func (r flSortRule) takes(i flItem, now time.Time) bool {
	if r.Size > 0 && r.Size < len(flSizes) {
		if s := flSizes[r.Size]; i.Bytes < s.From || s.To > 0 && i.Bytes >= s.To {
			return false
		}
	}
	f := spFilter{Text: r.Text, Kind: r.Kind, Age: r.Age}
	return f.takes(i, now)
}

// place gives the folder of a rule for files that are sorted in root.
func (r flSortRule) place(root string, g flGuard) (string, error) {
	to := strings.ReplaceAll(strings.TrimSpace(r.To), "/", `\`)
	full := len(to) > 2 && to[1:3] == `:\` && (to[0]|0x20 >= 'a' && to[0]|0x20 <= 'z')
	if strings.HasPrefix(to, `\`) {
		return "", errors.New("Name a folder, or choose one on a drive with a letter")
	}
	rest := to
	if full {
		rest = to[3:]
	}
	rest = strings.TrimSuffix(rest, `\`)
	if rest == "" && !full {
		return "", errors.New("Name a folder")
	}
	if rest != "" {
		for _, part := range strings.Split(rest, `\`) {
			if why := flBadName(part, true); why != "" {
				return "", fmt.Errorf("The folder %s cannot be used: %s", to, why)
			}
		}
	}
	if full {
		root = to[:3]
	}
	to = flJoin(root, rest)
	if why := g.loose(to); why != "" {
		return "", fmt.Errorf("The folder %s cannot be used: %s", to, why)
	}
	return to, nil
}

// flPlanRules puts the loose files of a folder where the first rule that fits
// sends them.
func flPlanRules(l flLook, g flGuard, rules []flSortRule, now time.Time) (flPlan, error) {
	p := flPlan{Do: flSort, Root: l.Root, Dest: l.Root, Took: make([]int, len(rules))}
	if why := g.loose(l.Root); why != "" {
		return p, fmt.Errorf("%s", why)
	}
	if flProgram(l.Items) {
		return p, fmt.Errorf(flHoldsProgram)
	}
	to := make([]string, len(rules))
	for n, r := range rules {
		if strings.TrimSpace(r.To) == "" {
			continue // not finished yet
		}
		var err error
		if to[n], err = r.place(l.Root, g); err != nil {
			return p, err
		}
	}
	taken := flTaken(l.Items)
	for _, i := range l.Items {
		if i.Dir || i.Hidden || i.folder() != "" {
			continue
		}
		n := 0
		for n < len(rules) && (to[n] == "" || !rules[n].takes(i, now)) {
			n++
		}
		if n == len(rules) {
			p.Rest++
			continue
		}
		if i.Why != "" {
			p.Skips = append(p.Skips, flSkip{i.Path, i.Why})
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(to[n], `\`), strings.TrimSuffix(l.Root, `\`)) {
			p.Took[n]++
			p.Skips = append(p.Skips, flSkip{i.Path, "Your rule leaves it here"})
			continue
		}
		if flInside(to[n], l.Root) {
			short, blocked := flShort(to[n], l.Root), ""
			for f := short; f != ""; f = (flItem{Path: f}).folder() {
				if taken[strings.ToLower(f)] == flIsFile {
					blocked = "There is a file named " + f
				}
			}
			if blocked == "" && taken[strings.ToLower(short+`\`+i.name())] != 0 {
				blocked = "There is already a file with this name in " + short
			}
			if blocked != "" {
				p.Skips = append(p.Skips, flSkip{i.Path, blocked})
				continue
			}
		}
		p.Took[n]++
		p.add(flStep{From: flJoin(l.Root, i.Path), To: flJoin(to[n], i.name()), Bytes: i.Bytes})
	}
	return p, nil
}

// away says whether a sorting sends something to another drive letter.
func (p *flPlan) away() bool {
	for _, s := range p.Steps {
		if p.Do == flSort && !strings.EqualFold(s.To[:1], p.Root[:1]) {
			return true
		}
	}
	return false
}

// flApart finds the steps of a sorting that go to another volume, by the
// folder they go to, and checks that there is room for them.
func flApart(d flDisk, p flPlan) (map[string]bool, int64, error) {
	apart, all := map[string]bool{}, int64(0)
	type place struct {
		at    string
		bytes int64
		files int
	}
	var places []*place
	of := map[string]*place{}
	for _, s := range p.Steps {
		dir := flParent(s.To)
		if _, known := apart[dir]; !known {
			if apart[dir] = !d.Together(p.Root, dir); apart[dir] {
				for _, one := range places {
					if d.Together(one.at, dir) {
						of[dir] = one
					}
				}
				if of[dir] == nil {
					of[dir] = &place{at: dir}
					places = append(places, of[dir])
				}
			}
		}
		if one := of[dir]; one != nil {
			one.bytes, one.files, all = one.bytes+s.Bytes, one.files+1, all+s.Bytes
		}
	}
	for _, one := range places {
		if err := flEnough(d, one.at, one.bytes, one.files, "Nothing was moved"); err != nil {
			return nil, 0, err
		}
	}
	return apart, all, nil
}
