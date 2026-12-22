package install

import (
	_ "embed"
	"encoding/json"
)

// extension-ids.json is a copy of the one in testdata/protocol; a test compares them.
//
//go:embed extension-ids.json
var idsJSON []byte

// ExtensionIDs lists who may start the native host.
type ExtensionIDs struct {
	NativeHost string   `json:"native_host"`
	Firefox    []string `json:"firefox"`
	Chromium   []string `json:"chromium"`
}

// ManifestFile is the name of every host manifest.
const ManifestFile = "yggdrasil_host.json"

// IDs returns the built-in list.
func IDs() ExtensionIDs {
	var v ExtensionIDs
	if err := json.Unmarshal(idsJSON, &v); err != nil {
		panic("install: extension-ids.json: " + err.Error()) // caught by any test
	}
	return v
}
