//go:build portable

package main

import _ "embed"

// Local distribution only. Public release builds omit the portable tag.
//
//go:embed settings.json
var portableJSON []byte

func init() { embeddedSettings = portableJSON }
