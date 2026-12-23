package plugin

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// binaryHeaderSize is how much of a package's program is read to tell what it is built for.
const binaryHeaderSize = 4096

const (
	archAMD64 = "amd64"
	archARM64 = "arm64"
)

var systemNames = map[string]string{"darwin": "macOS", goosWindows: "Windows", "linux": "Linux"}

// binaryTarget is the system and the processors a program is built for, read from its first bytes. The system is empty for
// bytes that are no program of a form the host knows: a script, say.
func binaryTarget(head []byte) (string, []string) {
	switch {
	case len(head) >= 8 && binary.LittleEndian.Uint32(head) == 0xfeedfacf:
		return "darwin", []string{machoArch(binary.LittleEndian.Uint32(head[4:]))}
	case len(head) >= 8 && binary.BigEndian.Uint32(head)&^1 == 0xcafebabe:
		return "darwin", universalArches(head)
	case len(head) >= 20 && bytes.HasPrefix(head, []byte("\x7fELF")):
		var order binary.ByteOrder = binary.LittleEndian
		if head[5] == 2 {
			order = binary.BigEndian
		}
		return "linux", []string{machineArch(order.Uint16(head[18:]), 0x3e, 0xb7)}
	case len(head) >= 0x40 && bytes.HasPrefix(head, []byte("MZ")):
		at := int(binary.LittleEndian.Uint32(head[0x3c:]))
		if at < 0 || at > len(head)-6 || string(head[at:at+4]) != "PE\x00\x00" {
			return "", nil
		}
		return goosWindows, []string{machineArch(binary.LittleEndian.Uint16(head[at+4:]), 0x8664, 0xaa64)}
	default:
		return "", nil
	}
}

func machineArch(machine, amd64, arm64 uint16) string {
	switch machine {
	case amd64:
		return archAMD64
	case arm64:
		return archARM64
	default:
		return "another processor"
	}
}

func machoArch(cpu uint32) string {
	switch cpu {
	case 0x01000007:
		return archAMD64
	case 0x0100000c:
		return archARM64
	default:
		return "another processor"
	}
}

// universalArches are the processors of a universal Mac program: a count, then a record for each that begins with it.
func universalArches(head []byte) []string {
	record := 20
	if binary.BigEndian.Uint32(head) == 0xcafebabf {
		record = 32
	}
	var arches []string
	for at, left := 8, binary.BigEndian.Uint32(head[4:]); left > 0 && at+4 <= len(head); at, left = at+record, left-1 {
		arches = append(arches, machoArch(binary.BigEndian.Uint32(head[at:])))
	}
	return arches
}

// checkBinaryPlatform refuses a program that the system and processor cannot run. It answers that the program runs through
// Rosetta where it is built for Intel Macs only and the Mac has Apple silicon.
func checkBinaryPlatform(head []byte, goos, goarch string) (bool, error) {
	system, arches := binaryTarget(head)
	switch {
	case system == "" || (system == goos && slices.Contains(arches, goarch)):
		return false, nil
	case system == goos && goos == "darwin" && goarch == archARM64 && slices.Contains(arches, archAMD64):
		return true, nil
	default:
		return false, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Package for another computer",
			fmt.Sprintf("This package is for %s (%s). Choose the one for %s (%s).",
				systemNames[system], strings.Join(arches, ", "), systemNames[goos], goarch))
	}
}
