//go:build ui_next

package version

// sourceCompatibilityVersion describes capabilities in development and channel builds of the new UI.
// It is ahead of the other builds: plugins made for the new UI need the 0.37.0 host.
const sourceCompatibilityVersion = "0.37.0"
