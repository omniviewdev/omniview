// Package signalsprovider is the host's side of the signals capability ("signals": metrics, logs and events as frames,
// the SDK's pkg/signals): the controller that holds the provider of each running plugin that has it. The plugin manager
// starts and stops it with the plugin, and the signals hub finds a provider through it (backend/pkg/signals, Providers).
//
// The controller decides nothing about who may read. It has no call of its own to a plugin and no method that a window,
// a plugin's page or an agent can reach: every read goes through the hub, which asks the rules of package access for the
// principal of each call. A provider that is the client of a plugin's process also has the SDK's Configure; no code of
// the host calls it here.
package signalsprovider
