# Build notes

## Vendor assets

Fonts and JS libraries are mirrored to local files at build time so the web UI never fetches from a CDN at
runtime. They aren't committed.

All fetches are pinned to immutable URLs so the fixed-output hashes never drift:

- Fonts: `scripts/fetch-vendor-fonts.sh` downloads only the exact versioned `fonts.gstatic.com` URLs listed in
  `scripts/vendor-fonts.list` (the `/s/<family>/v<NN>/` segment never changes once published) and installs the
  checked-in `scripts/google-fonts.css`, which is already rewritten to local file names. It no longer scrapes
  the unversioned `fonts.googleapis.com/css2` endpoint, which rolls forward whenever Google updates a font.
- JS: `scripts/fetch-vendor-js.mjs` fetches every esm.sh URL with `?pin=<ESM_BUILD>`, which resolves all range
  specifiers inside one fixed esm.sh build and redirects to exact-version URLs served as immutable.

- Nix: `vendorFonts` and `vendorJs` are fixed-output derivations. The sandbox allows network access for them
  since the output is verified against `outputHash`. To update one (e.g. after bumping a pinned URL or
  `ESM_BUILD`), set its `outputHash` to a wrong value, run `nix build`, and copy the "got:" hash back.
- Without Nix: `scripts/fetch-vendor-assets.sh`, which skips assets already present (delete the `vendor-*`
  directory to refetch).

## Go

- The repo is a Go workspace (root module + `realm/`). `go mod vendor` doesn't know about workspaces, so Nix
  vendors with `go work vendor`.
- Nix sets `internal/camera.ffmpegPath` to a store path so the package doesn't depend on a system ffmpeg.

## Android

- `-checklinkname=0`: `github.com/wlynxg/anet` uses `//go:linkname` into unexported `net` internals for
  cgo-free interface lookups on Android. Since Go 1.23 the linker validates these, and its reference no longer
  matches Go 1.26.
- Gradle: uses `android/gradlew` if present (`gradle wrapper` once to generate it), otherwise a system
  `gradle`.
- `network_security_config.xml` allows cleartext to `127.0.0.1`/`localhost` since the WebView loads the UI
  from the local Go server, which Android 9+ blocks by default.

## Dev scripts

`start-dev-desktop*.sh` unset GTK/GIO/locale variables leaked by the VS Code snap: they point at snap libs
whose libpthread is incompatible with the system glibc and crash the GTK binary.
