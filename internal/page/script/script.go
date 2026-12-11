// Package script embeds the JavaScript injected into pages.
package script

import _ "embed"

// Outline is a JS expression that evaluates to the page outline array.
//
//go:embed outline.js
var Outline string
