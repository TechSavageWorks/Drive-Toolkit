//go:build drivetoolkit

package main

// Copy and sync folders on the Organize page (rule 1009).

import (
	"fmt"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

const flPrefPairs = "organizePairs"

type flSyncScreen struct {
	to    string
	how   int
	exact bool
	sure  bool // the person agreed that files are set aside
	done  bool // the news are about a sync that has ended
}

// flCards are the tools in the order of their cards.
var flCards = [flToolCount + 1]int{flMove, flSyncTo, flSort, flRename, flTwins, flEmpty}

const flSyncName = "Copy and sync folders"

func flToolName(do int) string {
	if do == flSyncTo {
		return flSyncName
	}
	return flToolNames[do]
}

func (s *mvScreen) syncOptions() []ui.Widget {
	h := &s.files
	k := &h.sync
	turn := ui.NewLinkButton("Swap the two", func() {
		h.root, k.to = k.to, h.root
		h.st = flStatus{}
		s.lookFiles()
	})
	turn.Tooltip = "Copy the other way around"
	out := []ui.Widget{s.syncPairs(),
		s.flPlace("From", h.root, "Choose the folder to copy", s.pickRoot),
		s.flPlace("To", k.to, "Choose the folder to copy into", func(p string) { k.to, h.st = p, flStatus{}; s.lookFiles() })}
	about := "Copies what is new or newer. Nothing is removed from the other folder."
	if k.how == flIdentical {
		about = `Also sets aside what is only in the other folder, in "` + flSyncAside + `" there.`
	}
	how := []ui.Widget{flSeg(flSyncNames, k.how, func(i int) { k.how = i; s.replan() }), mvText(about, 12.5, ui.WeightNormal, ui.ToneMuted)}
	exact := ui.NewCheckbox("Compare what is in the files too", k.exact, func(on bool) { k.exact = on; s.lookFiles() })
	exact.Tooltip = "Otherwise files with the same size and date count as the same. Reading everything takes longer."
	more := []ui.Widget{exact}
	if h.root != "" && k.to != "" {
		more = append(more, turn)
	}
	return append(out, s.flOption("How", how...), s.flOption("Compare", more...))
}

// syncPairs keeps pairs of folders for the next time.
func (s *mvScreen) syncPairs() ui.Widget {
	h := &s.files
	k := &h.sync
	var kept []flSync
	s.shell.Prefs.get(flPrefPairs, &kept)
	now, at := flSync{h.root, k.to, k.how}, -1
	options := []ui.Option{{Value: "", Text: "Saved pairs"}}
	for i, p := range kept {
		if strings.EqualFold(p.From, now.From) && strings.EqualFold(p.To, now.To) && p.How == now.How {
			at = i
		}
		options = append(options, ui.Option{Value: strconv.Itoa(i), Text: p.name() + ", " + strings.ToLower(flSyncNames[p.How%len(flSyncNames)])})
	}
	var row []ui.Widget
	if len(kept) > 0 {
		pick := ui.NewSelect(options, "", func(v string) {
			if i, err := strconv.Atoi(v); err == nil && i < len(kept) {
				h.root, k.to, k.how, h.st = kept[i].From, kept[i].To, kept[i].How%len(flSyncNames), flStatus{}
				s.lookFiles()
			}
		})
		pick.FixedW, pick.PageLook = 340, true
		row = append(row, pick)
	}
	if at >= 0 {
		row = append(row, ui.NewLinkButton("Remove this pair", func() { s.keepPref(flPrefPairs, append(kept[:at:at], kept[at+1:]...)) }))
	} else if now.From != "" && now.To != "" && len(kept) < flMostSaved {
		row = append(row, ui.NewLinkButton("Save this pair", func() { s.keepPref(flPrefPairs, append(kept, now)) }))
	}
	if len(row) == 0 {
		row = append(row, mvText("Choose two folders. You can save the pair for next time.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	return s.flOption("Pair", row...)
}

// syncNotes come above the list.
func (s *mvScreen) syncNotes() []ui.Widget {
	h := &s.files
	k := &h.sync
	fresh, changed, gone := h.plan.syncs()
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, hpNumber(int64(n))+" "+map[bool]string{true: one, false: many}[n == 1])
		}
	}
	add(fresh, "new file", "new files")
	add(changed, "changed file", "changed files")
	add(gone, "file is only in the other folder", "files are only in the other folder")
	add(len(h.plan.Folders), "new folder", "new folders")
	add(len(h.plan.Old), "folder is only in the other one", "folders are only in the other one")
	if len(parts) == 0 {
		return nil
	}
	out := []ui.Widget{ui.Notice("about", strings.Join(parts, ", ")+`. Every copy is read back and compared. What it replaces goes into "`+flSyncAside+`" in the other folder.`, ui.ToneMuted)}
	if n := gone + len(h.plan.Old); n > 0 {
		out = append(out, ui.NewCheckbox(fmt.Sprintf("Yes, take %s out of the other folder and set the files aside", spCount(int64(n), "item")), k.sure, func(on bool) {
			k.sure = on
			s.filesTotal()
			s.Relay()
		}))
	}
	return out
}

// syncBlocked says that the person has not agreed yet to what is taken out.
func (h *flScreen) syncBlocked() bool {
	_, _, gone := h.plan.without(h.off).syncs()
	return h.do == flSyncTo && gone+len(h.plan.Old) > 0 && !h.sync.sure
}

func flSyncDone(st flStatus) (string, ui.Tone) {
	switch {
	case !st.Checked:
		return "Finished. Every copy was read back and compared.", ui.ToneGood
	case st.Left > 0:
		return "Finished, but " + spCount(int64(st.Left), "file") + " changed or could not be copied meanwhile. Compare again to bring them over.", ui.ToneWarn
	}
	return "Finished. Both folders were compared again, and nothing is left to do.", ui.ToneGood
}
