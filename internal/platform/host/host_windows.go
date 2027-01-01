// Package host picks the platform that swoop was built for.
package host

import (
	"swoop/internal/platform"
	"swoop/internal/platform/windows"
)

func Open() (platform.Platform, error) { return windows.Open() }
