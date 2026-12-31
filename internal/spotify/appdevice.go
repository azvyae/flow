package spotify

import (
	"strings"
	"unicode"
)

// pickDevice finds the Spotify app of this computer among the account's
// devices. The app names itself after the computer, but systems spell that
// name in more than one way ("Ann’s MacBook Pro", "Anns-MacBook-Pro.local").
// With alone, the only computer in the list is taken whatever its name.
func pickDevice(list []apiDevice, hostname string, alone bool) *apiDevice {
	host, _, _ := strings.Cut(hostname, ".")
	host = plainName(host)
	var only *apiDevice
	computers := 0
	for i := range list {
		d := &list[i]
		// The web player is a computer too, but a browser tab is not the app.
		if d.ID == "" || d.IsRestricted || !strings.EqualFold(d.Type, "computer") || strings.HasPrefix(d.Name, "Web Player") {
			continue
		}
		if name := plainName(d.Name); name != "" && name == host {
			return d
		}
		computers++
		only = d
	}
	if alone && computers == 1 {
		return only
	}
	return nil
}

func plainName(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
