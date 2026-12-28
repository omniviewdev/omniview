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

// GOOS values the host distinguishes.
const (
	goosLinux   = "linux"
	goosDarwin  = "darwin"
	goosWindows = "windows"
)

// binaryHeaderSize is how much of a package's program is read to tell what it is built for.
const binaryHeaderSize = 4096

const (
	archAMD64 = "amd64"
	archARM64 = "arm64"
	archOther = "another processor"
)

// The processor numbers of the three program formats, and the marks around them.
const (
	machoThinMagic    = 0xfeedfacf
	machoUniversal    = 0xcafebabe
	machoUniversal64  = 0xcafebabf
	machoCPUAMD64     = 0x01000007
	machoCPUARM64     = 0x0100000c
	elfBigEndian      = 2
	elfDataAt         = 5
	elfMachineAt      = 18
	elfMachineAMD64   = 0x3e
	elfMachineARM64   = 0xb7
	peOffsetAt        = 0x3c
	peMachineAMD64    = 0x8664
	peMachineARM64    = 0xaa64
	universalRecord   = 20
	universalRecord64 = 32
)

// systemName is a system as a person knows it; goos is one of the three the host and the program formats have.
func systemName(goos string) string {
	switch goos {
	case goosDarwin:
		return "macOS"
	case goosWindows:
		return "Windows"
	default:
		return "Linux"
	}
}

// binaryTarget is the system and the processors a program is built for, read from its first bytes. The system is empty for
// bytes that are no program of a form the host knows: a script, say.
func binaryTarget(head []byte) (string, []string) {
	switch {
	case len(head) >= 8 && binary.LittleEndian.Uint32(head) == machoThinMagic:
		return goosDarwin, []string{machoArch(binary.LittleEndian.Uint32(head[4:]))}
	case len(head) >= 8 && binary.BigEndian.Uint32(head)&^1 == machoUniversal:
		return goosDarwin, universalArches(head)
	case len(head) >= elfMachineAt+2 && bytes.HasPrefix(head, []byte("\x7fELF")):
		var order binary.ByteOrder = binary.LittleEndian
		if head[elfDataAt] == elfBigEndian {
			order = binary.BigEndian
		}
		return goosLinux, []string{machineArch(order.Uint16(head[elfMachineAt:]), elfMachineAMD64, elfMachineARM64)}
	case len(head) >= peOffsetAt+4 && bytes.HasPrefix(head, []byte("MZ")):
		at := int(binary.LittleEndian.Uint32(head[peOffsetAt:]))
		if at < 0 || at > len(head)-6 || string(head[at:at+4]) != "PE\x00\x00" {
			return "", nil
		}
		return goosWindows, []string{machineArch(binary.LittleEndian.Uint16(head[at+4:]), peMachineAMD64, peMachineARM64)}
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
		return archOther
	}
}

func machoArch(cpu uint32) string {
	switch cpu {
	case machoCPUAMD64:
		return archAMD64
	case machoCPUARM64:
		return archARM64
	default:
		return archOther
	}
}

// universalArches are the processors of a universal Mac program: a count, then a record for each that begins with it.
func universalArches(head []byte) []string {
	record := universalRecord
	if binary.BigEndian.Uint32(head) == machoUniversal64 {
		record = universalRecord64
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
	case system == goos && goos == goosDarwin && goarch == archARM64 && slices.Contains(arches, archAMD64):
		return true, nil
	default:
		return false, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Package for another computer",
			fmt.Sprintf("This package is for %s (%s). Choose the one for %s (%s).",
				systemName(system), strings.Join(arches, ", "), systemName(goos), goarch))
	}
}
