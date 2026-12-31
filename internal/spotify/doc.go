// Package spotify connects Swara to Spotify through official routes only:
// the Spotify Web API (browsing, with the user's own client ID and the
// Authorization Code with PKCE flow) and Spotify Soloist, Spotify's own
// headless player, which the user installs and which Swara runs as a child
// process and controls over its local WebSocket API.
//
// Nothing in this package ships a client ID, a secret or the Soloist binary,
// downloads Soloist, touches audio streams, or writes Spotify content to
// disk. The only thing stored is the user's own token, in the OS keychain.
// See docs/spotify.md for the protocol, the limits and the compliance notes.
package spotify
