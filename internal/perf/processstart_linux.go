//go:build linux

package perf

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// clockTicks is USER_HZ, the unit of /proc/<pid>/stat start times. It is 100 on every Linux
// architecture Go supports.
const clockTicks = 100

// startTimeField is the 1-based field of /proc/<pid>/stat that holds starttime.
const startTimeField = 22

// processStart reads the process age from /proc and subtracts it from now. Reading the uptime
// rather than the boot time keeps the 10 ms resolution of the tick count.
func processStart(now func() time.Time) (time.Time, error) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, fmt.Errorf("perf: read process stat: %w", err)
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}, fmt.Errorf("perf: read uptime: %w", err)
	}
	return startFromProc(string(stat), string(uptime), now())
}

// startFromProc computes the start time from the contents of /proc/self/stat and /proc/uptime
// read at now.
func startFromProc(stat, uptime string, now time.Time) (time.Time, error) {
	// The command name in field 2 is in parentheses and may hold spaces; the fields after it
	// start at field 3.
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return time.Time{}, errors.New("perf: malformed process stat")
	}
	fields := strings.Fields(stat[end+1:])
	const firstAfterComm = 3
	if len(fields) <= startTimeField-firstAfterComm {
		return time.Time{}, errors.New("perf: process stat has too few fields")
	}
	ticks, err := strconv.ParseInt(fields[startTimeField-firstAfterComm], 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("perf: parse start time: %w", err)
	}
	if ticks < 0 {
		return time.Time{}, errors.New("perf: negative start time")
	}
	upFields := strings.Fields(uptime)
	if len(upFields) == 0 {
		return time.Time{}, errors.New("perf: malformed uptime")
	}
	up, upErr := strconv.ParseFloat(upFields[0], 64)
	if upErr != nil {
		return time.Time{}, fmt.Errorf("perf: parse uptime: %w", upErr)
	}
	age := time.Duration(up*float64(time.Second)) - time.Duration(ticks)*time.Second/clockTicks
	if age < 0 {
		age = 0
	}
	return now.Add(-age).Round(0), nil
}
