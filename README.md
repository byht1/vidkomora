# VidKomora

A self-hosted video downloader that is honest about quality. Paste a link, see
what the site really offers, choose where you will watch it, and get the file.
[Website](https://byht1.github.io/vidkomora/). It uses [yt-dlp](https://github.com/yt-dlp/yt-dlp) and [ffmpeg](https://ffmpeg.org).

![Choice of quality: each tile says whether the video is copied or converted, and the queue stays on the right](docs/images/choose.png)

- **Honest quality.** Every finished file is measured with ffprobe. If you asked for 2160p and got 720p, VidKomora says so and asks you what to do.
- **No surprise conversion.** Before the start you see whether the streams are copied or converted, and what you lose. Conversion starts only after you agree.
- **Device profiles.** Choose TV, iPhone, Archive or Audio only instead of codecs. You can make your own profiles and share them as JSON.
- **Clear errors.** You read what happened and what to do next, not raw program output.

Also: several links at once, several library files as one ZIP, playlists, subtitles, covers, chapters, file name templates, a library with
search, cookies.txt, an API with tokens, English and Ukrainian, light and dark themes.

<details><summary>Library, phone, light theme and settings</summary>

![Library](docs/images/library.png)
![Phone](docs/images/phone.png)
![Light theme](docs/images/choose-light.png)
![Settings](docs/images/settings.png)

</details>

## Install

You need Docker on a 64-bit Intel, AMD or ARM machine. 2 cores and 1 GB of
memory are enough for downloads without conversion.

```sh
docker run -d --name vidkomora --restart unless-stopped -p 8080:8080 -v vidkomora-config:/config -v vidkomora-downloads:/downloads -v vidkomora-tmp:/tmp-downloads ghcr.io/byht1/vidkomora:latest
```

1. Open `http://<address of the server>:8080`.
2. Run `docker logs vidkomora` and copy the value after `setup_code=`.
3. Enter the code, then create the administrator.

To keep the files in normal folders, use [compose.yaml](compose.yaml):
`docker compose up -d`. Set `PUID` and `PGID` to the owner of the folders
(`id -u`, `id -g`).

| Volume | What is inside |
|---|---|
| `/config` | database, settings, cookies, installed yt-dlp versions |
| `/downloads` | finished files only; each file appears complete |
| `/tmp-downloads` | parts of running downloads |

## Settings

Everything is in the interface. Environment variables are useful for automation.
The order is: **environment variable, then the interface, then the default**. A
value from a variable is locked in the interface.

| Variable | Default | Meaning |
|---|---|---|
| `PUID`, `PGID`, `UMASK` | `1000`, `1000`, `022` | owner and mode of files |
| `VIDKOMORA_BASE_PATH` | empty | for example `/downloader` |
| `VIDKOMORA_TRUSTED_PROXIES` | empty | addresses or networks of your reverse proxy, to limit login attempts by the real visitor |
| `VIDKOMORA_NO_LOGIN_NETWORKS` | empty | home networks that enter without a password, for example `192.168.1.0/24`, see below |
| `VIDKOMORA_MAX_DOWNLOADS` | `2` | downloads at the same time |
| `VIDKOMORA_MAX_TRANSCODES` | `1` | conversions at the same time |
| `VIDKOMORA_OUTPUT_TEMPLATE` | `{uploader}/{title} [{quality}]` | folder and file name |
| `VIDKOMORA_DEFAULT_PROFILE` | `tv` | profile chosen first |
| `VIDKOMORA_MAX_FILE_SIZE_MB` | `0` | largest file, 0 means no limit |
| `VIDKOMORA_MIN_FREE_SPACE_MB` | `1024` | free space that always stays |
| `VIDKOMORA_DEVICE_FILE_MINUTES` | `60` | how long a file of the button "Save" waits on the server for the browser |
| `VIDKOMORA_HARDWARE_ACCELERATION` | `true` | use a video card when it works |
| `VIDKOMORA_ENGINE_UPDATE_CHECK` | `true` | ask GitHub once a day for a new yt-dlp version |
| `VIDKOMORA_ALLOWED_PRIVATE_HOSTS` | empty | local addresses that links may open |
| `VIDKOMORA_LOG_LEVEL`, `VIDKOMORA_LOG_FORMAT` | `info`, `text` | `debug` and `json` are also possible |

**No password at home.** With `VIDKOMORA_NO_LOGIN_NETWORKS` everyone in these
networks gets full access, guests of your Wi-Fi too. All other visitors still
need the password. Only private networks are accepted, and the address in the
browser must be a private IP address, `localhost`, or a name that ends in
`.home`, `.lan`, `.local`, `.internal` or `.home.arpa`. Behind a reverse proxy,
set `VIDKOMORA_TRUSTED_PROXIES` to the exact address of the proxy, and let the
proxy send `X-Forwarded-For`. A browser that entered this way stays logged in for 30 days.

**Video card.** Add `--device /dev/dri` for Intel and AMD, or `--gpus all` with
the NVIDIA container toolkit. VidKomora tries each encoder at the start and uses the
processor when none works. The page Diagnostics shows the result.

## Reverse proxy

Use HTTPS when the page is open to the internet.

- [Caddy](examples/Caddyfile)
- [Nginx](examples/nginx.conf)
- [Traefik](examples/compose.traefik.yaml)

The proxy must pass the original `Host` header and must not buffer
`/api/v1/events`. For a base path, set `VIDKOMORA_BASE_PATH` and do not
remove the path in the proxy.

## Care

- **Update VidKomora:** `docker compose pull && docker compose up -d`. The database is copied before every migration.
- **Update yt-dlp:** Settings, yt-dlp, "Update yt-dlp". The signature and the checksum are checked, and you can go back.
- **Backup:** Settings, "Diagnostics and backup". Cookies and videos are not in the backup.
- **Restore:** stop the container, then run `docker run --rm -v vidkomora-config:/config -v "$PWD:/backup:ro" ghcr.io/byht1/vidkomora:latest restore /backup/<file>.zip`
- **Forgotten password:** `docker exec -i vidkomora vidkomora reset-password`, type the new password and press Enter.

## Problems

| What you see | What to do |
|---|---|
| Downloads from a site stopped working | Update yt-dlp in Settings. Sites change often. |
| "The site thinks this server is a robot" | Add cookies.txt in Settings and choose it next to the link. Servers in data centers meet this more often. |
| "No permission to write files" | Set `PUID` and `PGID` to the owner of the folders and recreate the container. |
| The 2160p file does not play on the TV | YouTube gives 2160p in VP9 or AV1. Older TVs cannot play them. Choose the row with conversion, or 1080p. |
| "Not enough memory for the conversion" | Conversion of 2160p needs about 3 GB. Choose a quality with copying. |
| Login fails behind a proxy with "The request came from another site" | Let the proxy pass the original `Host` header. |
| Progress does not move behind a proxy | Turn off buffering in the proxy. |
| "The link leads to a local network" | This is protection. Add the address to "Allowed local addresses" if you trust it. |

If this does not help, [open an issue](../../issues) with the report from
Diagnostics.

## API

The contract is in [api/openapi.yaml](api/openapi.yaml). Create a token in Settings.

```sh
curl -H "Authorization: Bearer vk_..." -H "Content-Type: application/json" \
  -d '{"url":"https://example.com/video","profile":"archive"}' http://localhost:8080/api/v1/jobs
```

## Your responsibility

You are responsible for the rights to the content you download and for following
the terms of the sites. VidKomora does not bypass DRM. It is made for private
use, not for a public service.

## License

[AGPL-3.0-only](LICENSE). The image also has ffmpeg, yt-dlp and Deno under their
own licenses, see [THIRD_PARTY.md](THIRD_PARTY.md). Security: [SECURITY.md](SECURITY.md).
Development: [CONTRIBUTING.md](CONTRIBUTING.md).
