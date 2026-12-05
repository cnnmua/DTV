// Package tvbind is the gomobile-facing surface of the DTV TV bridge.
//
// Keep every exported signature to primitive types: gomobile generates Java
// bindings from this package and cannot expose arbitrary Go structs.
package tvbind

import (
	"errors"
	"sync"

	"dtv/internal/tvbridge"
)

var (
	mu     sync.Mutex
	bridge *tvbridge.Bridge
)

// SetEnv sets a process environment variable before Start. The Android shell
// uses it to point XDG_CONFIG_HOME / XDG_CACHE_HOME at its private files dir.
func SetEnv(key, value string) error {
	return tvbridge.SetEnv(key, value)
}

// SetAssetDir selects the directory that contains index.html and the rest of
// the TV web UI. Call it before Start.
func SetAssetDir(dir string) error {
	mu.Lock()
	defer mu.Unlock()
	b := ensure()
	return b.SetAssetDir(dir)
}

// Start launches the local API server. Pass 0 to let the OS pick a port, then
// read BoundPort. Passing 8787 is convenient for a fixed WebView URL.
func Start(port int64) (int64, error) {
	mu.Lock()
	defer mu.Unlock()
	if port < 0 || port > 65535 {
		return 0, errors.New("port out of range")
	}
	bound, err := ensure().Start(int(port))
	return int64(bound), err
}

// BoundPort returns the listening port, or 0 before Start.
func BoundPort() int64 {
	mu.Lock()
	defer mu.Unlock()
	if bridge == nil {
		return 0
	}
	return int64(bridge.BoundPort())
}

// Stop closes the API server and all danmaku subscriptions.
func Stop() error {
	mu.Lock()
	defer mu.Unlock()
	if bridge == nil {
		return nil
	}
	return bridge.Stop()
}

// Version returns the bridge protocol version.
func Version() string {
	return tvbridge.Version()
}

func ensure() *tvbridge.Bridge {
	if bridge == nil {
		bridge = tvbridge.New()
	}
	return bridge
}
