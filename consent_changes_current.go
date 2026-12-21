//go:build !ui_next

package main

// consentShowsChangeLists says that this build's consent window (ui/consent, the stable app's, which goes with that app) draws no change list: the host
// lists no apply and refuses one before reading the object or asking.
const consentShowsChangeLists = false
