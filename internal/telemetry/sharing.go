package telemetry

// Sharing is what this build can send to the Omniview team: usage data (errors and performance) and crash reports. A page asks for nothing else.
type Sharing struct {
	Telemetry bool `json:"telemetry"`
	Reports   bool `json:"reports"`
}

// sharingOf is what this build, under this machine's policy, can send. A policy that names a collector of its own sends usage data there, from any build.
func sharingOf(fieldInstall bool, policy *Policy, crashGateway string) Sharing {
	return Sharing{Telemetry: fieldInstall || policy.Get().Endpoint != "", Reports: crashGateway != ""}
}

// WireSharing records what GetSharing answers. It runs once, before the app runs.
func WireSharing(b *TelemetryBinding, fieldInstall bool, policy *Policy, crashGateway string) {
	b.sharing = sharingOf(fieldInstall, policy, crashGateway)
}

// GetSharing says what this build can send, so that the consent sheet does not ask about what never leaves.
func (b *TelemetryBinding) GetSharing() Sharing { return b.sharing }
