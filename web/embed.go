// Package web embeds the built interface.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
