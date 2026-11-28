//go:build !linux

package reveal

// showItemsOverDBus is for Linux only: no other platform asks D-Bus.
func showItemsOverDBus(_ []string) error { return errNoFileManager }
