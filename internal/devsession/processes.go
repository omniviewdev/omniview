// Package devsession provides persistent development-session ownership primitives.
// It does not supervise children or infer service readiness from a lease or PID.
package devsession

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

var (
	ErrOwnership           = errors.New("devsession: ownership conflict")
	ErrProcessGone         = errors.New("devsession: process no longer exists")
	ErrUnsupportedIdentity = errors.New("devsession: platform cannot safely verify or terminate this process")
)

// ProcessIdentityMismatch identifies the rejected kernel observation without
// exposing command arguments or environment variables.
type ProcessIdentityMismatch struct {
	Record             devcontract.ProcessIdentity
	ObservedStart      string
	ObservedExecutable string
}

func (e *ProcessIdentityMismatch) Error() string {
	return fmt.Sprintf("%v: PID %d workspace %q generation %q role %q source %q: recorded start %q executable %q; observed start %q executable %q", ErrOwnership, e.Record.PID, e.Record.WorkspaceID, e.Record.Generation, e.Record.Role, e.Record.Source, e.Record.StartIdentity, e.Record.Executable, e.ObservedStart, e.ObservedExecutable)
}

func (e *ProcessIdentityMismatch) Unwrap() error { return ErrOwnership }

// ProcessOwner is provenance recorded by the supervisor when it starts a child.
// Workspace and generation are not inferred from an executable name or a PID.
// Source is the resolved source/build identity, not a display name.
type ProcessOwner struct {
	WorkspaceID string
	Generation  string
	Role        string
	Source      string
}

func validWorkspace(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}

func validLabel(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "\x00\r\n")
}

// Validate checks provenance before a caller starts or records an owned child.
func (o ProcessOwner) Validate() error {
	if !validWorkspace(o.WorkspaceID) || !validLabel(o.Generation) || !validLabel(o.Role) || !validLabel(o.Source) {
		return fmt.Errorf("%w: workspace, generation, role and source are required", ErrOwnership)
	}
	return nil
}

func ownerOf(identity devcontract.ProcessIdentity) ProcessOwner {
	return ProcessOwner{WorkspaceID: identity.WorkspaceID, Generation: identity.Generation, Role: identity.Role, Source: identity.Source}
}

// CaptureProcess records a kernel-sourced start identity and executable for a
// process the caller owns. Call this immediately after starting the child, and
// persist the result privately. This is an ownership attestation, not adoption
// or authorization of arbitrary processes discovered by PID.
func CaptureProcess(pid int, owner ProcessOwner) (devcontract.ProcessIdentity, error) {
	if err := owner.Validate(); err != nil {
		return devcontract.ProcessIdentity{}, err
	}
	if pid <= 0 {
		return devcontract.ProcessIdentity{}, fmt.Errorf("%w: process PID must be positive", ErrOwnership)
	}
	start, executable, err := inspectProcess(pid)
	if err != nil {
		return devcontract.ProcessIdentity{}, err
	}
	if start == "" || !filepath.IsAbs(executable) {
		return devcontract.ProcessIdentity{}, fmt.Errorf("%w: incomplete kernel identity", ErrUnsupportedIdentity)
	}
	return devcontract.ProcessIdentity{PID: pid, StartIdentity: start, Executable: executable, WorkspaceID: owner.WorkspaceID, Generation: owner.Generation, Role: owner.Role, Source: owner.Source}, nil
}

// CaptureLaunched is CaptureProcess for a child that was launched from executable. Where the system does not say what a live child runs, the record keeps the
// launched path and the child's start, which alone says whether that lifetime exists (ProcessRecordLive).
func CaptureLaunched(pid int, owner ProcessOwner, executable string) (devcontract.ProcessIdentity, error) {
	record, err := CaptureProcess(pid, owner)
	if err == nil || pid <= 0 || !filepath.IsAbs(executable) || owner.Validate() != nil {
		return record, err
	}
	start, startErr := processStartIdentity(pid)
	if startErr != nil {
		return record, errors.Join(err, startErr)
	}
	return devcontract.ProcessIdentity{PID: pid, StartIdentity: start, Executable: executable, WorkspaceID: owner.WorkspaceID, Generation: owner.Generation, Role: owner.Role, Source: owner.Source}, nil
}

func validateOwnedRecord(record devcontract.ProcessIdentity, expected ProcessOwner) error {
	if err := expected.Validate(); err != nil {
		return err
	}
	if record.PID <= 0 || record.StartIdentity == "" || !filepath.IsAbs(record.Executable) || ownerOf(record) != expected {
		return fmt.Errorf("%w: process provenance does not match the requested owner", ErrOwnership)
	}
	return nil
}

// VerifyOwnedProcess compares all recorded provenance and the live kernel start
// identity/executable. Permission errors are not evidence of a stale process.
// Verification alone is not an atomic authorization for a subsequent PID kill.
func VerifyOwnedProcess(record devcontract.ProcessIdentity, expected ProcessOwner) error {
	if err := validateOwnedRecord(record, expected); err != nil {
		return err
	}
	start, executable, err := inspectProcess(record.PID)
	if err != nil {
		return err
	}
	if start != record.StartIdentity || executable != record.Executable {
		return &ProcessIdentityMismatch{Record: record, ObservedStart: start, ObservedExecutable: executable}
	}
	return nil
}

// TerminateOwnedProcess terminates only the exact recorded process, through a
// process-stable OS handle. It never signals process groups or port owners.
// Linux uses pidfds; Windows uses a verified process handle. Darwin and other
// unsupported platforms fail closed rather than check-then-signal a numeric PID.
// Already exited processes are successful, but malformed/wrong-owner records
// always fail. No graceful-shutdown or escalation policy is imposed here.
func TerminateOwnedProcess(record devcontract.ProcessIdentity, expected ProcessOwner) error {
	if err := validateOwnedRecord(record, expected); err != nil {
		return err
	}
	if err := VerifyOwnedProcess(record, expected); err != nil {
		if errors.Is(err, ErrProcessGone) {
			return nil
		}
		return err
	}
	return terminateExactProcess(record)
}

// AwaitProcessEnd returns nil once the recorded process is gone: it has ended, or its id is another's by now. It waits for the system's word that that very process ended; ctx bounds the wait, and its error is the answer then.
func AwaitProcessEnd(ctx context.Context, record devcontract.ProcessIdentity) error {
	if err := validateOwnedRecord(record, ownerOf(record)); err != nil {
		return err
	}
	return awaitProcessEnd(ctx, record.PID, record.StartIdentity)
}

// ProcessRecordLive asks whether the recorded process lifetime still exists,
// not whether its executable still authorizes termination. An exec or Linux's
// "(deleted)" executable suffix does not end that lifetime. Only disappearance
// or a positively different start identity makes the record stale; inaccessible
// or changing identities fail closed.
func ProcessRecordLive(record devcontract.ProcessIdentity) (bool, error) {
	if err := validateOwnedRecord(record, ownerOf(record)); err != nil {
		return false, err
	}
	// The start alone: the id of a process that is gone can be another's by now, whose executable may be closed to this user.
	start, err := processStartIdentity(record.PID)
	if errors.Is(err, ErrProcessGone) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return start == record.StartIdentity, nil
}
