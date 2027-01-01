// Package vscode holds the bridge extension, so that swoop can install it.
package vscode

import "embed"

//go:embed package.json extension.js dictate.js brainink.js
var Files embed.FS
