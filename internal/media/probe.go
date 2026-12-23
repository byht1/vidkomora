package media

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"vidkomora/internal/apperr"
)

func sortStrings(s []string) { slices.Sort(s) }

// Probe is what the finished file really contains, according to ffprobe.
type Probe struct {
	Class     int     `json:"class"`
	Width     int     `json:"width,omitempty"`
	Height    int     `json:"height,omitempty"`
	FPS       float64 `json:"fps,omitempty"`
	HDR       string  `json:"hdr,omitempty"`
	VCodec    string  `json:"vcodec,omitempty"`
	ACodec    string  `json:"acodec,omitempty"`
	Container string  `json:"container"`
	Duration  float64 `json:"duration,omitempty"`
	Bitrate   int64   `json:"bitrate,omitempty"`
}

// ProbeArgs are the ffprobe arguments. The whitelist stops a hostile file from
// opening the network or other files.
func ProbeArgs(path string) []string {
	return []string{"-v", "error", "-protocol_whitelist", "file", "-print_format", "json", "-show_format", "-show_streams", "-i", path}
}

// ParseProbe reads ffprobe JSON.
func ParseProbe(data []byte) (*Probe, error) {
	var r struct {
		Streams []struct {
			Type          string `json:"codec_type"`
			Codec         string `json:"codec_name"`
			Width, Height int
			FPS           string            `json:"avg_frame_rate"`
			Transfer      string            `json:"color_transfer"`
			Disposition   map[string]int    `json:"disposition"`
			SideData      []json.RawMessage `json:"side_data_list"`
		}
		Format struct {
			Name     string `json:"format_name"`
			Duration string
			BitRate  string `json:"bit_rate"`
		}
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, apperr.New("probe_failed", err.Error())
	}
	p := &Probe{Container: r.Format.Name}
	p.Duration, _ = strconv.ParseFloat(r.Format.Duration, 64)
	p.Bitrate, _ = strconv.ParseInt(r.Format.BitRate, 10, 64)
	for _, s := range r.Streams {
		switch {
		case s.Type == "video" && s.Disposition["attached_pic"] == 0 && p.VCodec == "":
			p.VCodec, p.Width, p.Height, p.FPS = s.Codec, s.Width, s.Height, ratio(s.FPS)
			switch s.Transfer {
			case "smpte2084":
				p.HDR = "HDR10"
			case "arib-std-b67":
				p.HDR = "HLG"
			}
			for _, d := range s.SideData {
				if strings.Contains(string(d), "DOVI") {
					p.HDR = "DV"
				}
			}
			p.Class = Class(s.Width, s.Height)
		case s.Type == "audio" && p.ACodec == "":
			p.ACodec = s.Codec
		}
	}
	if p.VCodec == "" && p.ACodec == "" {
		return nil, apperr.New("probe_failed", "no media streams")
	}
	return p, nil
}

func ratio(s string) float64 {
	a, b, ok := strings.Cut(s, "/")
	n, _ := strconv.ParseFloat(a, 64)
	d, _ := strconv.ParseFloat(b, 64)
	if !ok || d == 0 {
		return 0
	}
	return math.Round(n/d*100) / 100
}

// Mismatch compares the promise with the file and names every difference.
func Mismatch(o *Option, p *Probe) []string {
	bad := []string{}
	if o.VideoID != "" && o.OutV != "" {
		if p.VCodec == "" {
			return append(bad, "no_video")
		}
		if o.Class > 0 && p.Class < o.Class {
			bad = append(bad, "resolution")
		} else if o.Width > 0 && min(p.Width, p.Height) < min(o.Width, o.Height)*98/100 {
			bad = append(bad, "resolution")
		}
		if o.OutV != "unknown" && p.VCodec != o.OutV {
			bad = append(bad, "video_codec")
		}
		// Sites round frame rates, and variable rate files average lower.
		if o.FPS > 0 && p.FPS > 0 && p.FPS < o.FPS*0.9 {
			bad = append(bad, "fps")
		}
		if o.HDR != "" && p.HDR == "" {
			bad = append(bad, "hdr")
		}
	}
	if o.OutA != "" {
		if p.ACodec == "" {
			if o.OutA != "unknown" {
				bad = append(bad, "no_audio")
			}
		} else if o.OutA != "unknown" && p.ACodec != o.OutA {
			bad = append(bad, "audio_codec")
		}
	}
	return bad
}
