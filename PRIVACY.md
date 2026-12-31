# Privacy in Swara

Swara has no account system, analytics backend or advertising. You can use your local library without connecting Spotify.

## Files on this computer

Swara indexes the folders you choose. Its SQLite database holds paths, tags, artwork references and playlists. Resized artwork is stored in the system cache. The application configuration directory holds the database, settings, window size, and, when Resume on Start is enabled, local queue IDs and the playback position. Disabling that option clears the saved queue on a normal exit. Swara does not upload your music library.

Playback details may appear in the operating system's media controls, including on a lock screen. Diagnostic output can contain paths and device names. Check logs before sharing them.

## Optional Spotify connection

Swara connects directly to Spotify. Signing in opens Spotify in your browser and uses a temporary loopback callback on this computer. Spotify receives your authorization, search terms, requests for library data, artwork requests and playback commands. Its [privacy policy](https://www.spotify.com/legal/privacy-policy/) applies.

Swara stores the developer client ID, Soloist path and device name in settings. It saves OAuth credentials in the operating system keychain. Soloist manages its own API key, device identity and login session. Swara keeps Spotify library results in memory and does not add Spotify tracks to its local database or saved queue.

## Disconnecting and deleting data

Disconnect in Swara to delete its OAuth token. You can also [revoke Spotify access](https://www.spotify.com/account/apps/). Disconnecting does not remove Soloist's own device session. See [Spotify setup](docs/spotify.md) for Soloist's data locations.

To remove local Swara data, quit the app and remove its `swara` configuration and cache folders. This deletes local playlists and settings. It leaves the original music folders alone.
