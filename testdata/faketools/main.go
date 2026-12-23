// Command faketools stands in for yt-dlp, ffmpeg and ffprobe in tests. The
// behaviour depends on the program name and on words in the URL. A fake media
// file is a JSON document in the shape of ffprobe output.
package main

import (
	"encoding/json"
	"fmt"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	switch {
	case strings.HasPrefix(name, "yt-dlp"):
		ytdlp(os.Args[1:])
	case name == "ffprobe":
		b, err := os.ReadFile(os.Args[len(os.Args)-1])
		check(err)
		os.Stdout.Write(b)
	case name == "ffmpeg":
		ffmpeg(os.Args[1:])
	default: // hang: a grandchild that ignores its parent
		time.Sleep(time.Hour)
	}
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "ERROR: "+msg)
	os.Exit(1)
}

func value(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func has(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

type m = map[string]any

var formats = []m{
	{"format_id": "140", "ext": "m4a", "vcodec": "none", "acodec": "mp4a.40.2", "tbr": 128, "protocol": "https", "filesize": 2e6},
	{"format_id": "251", "ext": "webm", "vcodec": "none", "acodec": "opus", "tbr": 140, "protocol": "https", "filesize": 2e6},
	{"format_id": "137", "ext": "mp4", "vcodec": "avc1.64", "acodec": "none", "width": 1920, "height": 1080, "fps": 30, "tbr": 4000, "protocol": "https", "filesize": 5e7},
	{"format_id": "313", "ext": "webm", "vcodec": "vp9", "acodec": "none", "width": 3840, "height": 2160, "fps": 30, "tbr": 12000, "protocol": "https", "filesize": 15e7},
}

func ytdlp(args []string) {
	if has(args, "--version") {
		fmt.Println("2026.01.01")
		return
	}
	url := args[len(args)-1]
	for word, msg := range map[string]string{
		"/login": "[fake] x: Login required. Use --cookies", "/drm": "[fake] x: This video is DRM protected",
		"/private": "[fake] x: Private video", "/weird": "[fake] x: something nobody has seen " + url,
	} {
		if strings.Contains(url, word) {
			fail(msg)
		}
	}
	if has(args, "--dump-single-json") {
		if strings.Contains(url, "/analyze-hang") {
			time.Sleep(time.Hour)
		}
		info := m{"id": "id1", "title": "Тестове відео", "uploader": "Автор", "extractor_key": "Fake", "duration": 100,
			"upload_date": "20260102", "webpage_url": url, "formats": formats, "subtitles": m{"uk": []any{}, "en": []any{}}, "chapters": []any{m{}}}
		if u, err := neturl.Parse(url); err == nil && u.Query().Get("title") != "" { // for the README pictures
			info["title"], info["uploader"] = u.Query().Get("title"), "Blender Foundation"
			info["thumbnail"] = "http://127.0.0.1:18079/" + neturl.PathEscape(u.Query().Get("title"))
		}
		if strings.Contains(url, "/playlist") {
			var e []m
			for i := 1; i <= 3; i++ {
				e = append(e, m{"id": fmt.Sprint(i), "url": fmt.Sprintf("%s/item%d", strings.Replace(url, "/playlist", "/ok", 1), i), "title": fmt.Sprintf("Елемент %d", i)})
			}
			info = m{"_type": "playlist", "id": "pl", "title": "Список", "entries": e}
		}
		check(json.NewEncoder(os.Stdout).Encode(info))
		return
	}

	dir := strings.TrimPrefix(value(args, "--paths"), "home:")
	ids := strings.Split(value(args, "--format"), "+")
	if strings.Contains(url, "/gone") {
		fail("[fake] x: Requested format is not available. Use --list-formats for a list of available formats")
	}
	if strings.Contains(url, "/hang") {
		self, _ := os.Executable()
		c := exec.Command(self)
		c.Args[0] = "hang"
		check(c.Start())
		check(os.WriteFile(filepath.Join(dir, "child.pid"), []byte(fmt.Sprint(c.Process.Pid)), 0o644))
	}
	steps, delay := 4, 5*time.Millisecond
	if strings.Contains(url, "/slow") {
		steps, delay = 40, 100*time.Millisecond
	}
	var streams []m
	for _, id := range ids {
		var f m
		for _, x := range formats {
			if x["format_id"] == id {
				f = x
			}
		}
		if f == nil {
			fail("Requested format is not available")
		}
		part := filepath.Join(dir, "media.f"+id+".part")
		if _, err := os.Stat(part); err == nil {
			fmt.Println("[download] Resuming download at byte 1")
			check(os.WriteFile(filepath.Join(dir, "resumed"), nil, 0o644))
		}
		check(os.WriteFile(part, []byte("partial"), 0o644))
		for i := 1; i <= steps; i++ {
			fmt.Printf("VKP {\"status\":\"downloading\",\"filename\":\"%s\",\"downloaded_bytes\":%d,\"total_bytes\":%d,\"speed\":1000000,\"eta\":%d}\n", "f"+id, i*1000, steps*1000, steps-i)
			time.Sleep(delay)
			if strings.Contains(url, "/hang") && i == 2 {
				time.Sleep(time.Hour)
			}
		}
		check(os.Remove(part))
		if f["vcodec"] != "none" {
			w, h := f["width"], f["height"]
			if strings.Contains(url, "/lower") {
				w, h = 1280, 720
			}
			streams = append(streams, m{"codec_type": "video", "codec_name": map[string]string{"313": "vp9", "137": "h264"}[id], "width": w, "height": h, "avg_frame_rate": "30/1"})
		} else {
			streams = append(streams, m{"codec_type": "audio", "codec_name": map[string]string{"140": "aac", "251": "opus"}[id]})
		}
	}
	ext := value(args, "--merge-output-format")
	if has(args, "--extract-audio") {
		ext = value(args, "--audio-format")
		streams[0]["codec_name"] = map[string]string{"mp3": "mp3", "m4a": "aac", "opus": "opus", "flac": "flac"}[ext]
	}
	fmt.Println("VKS Merger started")
	b, _ := json.Marshal(m{"streams": streams, "format": m{"format_name": ext, "duration": "100"}})
	out := filepath.Join(dir, "media."+ext)
	check(os.WriteFile(out, b, 0o644))
	if has(args, "--convert-subs") {
		for _, l := range strings.Split(value(args, "--sub-langs"), ",") {
			check(os.WriteFile(filepath.Join(dir, "media."+l+".srt"), []byte("1\n"), 0o644))
		}
	}
	fmt.Println("VKF " + out)
}

func ffmpeg(args []string) {
	if has(args, "-version") {
		fmt.Println("ffmpeg version fake Copyright")
		return
	}
	if has(args, "lavfi") {
		os.Exit(1) // no hardware here
	}
	var doc struct {
		Streams []m `json:"streams"`
		Format  m   `json:"format"`
	}
	b, err := os.ReadFile(value(args, "-i"))
	check(err)
	check(json.Unmarshal(b, &doc))
	enc := map[string]string{"libx264": "h264", "libx265": "hevc", "libvpx-vp9": "vp9", "libsvtav1": "av1", "aac": "aac", "libopus": "opus"}
	for _, s := range doc.Streams {
		flag := "-c:a"
		if s["codec_type"] == "video" {
			flag = "-c:v"
		}
		if c := enc[value(args, flag)]; c != "" {
			s["codec_name"] = c
		}
	}
	for i := 1; i <= 4; i++ {
		fmt.Printf("out_time_us=%d\nspeed=2x\nprogress=continue\n", i*25_000_000)
		time.Sleep(20 * time.Millisecond)
	}
	b, _ = json.Marshal(doc)
	check(os.WriteFile(strings.TrimPrefix(args[len(args)-1], "file:"), b, 0o644))
}
