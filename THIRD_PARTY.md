# Third-party software in the container image

VidKomora itself is licensed under AGPL-3.0-only. The image also contains
separate programs. VidKomora starts them as independent processes.

| Component | License | Source |
|---|---|---|
| ffmpeg and ffprobe (Debian package, built with `--enable-gpl`, x264 and x265) | GPL-2.0-or-later | Debian source package `ffmpeg` |
| yt-dlp, official Linux build | code: Unlicense; the combined binary: GPL-3.0-or-later | https://github.com/yt-dlp/yt-dlp |
| Deno | MIT | https://github.com/denoland/deno |
| tini | MIT | https://github.com/krallin/tini |
| Debian packages | see `/usr/share/doc/*/copyright` in the image | https://sources.debian.org |
| Onest font | OFL-1.1 | https://github.com/googlefonts/onest |

License texts are in `/usr/share/licenses/vidkomora` and `/usr/share/doc`.

## Source code of the GPL programs

Every GitHub release has the file `gpl-sources.tar`. It holds the Debian source
packages of ffmpeg, x264, x265, xvidcore, vid.stab and Rubber Band in the exact
versions of the image, the
source of the bundled yt-dlp and of mutagen, and a list of all Debian packages
(their sources are on https://snapshot.debian.org). `docker/gpl-sources.sh` makes
this archive. If you publish your own image, you have
to offer the same for your versions.

## Patents

H.264, HEVC and AAC may be covered by patents in some countries. A software
license does not grant patent rights. This is information, not legal advice.
