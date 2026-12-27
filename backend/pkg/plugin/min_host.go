package plugin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/version"
)

// A manifest can name the oldest Omniview that runs the plugin (min_ide_version). An older host refuses a package at
// every way of installing it (decodePluginManifest) and an installed plugin when it starts.

// neededHost is the release that minimum names, where this Omniview is older than it, else nil. minimum is empty or
// three numbers (themepack), so each part parses.
func neededHost(minimum string) *plugintypes.HostVersion {
	if !version.Older(minimum) {
		return nil
	}
	major, rest, _ := strings.Cut(minimum, ".")
	minor, patch, _ := strings.Cut(rest, ".")
	var needed plugintypes.HostVersion
	needed.Major, _ = strconv.Atoi(major)
	needed.Minor, _ = strconv.Atoi(minor)
	needed.Patch, _ = strconv.Atoi(patch)
	return &needed
}

// newerHostRefusal is the refusal of a package of the plugin called name, which needs the release needed. A manifest
// that gives neither a name nor an id that can be said has an empty one.
func newerHostRefusal(name string, needed *plugintypes.HostVersion) *apperror.AppError {
	of := name
	if name == "" {
		name, of = "This plugin", "this plugin"
	}
	return apperror.New(apperror.TypePluginNeedsNewerOmniview, http.StatusUnprocessableEntity,
		fmt.Sprintf("%s needs Omniview %s or newer", name, needed),
		fmt.Sprintf("Update Omniview, then install it again, or install an earlier version of %s.", of))
}

// newerHostNeeded is the refusal of a start of an installed plugin that needs the release needed. It is an
// incompatibility, so the inventory and the window hold it as they do one by protocol, and no Retry is offered.
func newerHostNeeded(needed *plugintypes.HostVersion) *plugintypes.IncompatibleError {
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), Wire: false,
		WaitsFor: "", MinOmniview: needed,
	}}
}
