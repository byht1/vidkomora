#!/bin/sh
# Collects the source code of the GPL programs of an image.
# Usage: docker/gpl-sources.sh <image> <new-empty-folder>
set -eu
image=$1 out=$2
mkdir -p "$out"
docker run --rm -i --entrypoint sh -v "$out:/out" "$image" -s <<'EOS'
set -eu
export DEBIAN_FRONTEND=noninteractive
dpkg-query -W -f '${source:Package} ${source:Version} ${binary:Package}\n' | sort > /out/debian-packages.txt
sed -i 's/^Types: deb$/Types: deb deb-src/' /etc/apt/sources.list.d/debian.sources
apt-get update -qq
apt-get install -y -qq --no-install-recommends curl dpkg-dev > /dev/null 2>&1
cd /tmp
awk '$1 ~ /^(ffmpeg|x264|x265|xvidcore|libvidstab|rubberband)$/ {print $1"="$2}' /out/debian-packages.txt | sort -u |
  xargs apt-get source -qq --download-only
mv ./*.dsc ./*.tar.* /out/
v=$(cat /opt/yt-dlp/VERSION)
curl -fsSL --retry 3 -o "/out/yt-dlp-$v.tar.gz" "https://github.com/yt-dlp/yt-dlp/releases/download/$v/yt-dlp.tar.gz"
# mutagen is the GPL library inside the yt-dlp build; its lock file has the exact version.
curl -fsSL --retry 3 "https://raw.githubusercontent.com/yt-dlp/yt-dlp/$v/uv.lock" | sed -n '/^name = "mutagen"/,/^sdist/p' |
  sed -n 's/^sdist = { url = "\([^"]*\)", hash = "sha256:\([0-9a-f]*\)".*/\1 \2/p' > /tmp/mutagen
read -r url sum < /tmp/mutagen
f=/out/${url##*/}
curl -fsSL --retry 3 -o "$f" "$url"
echo "$sum  $f" | sha256sum -c --quiet
chmod -R a+rwX /out
EOS
ls -l "$out"
