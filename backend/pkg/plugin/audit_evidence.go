package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
)

// AuditEvidenceLoad is native inventory, not an approval to query a profile.
// This is a snapshot of one committed provider process, not a credential or
// connection. An empty Artifact means approval must remain session-only.
type AuditEvidenceLoad struct {
	Client      *audit.Client
	Description *audit.Description
	PluginID    string
	Generation  uint64
	Fingerprint string
	Artifact    string
	Life        context.Context
	current     func() bool
}

// Current reports whether dispatch or delivery still refers to this provider
// process. Callers must also recheck their own route, grant, and authorization.
func (l AuditEvidenceLoad) Current() bool { return l.current != nil && l.current() }

type auditEvidenceRun struct {
	load    AuditEvidenceLoad
	backend *plugintypes.ExternalBackend
	cancel  context.CancelFunc
	err     error
}

func negotiateAuditEvidence(record *plugintypes.PluginRecord, backend plugintypes.PluginBackend) *auditEvidenceRun {
	declared := slices.Contains(record.Metadata.Capabilities, audit.Capability)
	advertised := slices.Contains(record.Capabilities, sdktypes.CapabilityAuditEvidence)
	if !declared && !advertised {
		return nil
	}
	refused := new(auditEvidenceRun)
	refused.err = audit.ErrIncompatible
	external, ok := backend.(*plugintypes.ExternalBackend)
	if !declared || !advertised || !ok {
		return refused
	}

	// Discovery requires the live advertisement from the same lifecycle
	// service. The legacy probe list never contains audit.evidence.
	lifecycleRaw, err := external.Dispense("lifecycle")
	if err != nil {
		return refused
	}
	client, ok := lifecycleRaw.(*lc.Client)
	if !ok {
		return refused
	}
	ctx, cancel := context.WithTimeout(context.Background(), audit.RPCTimeout)
	defer cancel()
	info, err := client.GetInfo(ctx)
	if err != nil || info.GetPluginId() != record.ID || int(info.GetSdkProtocolVersion()) != record.ProtocolVersion ||
		!plugintypes.AcceptedProtocols().Contains(record.ProtocolVersion) {
		return refused
	}

	raw, err := external.Dispense(audit.Capability)
	if err != nil {
		return refused
	}
	reader, ok := raw.(*audit.Client)
	if !ok {
		return refused
	}
	description, err := reader.Describe(ctx, &audit.DescribeRequest{SupportedMajors: []uint32{audit.Major}, Profile: nil})
	if err != nil {
		return refused
	}
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(description)
	if err != nil {
		return refused
	}
	fingerprint := sha256.Sum256(encoded)
	life, retire := context.WithCancel(context.Background())
	return &auditEvidenceRun{backend: external, cancel: retire, err: nil, load: AuditEvidenceLoad{
		Client: reader, Description: description, PluginID: record.ID, Generation: 0,
		Fingerprint: hex.EncodeToString(fingerprint[:]), Life: life, current: nil,
		// The install record is not a durable artifact attestation. Do not
		// promote a package version, metadata claim, or revision to one.
		Artifact: "",
	}}
}

func (pm *pluginManager) publishAuditEvidenceLocked(id string, run *auditEvidenceRun) {
	pm.retireAuditEvidenceLocked(id)
	if run == nil {
		return
	}
	if run.err == nil {
		pm.auditEvidenceSerial++
		run.load.Generation = pm.auditEvidenceSerial
		run.load.current = func() bool {
			pm.recordsMu.RLock()
			defer pm.recordsMu.RUnlock()
			return pm.auditEvidenceRuns[id] == run && pm.auditEvidenceCurrentLocked(id) &&
				pm.records[id].Backend == run.backend && !run.backend.ProcessExited()
		}
	}
	if pm.auditEvidenceRuns == nil {
		pm.auditEvidenceRuns = make(map[string]*auditEvidenceRun)
	}
	pm.auditEvidenceRuns[id] = run
}

func (pm *pluginManager) retireAuditEvidence(id string) {
	pm.recordsMu.Lock()
	pm.retireAuditEvidenceLocked(id)
	pm.recordsMu.Unlock()
}

func (pm *pluginManager) retireAuditEvidenceLocked(id string) {
	if run := pm.auditEvidenceRuns[id]; run != nil {
		delete(pm.auditEvidenceRuns, id)
		if run.cancel != nil {
			run.cancel()
		}
	}
}

func (pm *pluginManager) auditEvidenceCurrentLocked(id string) bool {
	record := pm.records[id]
	_, pending := pm.pendingArchiveState[id]
	return record != nil && record.Phase == lifecycle.PhaseRunning && record.Enabled && !pending
}

// AuditEvidence resolves the negotiated contract of exactly one committed,
// enabled process. Neither inventory discovery nor this lookup grants access.
func (pm *pluginManager) AuditEvidence(id string) (AuditEvidenceLoad, error) {
	pm.recordsMu.RLock()
	if !pm.auditEvidenceCurrentLocked(id) {
		pm.recordsMu.RUnlock()
		return AuditEvidenceLoad{}, audit.ErrUnavailable
	}
	run := pm.auditEvidenceRuns[id]
	pm.recordsMu.RUnlock()
	if run == nil {
		return AuditEvidenceLoad{}, audit.ErrUnsupported
	}
	if run.err != nil {
		return AuditEvidenceLoad{}, run.err
	}
	if !run.load.Current() {
		return AuditEvidenceLoad{}, audit.ErrUnavailable
	}
	load := run.load
	load.Description = proto.CloneOf(load.Description)
	return load, nil
}
