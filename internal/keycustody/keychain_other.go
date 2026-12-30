//go:build server || ios || android || ((!darwin || !cgo) && !windows && !linux)

package keycustody

// ForProduction returns the key custody of a production instance on this platform. There is none in this build: it is
// [Unavailable], on every platform whose keystore this package does not drive, on macOS without cgo, on iOS and Android, and in
// the server build, which runs headless and has no one to answer a keystore. A store file that a build with a keystore keyed is then
// locked here, and untouched.
func ForProduction(ProductionMarker) Custody { return Unavailable{} }
