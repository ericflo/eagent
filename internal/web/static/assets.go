// Package webstatic shares the actual local editor assets with portable pages.
package webstatic

import "embed"

// The page, its scripts and stylesheets, and the typefaces the local page
// sets them in (each under its own Open Font License, beside it). Portable
// pages inline style.css alone and fall back to the reader's own fonts.
//
//go:embed *.html *.js *.css fonts
var Files embed.FS
