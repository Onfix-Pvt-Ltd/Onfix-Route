// Package ui embeds all dashboard assets. No development server is required.
package ui

import "embed"

//go:embed *.html *.css *.js *.svg
var Files embed.FS
