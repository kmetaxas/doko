// Package web embeds the Web UI assets so the Doko binary is self-contained.
//
// The embedded filesystem can be overridden at runtime by a trusted directory
// (see the server's web UI root override), so a disk location may replace the
// bundled UI without rebuilding.
package web

import "embed"

// Assets holds the Web UI templates and static files, rooted at web/static.
//
//go:embed static
var Assets embed.FS
