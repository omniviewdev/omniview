package update

import "golang.org/x/sys/unix"

// syncedByFileProvider reports whether macOS syncs the bundle, as it does under a Desktop or Documents folder kept in
// iCloud. It adds extended attributes to every app there, the signature check of the swap helper refuses them, and so
// every update would be rolled back.
func syncedByFileProvider(bundle string) bool {
	_, err := unix.Lgetxattr(bundle, "com.apple.fileprovider.fpfs#P", nil)
	return err == nil
}
