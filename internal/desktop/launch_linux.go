package desktop

import "os"

// launchToken takes the activation token out of the environment, so programs
// that Flow starts do not inherit it.
func launchToken() string {
	token := os.Getenv("XDG_ACTIVATION_TOKEN")
	os.Unsetenv("XDG_ACTIVATION_TOKEN")
	if !validToken(token) {
		return ""
	}
	return token
}
