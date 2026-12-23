// Package queue runs downloads: it keeps them across restarts, limits how many
// run, and turns the result into a library entry.
package queue

import (
	"vidkomora/internal/media"
	"vidkomora/internal/ytdlp"
)

// States of a job.
const (
	Queued        = "queued"
	Running       = "running"
	NeedsDecision = "needs_decision"
	Completed     = "completed"
	Failed        = "failed"
	Canceled      = "canceled"
)

// Stages of a running job.
const (
	StageAnalyzing   = "analyzing"
	StageDownloading = "downloading"
	StageProcessing  = "processing"
	StageWaiting     = "waiting_transcode"
	StageTranscoding = "transcoding"
	StageVerifying   = "verifying"
	StagePublishing  = "publishing"
)

// Request is what the user asked for. Option is set when the user chose from
// the list; otherwise the worker applies the rules below and never lowers the
// quality or converts without permission.
type Request struct {
	URL            string        `json:"url"`
	Profile        media.Profile `json:"profile"`
	Container      string        `json:"container,omitempty"`
	Height         int           `json:"height,omitempty"`
	AllowLower     bool          `json:"allow_lower,omitempty"`
	AllowTranscode bool          `json:"allow_transcode,omitempty"`
	Option         *media.Option `json:"option,omitempty"`
	Extras         ytdlp.Extras  `json:"extras"`
	CookieID       string        `json:"cookie_id,omitempty"`
	Template       string        `json:"template,omitempty"`
	Playlist       string        `json:"playlist,omitempty"`
	Index          int           `json:"index,omitempty"`
	ToDevice       bool          `json:"to_device,omitempty"` // for the browser, not for the library
}

// Info is the part of an analysis kept with a job.
type Info struct {
	Title    string  `json:"title"`
	Uploader string  `json:"uploader,omitempty"`
	VideoID  string  `json:"video_id,omitempty"`
	Site     string  `json:"site,omitempty"`
	Date     string  `json:"date,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Thumb    bool    `json:"thumbnail,omitempty"`
}

// InfoOf copies the needed fields.
func InfoOf(a *media.Analysis) Info {
	return Info{Title: a.Title, Uploader: a.Uploader, VideoID: a.VideoID, Site: a.Site, Date: a.UploadDate, Duration: a.Duration}
}

// Job is one queue entry.
type Job struct {
	ID          string       `json:"id"`
	UserID      int64        `json:"-"`
	State       string       `json:"state"`
	Position    int64        `json:"position"`
	CreatedAt   int64        `json:"created_at"`
	FinishedAt  int64        `json:"finished_at,omitempty"`
	Attempts    int          `json:"attempts"`
	Request     Request      `json:"request"`
	Info        Info         `json:"info"`
	ErrorCode   string       `json:"error_code,omitempty"`
	ErrorDetail string       `json:"error_detail,omitempty"`
	Mismatch    []string     `json:"mismatch,omitempty"`
	Probe       *media.Probe `json:"probe,omitempty"`
	MediaID     string       `json:"media_id,omitempty"`
	Progress    *Progress    `json:"progress,omitempty"`
	Files       []File       `json:"files,omitempty"`      // wait for the browser
	KeptSince   int64        `json:"kept_since,omitempty"` // finished or last read
	ExpiresAt   int64        `json:"expires_at,omitempty"` // calculated from the setting
	Expired     bool         `json:"expired,omitempty"`
	// Internal facts, saved but never sent to clients.
	Accepted bool   `json:"-"` // the user accepted a mismatch
	Claim    string `json:"-"` // name reserved in the library
	Size     int64  `json:"-"`
	Encoder  string `json:"-"`
	Ready    string `json:"-"` // checked file that waits for a decision
}

// Progress is live and not saved.
type Progress struct {
	Stage   string  `json:"stage"`
	Percent float64 `json:"percent"` // -1 unknown
	Speed   float64 `json:"speed,omitempty"`
	ETA     float64 `json:"eta,omitempty"`
}

type record struct { // the saved form
	Job
	Accepted bool   `json:"accepted,omitempty"`
	Claim    string `json:"claim,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Encoder  string `json:"encoder,omitempty"`
	Ready    string `json:"ready,omitempty"`
}

// Media is one library entry.
type Media struct {
	ID        string       `json:"id"`
	Title     string       `json:"title"`
	Uploader  string       `json:"uploader,omitempty"`
	Path      string       `json:"path"`
	Subtitles []string     `json:"subtitles"`
	Size      int64        `json:"size"`
	SourceURL string       `json:"source_url"`
	Site      string       `json:"site,omitempty"`
	Duration  float64      `json:"duration,omitempty"`
	Profile   string       `json:"profile"`
	Expected  media.Option `json:"expected"`
	Actual    media.Probe  `json:"actual"`
	Mismatch  []string     `json:"mismatch"`
	Encoder   string       `json:"encoder,omitempty"`
	Thumb     bool         `json:"thumbnail,omitempty"`
	CreatedAt int64        `json:"created_at"`
	Missing   bool         `json:"missing"`
}

// Event is sent to browsers.
type Event struct {
	Type string `json:"type"` // job, job_removed, media_added, media_removed
	Data any    `json:"data"`
}
