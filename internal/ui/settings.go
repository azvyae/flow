package ui

import (
	"cmp"
	"fmt"
	"image"
	"slices"
	"time"

	"gioui.org/text"

	"github.com/azvyae/flow/internal/core"
)

const flowRepo = "https://github.com/azvyae/flow"
const exclusiveHelp = "Gives Flow sole use of the device so other apps cannot change the audio."

var settingsTabs = []struct{ id, name, icon string }{
	{"general", "General", "gear-six"},
	{"library", "Library", "folder"},
	{"playback", "Playback", "speaker-hifi"},
	{"sound", "Sound", "sliders-horizontal"},
	{"spotify", "Spotify", "plugs-connected"},
	{"about", "About", "info"},
}

func (u *UI) openSettings(tab string) {
	if tab == "" {
		tab = cmp.Or(u.settingsTab, "general")
	}
	sheet := &dialog{id: "settings", width: 620, height: 500}
	u.settingsTab = tab
	sheet.draw = func(gtx C, w int) int {
		h := gtx.Constraints.Max.Y
		x, top := gtx.Dp(24), gtx.Dp(84)
		tabWidth := min(gtx.Dp(84), (w-gtx.Dp(76))/len(settingsTabs))
		start := (w - tabWidth*len(settingsTabs)) / 2
		for i, item := range settingsTabs {
			active := item.id == u.settingsTab
			r := rect(start+i*tabWidth, gtx.Dp(10), tabWidth-gtx.Dp(4), gtx.Dp(60))
			if u.pressable(gtx, "settings/tab/"+item.id, r, item.name, true, func(gtx C, t touch) {
				u.wash(gtx, t, gtx.Dp(radiusM), active)
				c := u.th.text2
				if active {
					c = u.th.accentText
				}
				u.icon(gtx, rect(0, gtx.Dp(7), r.Dx(), gtx.Dp(25)), item.icon, 22, c)
				u.labelAligned(gtx, rect(0, gtx.Dp(32), r.Dx(), gtx.Dp(20)), captionB, c, item.name, text.Middle)
			}).clicked() {
				u.settingsTab = item.id
			}
		}
		if u.iconButton(gtx, "settings/close", rect(w-gtx.Dp(38), gtx.Dp(10), gtx.Dp(28), gtx.Dp(28)), "x", 14, "Close Settings", true, false) {
			u.dialog, u.pop = nil, nil
		}
		fillRect(gtx.Ops, u.th.separator, rect(0, gtx.Dp(79), w, gtx.Dp(1)))
		name := "Settings"
		for _, item := range settingsTabs {
			if item.id == u.settingsTab {
				name = item.name + " Settings"
				break
			}
		}
		sheet.title = name
		pane := rect(x, top, w-2*x, h-top-gtx.Dp(16))
		switch u.settingsTab {
		case "library":
			u.settingsLibrary(gtx, pane)
		case "playback":
			u.box(gtx, pane, u.settingsPlayback)
		case "sound":
			u.box(gtx, pane, u.settingsSound)
		case "spotify":
			u.box(gtx, pane, u.settingsSpotify)
		case "about":
			u.box(gtx, pane, u.settingsAbout)
		default:
			u.box(gtx, pane, u.settingsGeneral)
		}
		return h
	}
	sheet.title = "Settings"
	u.openDialog(sheet)
}

// changeSettings reads the latest settings in the worker before changing one field.
func (u *UI) changeSettings(edit func(*core.Settings)) {
	u.writeOutput(func() error {
		next := u.b.Settings.Get()
		edit(&next)
		_, err := u.b.Settings.Update(next)
		return err
	})
}

func (u *UI) settingRow(gtx C, y, w, control int, name, help string) int {
	u.label(gtx, rect(0, y+gtx.Dp(7), w-control-gtx.Dp(12), gtx.Dp(23)), headline, u.th.text, name)
	bottom := y + gtx.Dp(31)
	if help != "" {
		bottom += u.paragraph(gtx, rect(0, bottom, w-control-gtx.Dp(12), 0), callout, u.th.text2, help, text.Start)
	}
	bottom = max(y+gtx.Dp(51), bottom+gtx.Dp(12))
	fillRect(gtx.Ops, u.th.separator, rect(0, bottom, w, gtx.Dp(1)))
	return bottom + gtx.Dp(5)
}

func (u *UI) settingSwitch(gtx C, y, w int, id, name, help string, on bool, edit func(*core.Settings, bool)) int {
	if v, changed := u.toggle(gtx, id, image.Pt(w-gtx.Dp(36), y+gtx.Dp(9)), name, on, !u.outputBusy); changed {
		u.changeSettings(func(s *core.Settings) { edit(s, v) })
	}
	return u.settingRow(gtx, y, w, gtx.Dp(36), name, help)
}

func (u *UI) settingsGeneral(gtx C) {
	w := gtx.Constraints.Max.X
	y := u.settingRow(gtx, 0, w, gtx.Dp(244), "Appearance", "Automatic follows the system setting.")
	values := []string{"auto", "light", "dark"}
	sel := max(0, slices.Index(values, u.settings.Appearance))
	if i, changed := u.segmented(gtx, "settings/appearance", rect(w-gtx.Dp(240), gtx.Dp(8), gtx.Dp(240), gtx.Dp(27)), []string{"Automatic", "Light", "Dark"}, sel); changed {
		u.changeSettings(func(s *core.Settings) { s.Appearance = values[i] })
	}
	y = u.settingSwitch(gtx, y, w, "settings/tray", "Keep playing in the tray when the window closes", "", u.settings.CloseToTray, func(s *core.Settings, v bool) { s.CloseToTray = v })
	y = u.settingSwitch(gtx, y, w, "settings/resume", "Resume on Start", "Restores the last local track and queue, paused where you left them.", u.settings.ResumeOnStart, func(s *core.Settings, v bool) { s.ResumeOnStart = v })
	if u.b.IsDefault == nil {
		return
	}
	if u.isDefault == 0 {
		u.isDefault = 1
		u.run(func() error {
			on, err := u.b.IsDefault()
			if err == nil && on {
				u.post(func() { u.isDefault = 2 })
			}
			return nil // asking is optional; the button below still works
		})
	}
	label := "Make Default"
	if u.isDefault == 2 {
		label = "Flow Is Default"
	}
	bw := u.buttonWidth(gtx, label, "")
	if u.button(gtx, "settings/default", rect(w-bw, y+gtx.Dp(8), bw, gtx.Dp(28)), label, "", buttonNormal, u.isDefault != 2) {
		u.run(func() error {
			if err := u.b.MakeDefault(); err != nil {
				return err
			}
			u.post(func() { u.isDefault = 0 }) // ask again: Windows lets the user decide
			return nil
		})
	}
	u.settingRow(gtx, y, w, bw, "Default Audio Player", "Opens your music files in Flow.")
}

func (u *UI) settingsLibrary(gtx C, pane image.Rectangle) {
	line := gtx.Dp(46)
	height := gtx.Dp(258) + line*max(1, len(u.folders))
	if u.scan.Running {
		height += gtx.Dp(67)
	}
	u.scroll(gtx, "settings/folders", pane, height, func(gtx C, off int) {
		w := gtx.Constraints.Max.X - gtx.Dp(8)
		y := -off
		u.label(gtx, rect(0, y, w, gtx.Dp(32)), title3, u.th.text, "Music Folders")
		y += gtx.Dp(34)
		if len(u.folders) == 0 {
			u.paragraph(gtx, rect(0, y, w, 0), body, u.th.text2, "No folders yet. Add the folder that holds your music. Flow reads your files and leaves them as they are.", text.Start)
			y += line
		}
		for _, folder := range u.folders {
			icon, detail := "folder", count(folder.TrackCount, "track")
			if folder.LastScanAt > 0 {
				detail += " · Scanned " + time.UnixMilli(folder.LastScanAt).Format("Jan 2, 2006 · 15:04")
			}
			if folder.Missing {
				icon, detail = "warning", "Folder unavailable. Reconnect the drive or remove the folder."
			}
			bw := u.buttonWidth(gtx, "Remove", "")
			u.icon(gtx, rect(0, y, gtx.Dp(28), line), icon, 18, u.th.text2)
			r := rect(gtx.Dp(36), y+gtx.Dp(3), w-bw-gtx.Dp(52), gtx.Dp(20))
			u.label(gtx, r, headline, u.th.text, folder.Path)
			u.tip(gtx, "settings/folder/"+folder.Path, r, folder.Path)
			u.label(gtx, r.Add(image.Pt(0, gtx.Dp(19))), callout, u.th.text2, detail)
			if u.button(gtx, "settings/remove/"+folder.Path, rect(w-bw, y+gtx.Dp(8), bw, gtx.Dp(28)), "Remove", "", buttonNormal, !u.folderBusy) {
				u.folderWork(func() error { return u.b.Library.RemoveFolder(folder.Path) })
			}
			y += line
			fillRect(gtx.Ops, u.th.separator, rect(0, y-gtx.Dp(1), w, gtx.Dp(1)))
		}
		y += gtx.Dp(12)
		x := u.settingsButton(gtx, 0, y, "settings/add-folder", "Add Folder…", "plus", !u.folderBusy, func() {
			u.folderWork(func() error { _, err := u.b.Library.AddFolder(); return err })
		})
		u.settingsButton(gtx, x, y, "settings/rescan", "Rescan", "arrows-clockwise", !u.scan.Running && !u.folderBusy && len(u.folders) > 0, func() {
			u.folderWork(func() error { u.b.Library.Rescan(); return nil })
		})
		y += gtx.Dp(40)
		if s := u.scan; s.Running {
			progress := 0.0
			if s.Total > 0 {
				progress = min(1, max(0, float64(s.Done)/float64(s.Total)))
			}
			u.label(gtx, rect(0, y, w, gtx.Dp(22)), body, u.th.text, fmt.Sprintf("Scanning %s of %s files · %.0f%%", thousands(s.Done), thousands(s.Total), progress*100))
			fillRound(gtx.Ops, u.th.track, rect(0, y+gtx.Dp(27), w, gtx.Dp(5)), gtx.Dp(3))
			fillRound(gtx.Ops, u.th.accent, rect(0, y+gtx.Dp(27), int(float64(w)*progress), gtx.Dp(5)), gtx.Dp(3))
			r := rect(0, y+gtx.Dp(36), w, gtx.Dp(24))
			u.label(gtx, r, callout, u.th.text2, s.Current)
			u.tip(gtx, "settings/scan/file", r, s.Current)
			y += gtx.Dp(67)
		}
		u.label(gtx, rect(0, y, w, gtx.Dp(30)), title3, u.th.text, "In the Library")
		y += gtx.Dp(32)
		s := u.stats
		duration := "0 min"
		if s.DurationMs > 0 {
			duration = total(s.DurationMs)
		}
		for _, stat := range []struct{ name, value string }{
			{"Tracks", thousands(s.Tracks)}, {"Lossless", thousands(s.LosslessTracks)},
			{"Albums", thousands(s.Albums)}, {"Artists", thousands(s.Artists)},
			{"Playing time", duration}, {"Size on disk", libraryBytes(s.SizeBytes)},
		} {
			r := rect(0, y, w, gtx.Dp(22))
			u.label(gtx, r, body, u.th.text2, stat.name)
			u.labelAligned(gtx, r, body, u.th.text, stat.value, text.End)
			y += r.Dy()
		}
	})
}

func libraryBytes(n int64) string {
	value := float64(n)
	for _, unit := range []string{"B", "KB", "MB", "GB", "TB", "PB"} {
		if value < 1024 || unit == "PB" {
			if unit == "B" {
				return fmt.Sprintf("%d B", n)
			}
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return ""
}

func (u *UI) folderWork(f func() error) {
	u.folderBusy = true
	u.run(func() error {
		err := f()
		u.post(func() { u.folderBusy = false })
		return err
	})
}

func (u *UI) settingsPlayback(gtx C) {
	w := gtx.Constraints.Max.X
	y := u.settingRow(gtx, 0, w, gtx.Dp(218), "Output Device", "System Default follows the device in the system’s sound settings.")
	name := "System Default"
	if u.settings.OutputDeviceID != "" {
		name = "Unavailable device"
		for _, d := range u.devices {
			if d.ID == u.settings.OutputDeviceID {
				name = d.Name
				break
			}
		}
	}
	r := rect(w-gtx.Dp(210), gtx.Dp(7), gtx.Dp(210), gtx.Dp(28))
	if u.button(gtx, "settings/device", r, name, "caret-down", buttonNormal, !u.outputBusy) {
		u.openOutput(r)
	}
	y = u.settingSwitch(gtx, y, w, "settings/exclusive", "Exclusive Mode", exclusiveHelp, u.settings.Exclusive, func(s *core.Settings, v bool) { s.Exclusive = v })
	u.settingSwitch(gtx, y, w, "settings/normalization", "Spotify Loudness Normalization", "Adjusts Spotify playback so quieter and louder tracks play at a similar level.", u.settings.Normalization, func(s *core.Settings, v bool) { s.Normalization = v })
}

func (u *UI) settingsSpotify(gtx C) {
	w := gtx.Constraints.Max.X
	name := spotifyAccount(u.spotify)
	u.label(gtx, rect(0, 0, w-gtx.Dp(112), gtx.Dp(46)), title2, u.th.text, name)
	u.spotifyMark(gtx, "settings/spotify/mark", rect(w-gtx.Dp(104), 0, gtx.Dp(104), gtx.Dp(46)), spotifyHome)
	y := gtx.Dp(48)
	y += u.paragraph(gtx, rect(0, y, w, 0), body, u.th.text2, "Spotify’s own player, Soloist, plays the music. Spotify currently limits it to 160 kbps.", text.Start) + gtx.Dp(10)
	if message := spotifyStatusMessage(u.spotify); message != "" {
		y += u.paragraph(gtx, rect(0, y, w, 0), callout, u.th.caution, message, text.Start) + gtx.Dp(10)
	}
	if message := cmp.Or(u.spotifySetup.failure, u.spotifySetup.busy, u.spotifySetup.feedback); message != "" {
		y += u.paragraph(gtx, rect(0, y, w, 0), callout, u.th.text2, message, text.Start) + gtx.Dp(10)
	}
	x := u.settingsButton(gtx, 0, y, "settings/spotify-setup", "Open Spotify Setup", "", true, func() {
		u.dialog = nil
		u.goTo("spotify/setup", "")
	})
	if u.spotify.LoggedIn {
		u.settingsButton(gtx, x, y, "settings/spotify-logout", "Disconnect", "", u.spotifySetup.busy == "", u.spotifyDisconnect)
	}
}

func (u *UI) settingsAbout(gtx C) {
	w := gtx.Constraints.Max.X
	i := u.b.Info
	version := "Version " + cmp.Or(i.Version, "Unavailable")
	if i.Commit != "" {
		version += " (" + i.Commit + ")"
	}
	u.label(gtx, rect(0, gtx.Dp(8), w, gtx.Dp(33)), title1, u.th.text, "Flow")
	u.label(gtx, rect(0, gtx.Dp(42), w, gtx.Dp(26)), callout, u.th.text2, join(" · ", version, join("/", i.OS, i.Arch)))
	y := gtx.Dp(78)
	for _, line := range []string{
		"A music player for local lossless files and Spotify that shows how audio reaches your device.",
		"Open source under the MIT licence. Icons by Phosphor Icons (MIT).",
		"Flow is not affiliated with Spotify.",
	} {
		y += u.paragraph(gtx, rect(0, y, w, 0), body, u.th.text2, line, text.Start) + gtx.Dp(10)
	}
	x := 0
	for _, link := range []struct{ label, path string }{
		{"Source Code", ""}, {"Licence", "/blob/main/LICENSE"},
		{"Report a Problem", "/issues"}, {"Third-Party Notices", "/blob/main/THIRD_PARTY_NOTICES.txt"},
	} {
		if x+u.buttonWidth(gtx, link.label, "arrow-square-out") > w {
			x, y = 0, y+gtx.Dp(36)
		}
		x = u.settingsButton(gtx, x, y, "about/"+link.label, link.label, "arrow-square-out", true, func() { u.openExternal(flowRepo + link.path) })
	}
}

func (u *UI) settingsButton(gtx C, x, y int, id, title, icon string, enabled bool, action func()) int {
	w := u.buttonWidth(gtx, title, icon)
	if u.button(gtx, id, rect(x, y, w, gtx.Dp(28)), title, icon, buttonNormal, enabled) {
		action()
	}
	return x + w + gtx.Dp(8)
}
