// Package host picks the platform that swoop was built for.
package host

import (
	"swoop/internal/platform"
	"swoop/internal/platform/linux"
)

func Open() (platform.Platform, error) { return linux.Open() }

// Show opens a file in the user's program for it, without a desktop to work on.
func Show(file string) error { return new(linux.Linux).Show(file) }
