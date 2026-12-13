// Package script embeds the JavaScript injected into pages.
package script

import _ "embed"

// Core is a JS expression that installs the page API once and evaluates to it.
//
//go:embed tokk.js
var Core string

// Outline is a JS expression that evaluates to the page outline.
var Outline = Core + ".outline()"

// Text is a JS expression that evaluates to the page text blocks, with no refs.
var Text = Core + ".text({})"
