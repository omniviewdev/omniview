//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego))

package consent

import "os"

func removeProfile(profile string) {
	_ = os.RemoveAll(profile)
}
