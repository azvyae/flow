package ui

import (
	"image"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"

	"github.com/azvyae/flow/internal/core"
)

// Setting up Spotify shows one step at a time, and each step moves on by
// itself as soon as it can: pasting the client ID opens the sign-in page, a
// downloaded Soloist is found and unpacked, a pasted key is saved.

type setupStep int

const (
	stepClient setupStep = iota // Flow has no client ID yet
	stepSignIn
	stepPlayer // the Spotify app or Soloist
	stepApp    // the app is chosen but not installed
	stepSoloist
	stepKey
	stepPair
	stepDone
)

func (s *spotifySetupState) step(st core.SpotifyStatus, chosen string) setupStep {
	signedIn := st.LoggedIn && !st.NeedsConsent
	switch {
	case st.Configured && !s.another && signedIn && (s.choosing || chosen == "" && !st.DeviceLoggedIn):
		return stepPlayer
	case st.Configured && !s.another && signedIn && st.Player == "app":
		if !st.AppFound {
			return stepApp
		}
		return stepDone
	case !st.Configured || s.another:
		return stepClient
	case !signedIn:
		return stepSignIn
	case !st.SoloistFound || st.SoloistExpiresAt > 0 && time.Now().UnixMilli() > st.SoloistExpiresAt:
		return stepSoloist
	case s.rekey || !st.SoloistRunning && !st.DeviceLoggedIn:
		return stepKey
	case !st.DeviceLoggedIn:
		return stepPair
	}
	return stepDone
}

var clientIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

const signInBusy = "Finish signing in on the page that opened in your browser."

func (u *UI) spotifySignIn() {
	u.spotifyWork(signInBusy, "", "", u.b.Spotify.Login, nil)
}

// configureSpotify changes the saved configuration and keeps the rest.
func (u *UI) configureSpotify(change func(*core.SpotifyConfig)) error {
	st := u.b.Spotify.Status()
	cfg := core.SpotifyConfig{ClientID: st.ClientID, SoloistPath: st.SoloistPath, DeviceName: st.DeviceName}
	change(&cfg)
	_, err := u.b.Spotify.Configure(cfg)
	return err
}

func (u *UI) spotifySetupView(gtx C, _ string) {
	size := gtx.Constraints.Max
	w := min(gtx.Dp(440), size.X-gtx.Dp(48))
	x := (size.X - w) / 2
	s := &u.spotifySetup
	u.scroll(gtx, "spotify/setup", image.Rectangle{Max: size}, s.height, func(gtx C, off int) {
		u.box(gtx, rect(x, -off, w, max(s.height, size.Y)), func(gtx C) {
			if h := u.drawSpotifySetup(gtx, w); h != s.height {
				s.height = h
				gtx.Execute(op.InvalidateCmd{})
			}
		})
	})
}

func (u *UI) drawSpotifySetup(gtx C, w int) int {
	s, st := &u.spotifySetup, u.spotify
	s.apiKey.Mask = '•'
	y := gtx.Dp(28)
	u.spotifyMark(gtx, "setup/mark", rect((w-gtx.Dp(102))/2, y, gtx.Dp(102), gtx.Dp(48)), spotifyHome)
	y += gtx.Dp(62)

	para := func(str string, c colorNRGBA) {
		y += u.paragraph(gtx, rect(0, y, w, 0), body, c, str, text.Middle) + gtx.Dp(8)
	}
	title := func(head, detail string) {
		y += u.paragraph(gtx, rect(0, y, w, 0), title1, u.th.text, head, text.Middle) + gtx.Dp(6)
		if detail != "" {
			para(detail, u.th.text2)
		}
		y += gtx.Dp(12)
	}
	free := s.busy == ""
	wide := func(id, label, icon string, kind buttonKind, enabled bool, do func()) {
		if u.button(gtx, id, rect(0, y, w, gtx.Dp(36)), label, icon, kind, enabled) {
			do()
		}
		y += gtx.Dp(46)
	}
	quiet := func(id, label string, do func()) {
		bw := u.buttonWidth(gtx, label, "")
		if u.button(gtx, id, rect((w-bw)/2, y, bw, gtx.Dp(28)), label, "", buttonPlain, true) {
			do()
		}
		y += gtx.Dp(34)
	}

	step := s.step(st, u.settings.SpotifyPlayer)
	switch step {
	case stepClient:
		title("Sign in with Spotify", "Spotify asks every person to connect Flow through a free app of their own. You do this once, in two steps.")
		u.setupNumber(gtx, &y, w, "1", "Create the app", "Give it any name. Under Redirect URIs, paste the address Flow copies for you, then save.")
		wide("setup/dashboard", "Copy Address and Open Spotify", "arrow-square-out", buttonNormal, free, func() {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(spotifyRedirect))})
			s.feedback, s.failure = "Copied "+spotifyRedirect, ""
			u.openExternal(spotifyDashboard + "/create")
		})
		y += gtx.Dp(6)
		u.setupNumber(gtx, &y, w, "2", "Paste its Client ID", "Sign-in opens right after.")
		u.field(gtx, rect(0, y, w, gtx.Dp(34)), &s.client, "Client ID", "")
		y += gtx.Dp(46)
		id := strings.ToLower(strings.TrimSpace(s.client.Text()))
		valid := clientIDPattern.MatchString(id)
		begin := func() {
			s.tried = id
			u.spotifyWork(signInBusy, "", "", func() error {
				if err := u.configureSpotify(func(c *core.SpotifyConfig) { c.ClientID = id }); err != nil {
					return err
				}
				u.post(func() { s.another = false })
				return u.b.Spotify.Login()
			}, nil)
		}
		if valid && free && s.tried != id {
			begin()
		}
		wide("setup/sign-in", "Sign In with Spotify", "", buttonProminent, valid && free, begin)
		if s.another {
			quiet("setup/keep", "Cancel", func() { s.another = false })
		}
	case stepSignIn:
		detail := "Your browser opens Spotify’s page. Agree there, and Flow does the rest."
		if st.NeedsConsent {
			detail = "To play through the Spotify app, Flow needs one more permission. Sign in once more."
		}
		title("Sign in with Spotify", detail)
		wide("setup/sign-in", "Sign In with Spotify", "", buttonProminent, free, u.spotifySignIn)
		if free {
			quiet("setup/another", "Use Another Client ID", func() {
				s.another, s.tried = true, st.ClientID
				s.client.SetText(st.ClientID)
			})
		}
	case stepPlayer:
		title("Who should play Spotify?", "You can change this at any time.")
		if u.setupChoice(gtx, &y, w, "setup/app", "monitor", "The Spotify app", "Best sound. You choose the quality and the downloads there, lossless included if your plan has it. Needs about 1 GB of memory.") {
			u.choosePlayer("app")
		}
		if u.setupChoice(gtx, &y, w, "setup/soloist", "speaker-hifi", "Soloist", "Lightest: about 35 MB of memory. Spotify currently limits it to 160 kbps, without downloads.") {
			u.choosePlayer("soloist")
		}
	case stepApp:
		title("Install the Spotify app", "Flow plays through it and stays your player. Install it, sign in there, and come back.")
		wide("setup/get-app", "Get Spotify", "arrow-square-out", buttonProminent, true, func() { u.openExternal("https://www.spotify.com/download/") })
		quiet("setup/change", "Choose Another Player", func() { s.choosing = true })
	case stepSoloist:
		u.lookForSoloist(gtx)
		title("Add Spotify’s player", spotifyAccount(st)+". You can browse now. To play, Flow needs Soloist, Spotify’s own player.")
		wide("setup/download", "Download Soloist", "arrow-square-out", buttonProminent, free, func() { u.openExternal(spotifyDownloads) })
		para("Choose the file for "+soloistBuild(u.b.Info)+". Flow finds it in your Downloads folder by itself.", u.th.text3)
		if free {
			quiet("setup/pick", "Choose File…", func() {
				u.spotifyWork("Choosing Soloist…", "", "", func() error {
					path, err := u.b.Spotify.PickSoloist()
					if err != nil || path == "" {
						return err
					}
					return u.configureSpotify(func(c *core.SpotifyConfig) { c.SoloistPath = path })
				}, nil)
			})
		}
	case stepKey:
		title("Unlock the player", "Soloist needs a key from your Spotify account. Create it, copy it, and paste it here.")
		wide("setup/key-dashboard", "Get the Key", "arrow-square-out", buttonNormal, free, func() { u.openExternal(spotifyDashboard + "/soloist") })
		u.field(gtx, rect(0, y, w, gtx.Dp(34)), &s.apiKey, "Soloist key", "lock-simple")
		y += gtx.Dp(46)
		wide("setup/save-key", "Continue", "", buttonProminent, free && strings.TrimSpace(s.apiKey.Text()) != "", func() {
			secret := strings.TrimSpace(s.apiKey.Text())
			s.apiKey = widget.Editor{Mask: '•'}
			u.spotifyWork("Starting the player…", "", "Soloist did not accept the key. Copy it again and retry.", func() error {
				if err := u.b.Spotify.SetupSoloistAPIKey(secret); err != nil {
					return err
				}
				u.b.Spotify.RetrySoloist()
				return nil
			}, func() { s.rekey = false })
		})
		if s.rekey {
			quiet("setup/keep-key", "Cancel", func() { s.rekey = false })
		}
	case stepPair:
		title("Choose Flow once", "Open Spotify on your phone or computer, tap the devices button, and choose “"+deviceName(st)+"”. Both must be on the same network.")
		u.icon(gtx, rect(0, y, w, gtx.Dp(56)), "broadcast", 44, u.th.text3)
		y += gtx.Dp(70)
		para("Waiting for Spotify…", u.th.text3)
		quiet("setup/rekey", "Change the Soloist Key", func() { s.rekey = true })
	case stepDone:
		title("Spotify is ready", spotifyAccount(st)+".")
		wide("setup/open", "Show My Library", "", buttonProminent, true, func() { u.goTo("spotify/albums", "") })
		if st.Player == "app" {
			para("The Spotify app plays. Choose quality and downloads there, under Settings and on each album or playlist.", u.th.text3)
		} else if st.SoloistExpiresAt > 0 {
			para("Soloist plays, at up to 160 kbps for now. It works until "+time.UnixMilli(st.SoloistExpiresAt).Format("January 2, 2006")+".", u.th.text3)
		}
		quiet("setup/change", "Change the Player", func() { s.choosing = true })
	}

	if st.LoggedIn && !u.spotifyCanPlay() {
		para("Playing music requires Spotify Premium.", u.th.caution)
	}
	if s.busy != "" {
		para(s.busy, u.th.text2)
		if s.busy == signInBusy && !s.cancelled {
			quiet("setup/cancel-login", "Cancel", func() {
				s.cancelled = true
				u.run(u.b.Spotify.Logout)
			})
		}
	} else if s.failure != "" {
		para(s.failure, u.th.danger)
	} else if s.feedback != "" {
		para(s.feedback, u.th.positive)
	} else if m := spotifyStatusMessage(st); m != "" && step != stepSoloist && step != stepClient && step != stepPlayer {
		para(m, u.th.caution)
	}
	if st.LoggedIn && free {
		quiet("setup/disconnect", "Sign Out", u.spotifyDisconnect)
	}
	y += gtx.Dp(6)
	para("Flow is free and not made by Spotify. Your sign-in stays in this computer’s keychain.", u.th.text3)
	bw := u.buttonWidth(gtx, "Privacy", "")
	if u.button(gtx, "setup/privacy-flow", rect((w-bw)/2, y, bw, gtx.Dp(28)), "Privacy", "", buttonPlain, true) {
		u.openExternal(flowRepo + "/blob/main/PRIVACY.md")
	}
	return y + gtx.Dp(44)
}

// choosePlayer saves who plays Spotify.
func (u *UI) choosePlayer(player string) {
	s := &u.spotifySetup
	s.choosing = false
	u.spotifyWork("Changing the player…", "", "", func() error {
		next := u.b.Settings.Get()
		next.SpotifyPlayer = player
		_, err := u.b.Settings.Update(next)
		return err
	}, nil)
}

// setupChoice is a large option with a sentence about what it means.
func (u *UI) setupChoice(gtx C, y *int, w int, id, icon, head, detail string) bool {
	x, pad := gtx.Dp(52), gtx.Dp(14)
	call, size := u.layoutText(gtx, w-x-pad, callout, u.th.text2, detail, textOpts{lines: -1})
	h := pad + gtx.Dp(22) + size.Y + pad
	t := u.pressable(gtx, id, rect(0, *y, w, h), head+". "+detail, true, func(gtx C, t touch) {
		all := image.Rectangle{Max: gtx.Constraints.Max}
		fillRound(gtx.Ops, u.th.control, all, gtx.Dp(radiusL))
		u.wash(gtx, t, gtx.Dp(radiusL), false)
		strokeRound(gtx.Ops, u.th.controlBorder, all, gtx.Dp(radiusL), float32(gtx.Metric.PxPerDp))
		u.icon(gtx, rect(0, 0, x, h), icon, 24, u.th.accentText)
		u.label(gtx, rect(x, pad, w-x-pad, gtx.Dp(20)), headline, u.th.text, head)
		defer op.Offset(image.Pt(x, pad+gtx.Dp(22))).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
	})
	*y += h + gtx.Dp(10)
	return t.clicked()
}

// setupNumber draws a numbered instruction.
func (u *UI) setupNumber(gtx C, y *int, w int, number, head, detail string) {
	d, x := gtx.Dp(24), gtx.Dp(36)
	dot := rect(0, *y, d, d)
	fillRound(gtx.Ops, u.th.accentSoft, dot, d)
	u.labelAligned(gtx, dot, captionB, u.th.accentText, number, text.Middle)
	u.label(gtx, rect(x, *y, w-x, d), headline, u.th.text, head)
	*y += d + gtx.Dp(2)
	*y += u.paragraph(gtx, rect(x, *y, w-x, 0), callout, u.th.text2, detail, text.Start) + gtx.Dp(12)
}

// lookForSoloist checks the Downloads folder every two seconds while the
// step is on screen.
func (u *UI) lookForSoloist(gtx C) {
	s := &u.spotifySetup
	next := s.looked.Add(2 * time.Second)
	if gtx.Now.Before(next) {
		gtx.Execute(op.InvalidateCmd{At: next})
		return
	}
	s.looked = gtx.Now
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(2 * time.Second)})
	if s.busy != "" || s.failure != "" {
		return
	}
	go func() {
		path, err := u.b.Spotify.FindSoloist()
		if err != nil {
			u.post(func() { s.failure = err.Error() })
			return
		}
		info, err := os.Stat(path)
		if err != nil {
			return // nothing there yet
		}
		stamp := path + info.ModTime().String()
		u.mu.Lock()
		seen := u.soloistSeen == stamp
		u.soloistSeen = stamp
		u.mu.Unlock()
		if seen { // an expired build that is still the newest one
			return
		}
		if err := u.configureSpotify(func(c *core.SpotifyConfig) { c.SoloistPath = path }); err != nil {
			u.post(func() { s.failure = err.Error() })
		}
	}()
}

func deviceName(st core.SpotifyStatus) string {
	if st.DeviceName != "" {
		return st.DeviceName
	}
	return "Flow"
}

// soloistBuild names the download as Spotify's page does.
func soloistBuild(i core.AppInfo) string {
	switch i.OS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	if i.Arch == "arm64" {
		return "Linux, AArch64"
	}
	return "Linux, x86_64"
}
