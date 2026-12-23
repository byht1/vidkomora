# Contributing

VidKomora is a shell around yt-dlp and ffmpeg. Problems of one site belong to
[yt-dlp](https://github.com/yt-dlp/yt-dlp/issues).

## Run it

You need Go (version in `go.mod`), Node.js 24 and, for the image, Docker.

```sh
cd web && npm ci && npm run build && cd ..   # the interface goes into the binary
go test ./...
cd web && npm test && npm run lint
cd e2e && npm ci && npx playwright install chromium && npm test
docker build -t vidkomora:local . && node docker/smoke.mjs vidkomora:local
```

The first three use fake `yt-dlp` and `ffmpeg` from `testdata/faketools`. The
last one uses the real programs and a local video site. No test opens a real site.

For work on the interface run the server, then `npm run dev` in `web`.

## Where things are

| Folder | What |
|---|---|
| `cmd/vidkomora` | start, privileges, command line |
| `internal/media` | qualities, profiles, copy or conversion, check of the result |
| `internal/ytdlp`, `internal/ffmpeg` | arguments and output of the programs |
| `internal/egress` | the only way to the network, blocks private addresses |
| `internal/queue` | states of a job, recovery |
| `internal/httpapi`, `api/openapi.yaml` | API; a test compares both |
| `internal/engine` | updates of yt-dlp |
| `web`, `e2e` | interface and browser tests |

## Rules

- yt-dlp gets an array of arguments, never a shell string. `--` stands before the link. Free arguments from users are not accepted.
- Quality never goes down silently.
- A new error code needs `error.*` and `help.*` texts in every language. A test checks this.
- Check yt-dlp options in its documentation, not from memory.

## Add a language

1. Copy `web/src/locales/en.json` and translate the values.
2. Add one line to `languages` in `web/src/i18n.tsx`.
3. Add the code to `locales` in `internal/httpapi/routes.go`.

## Add a migration

Add `internal/store/migrations/NNNN_name.sql`. Never change an old file.

## New versions of yt-dlp and Deno in the image

Change the version and the four SHA-256 values at the top of `Dockerfile`. Take
them from the release pages, and check the signature of yt-dlp.

## Release

1. Replace "Unreleased" in `CHANGELOG.md` with the date.
2. Push a tag such as `v0.1.0`. GitHub Actions tests, builds and publishes.

Contributions are accepted under AGPL-3.0-only.
