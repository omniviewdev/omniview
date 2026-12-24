package grafana

import (
	"errors"
	"io/fs"
	"os"
)

const (
	// earlierFile is where earlier builds saved their connections, tokens included. It is never read: its size says
	// whether it holds a connection, and it stays for the build that wrote it.
	earlierFile = "connections.json"
	// toldFile marks that the person was told that those connections are not read.
	toldFile = "connections.told"
	// emptyEarlier is the size of an earlier file that holds no connection ("{}").
	emptyEarlier = 2
)

// takeUnreadSetup says, one time only, that there are connections of an earlier build and that nothing was saved in
// their place.
func takeUnreadSetup(openState func() (*os.Root, error)) (bool, error) {
	root, err := openState()
	if err != nil {
		return false, err
	}
	defer root.Close()
	old, err := root.Lstat(earlierFile)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !old.Mode().IsRegular() || old.Size() <= emptyEarlier {
		return false, err
	}
	if _, err = root.Lstat(stateFile); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	// Creating the mark is the taking of it, so two windows cannot both be told.
	told, err := root.OpenFile(toldFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, stateMode)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, told.Close()
}
