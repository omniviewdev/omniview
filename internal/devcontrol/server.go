//go:build devcontrol

package devcontrol

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/ownservers"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const maxRequestBytes = 1 << 20
const maxResultBytes = 2 << 20
const maxOperations = 1024
const settingsValidationExit = 2

type operation struct {
	response   devcontract.Response
	done       chan struct{}
	diagnostic string
}
type Server struct {
	mu          sync.Mutex
	descriptor  devcontract.InstanceDescriptor
	workspaceID string
	generation  string
	adapters    Adapters
	discovery   *devsession.DiscoveryStore
	token       []byte
	host        string
	unregister  func()
	http        *http.Server
	ctx         context.Context
	cancel      context.CancelFunc
	operations  map[string]*operation
	closed      bool
	closeDone   chan struct{}
	closeErr    error
}

func newServer(ctx context.Context, c Config, token []byte) *Server {
	ctx, cancel := context.WithCancel(ctx)
	return &Server{descriptor: c.Descriptor, workspaceID: c.Descriptor.WorkspaceID, generation: c.Descriptor.Generation, adapters: c.Adapters, discovery: c.Discovery, token: token, ctx: ctx, cancel: cancel, operations: make(map[string]*operation), closeDone: make(chan struct{})}
}
func Start(ctx context.Context, c Config) (*Server, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Descriptor.Kind != "development" || c.Descriptor.WorkspaceID == "" || c.Descriptor.Generation == "" || c.Discovery == nil || c.Adapters.Inspect == nil || c.Adapters.Plugins == nil || c.Adapters.Dev == nil || c.Adapters.Settings == nil {
		return nil, devcontract.Fail(2, "invalid_configuration", "complete development control adapters and identity are required")
	}
	token, err := devsession.GenerateToken()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := newServer(ctx, c, token)
	s.host = listener.Addr().String()
	s.unregister = ownservers.Add(s.host)
	s.http = &http.Server{Handler: http.HandlerFunc(s.serveHTTP), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	if err := s.Refresh(ctx, c.Descriptor); err != nil {
		s.unregister()
		listener.Close()
		s.cancel()
		return nil, err
	}
	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			_ = s.Close(shutdown)
		}
	}()
	go func() {
		<-s.ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = s.Close(shutdown)
	}()
	return s, nil
}
func (s *Server) Endpoint() string { return "http://" + s.host + "/v1/control" }

// Refresh preserves the captured generation/process identity and token while
// publishing actual endpoint/readiness observations supplied by the host.
func (s *Server) Refresh(ctx context.Context, d devcontract.InstanceDescriptor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || d.WorkspaceID != s.descriptor.WorkspaceID || d.Generation != s.descriptor.Generation || d.InstanceID != s.descriptor.InstanceID || d.Process != s.descriptor.Process {
		return devsession.ErrOwnership
	}
	endpoint := s.Endpoint()
	d.Endpoints.Control = &endpoint
	if _, err := s.discovery.Publish(ctx, d, s.token); err != nil {
		return err
	}
	s.descriptor = d
	return nil
}
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		select {
		case <-s.closeDone:
			s.mu.Lock()
			err := s.closeErr
			s.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.closed = true
	pending := make([]<-chan struct{}, 0, len(s.operations))
	for _, op := range s.operations {
		pending = append(pending, op.done)
	}
	s.mu.Unlock()
	s.cancel()
	var err error
	if s.http != nil {
		err = s.http.Shutdown(ctx)
		if err != nil {
			_ = s.http.Close()
		}
	}
	// The address stays an own server while the server may still answer: it is removed once the listener is closed.
	if s.unregister != nil {
		s.unregister()
	}
wait:
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			err = errors.Join(err, ctx.Err())
			break wait
		}
	}
	if s.discovery != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = errors.Join(err, s.discovery.Remove(cleanup, s.workspaceID, s.generation))
		cancel()
	}
	s.mu.Lock()
	s.closeErr = err
	close(s.closeDone)
	s.mu.Unlock()
	return err
}
func (s *Server) base(request devcontract.Request) devcontract.Response {
	return devcontract.Response{ProtocolVersion: devcontract.ProtocolVersion, RequestID: request.RequestID, WorkspaceID: s.workspaceID, Generation: s.generation, Status: "succeeded"}
}
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	response := s.base(devcontract.Request{})
	fail := func(status int, e *devcontract.Error) {
		response.Status = "failed"
		response.Error = e
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(response)
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peer != "127.0.0.1" || r.Host != s.host || len(r.Header.Values("Origin")) != 0 {
		fail(http.StatusForbidden, devcontract.Fail(6, "unauthorized", "control request is not authorized"))
		return
	}
	authorization := r.Header.Get("Authorization")
	expected := "Bearer " + string(s.token)
	if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(authorization), []byte(expected)) != 1 {
		fail(http.StatusUnauthorized, devcontract.Fail(6, "unauthorized", "control request is not authorized"))
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/control" || r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, devcontract.Fail(2, "invalid_request", "POST /v1/control is required"))
		return
	}
	var request devcontract.Request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		fail(http.StatusBadRequest, devcontract.Fail(2, "invalid_request", "request must be a bounded v1 JSON envelope"))
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		fail(http.StatusBadRequest, devcontract.Fail(2, "invalid_request", "one request envelope is required"))
		return
	}
	if len(request.RequestID) > 128 {
		fail(http.StatusBadRequest, devcontract.Fail(2, "invalid_request", "request ID is too long"))
		return
	}
	// Do not echo attacker-controlled identities or params on authentication errors.
	response = s.base(request)
	if err := request.ValidateTarget(s.workspaceID, s.generation); err != nil {
		fail(http.StatusBadRequest, safeError(err))
		return
	}
	response = s.dispatch(r.Context(), request)
	_ = json.NewEncoder(w).Encode(response)
}
func strictParams(data json.RawMessage, target any) error {
	if len(data) == 0 {
		data = []byte("{}")
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return invalidParams()
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil {
		return invalidParams()
	}
	if d.Decode(new(any)) != io.EOF {
		return invalidParams()
	}
	return nil
}
func invalidParams() *devcontract.Error {
	return devcontract.Fail(2, "invalid_params", "parameters do not match the operation schema")
}

var (
	errNextExtensions         = errors.New("next UI does not register current-shell extension diagnostics")
	errNoExtensionWindows     = errors.New("no registered extension diagnostics windows")
	errUnknownExtensionWindow = errors.New("extension diagnostics window is not registered")
)

func safeError(err error) *devcontract.Error {
	var rejected *rejectedSettings
	if errors.As(err, &rejected) {
		result := devcontract.Fail(settingNotFoundExit, "setting_not_found", rejected.Error())
		result.Details = map[string]any{"rejectedCount": rejected.count, "rejectedIDs": rejected.ids}
		return result
	}
	var selection *devcontract.PluginSelectionError
	if errors.As(err, &selection) {
		if result := selectionFailure(selection); result != nil {
			return result
		}
	}
	switch {
	case errors.Is(err, errNextExtensions), nextShell && (errors.Is(err, errNoExtensionWindows) || errors.Is(err, extensiondiagnostics.ErrUnavailable)):
		return devcontract.Fail(2, "extensions_unsupported", "the next UI does not support current-shell extension diagnostics; use the Extensions page and Problems panel")
	case errors.Is(err, errNoExtensionWindows):
		return devcontract.Fail(3, "extensions_unavailable", "no current-shell extension diagnostics windows are registered; open the current shell in this workspace")
	case errors.Is(err, errUnknownExtensionWindow):
		return devcontract.Fail(3, "extensions_unavailable", "requested window is not registered; choose a registered name from extensions windows")
	case errors.Is(err, extensiondiagnostics.ErrUnavailable):
		return devcontract.Fail(3, "extensions_unavailable", "extension diagnostics runtime is unavailable; check that the current shell is open and registered. In the next UI use the Extensions page and Problems panel")
	case errors.Is(err, extensiondiagnostics.ErrCapacity):
		return devcontract.Fail(4, "operation_capacity", "too many active extension diagnostics requests")
	case errors.Is(err, extensiondiagnostics.ErrParams):
		return invalidParams()
	case errors.Is(err, extensiondiagnostics.ErrUnsupported):
		return devcontract.Fail(2, "extensions_unsupported", "extension context lookup supports only built-in sidebar and drawer points")
	case errors.Is(err, extensiondiagnostics.ErrRuntime):
		return devcontract.Fail(5, "extensions_failed", "extension diagnostics runtime could not complete the request")
	case errors.Is(err, extensiondiagnostics.ErrResponse), errors.Is(err, extensiondiagnostics.ErrWindow):
		return devcontract.Fail(5, "invalid_response", "extension diagnostics runtime returned an invalid response")
	}
	var commit *settingsservice.CommitError
	if errors.As(err, &commit) && commit.Validation {
		return devcontract.Fail(settingsValidationExit, "validation_failed", "setting value did not pass validation")
	}
	if failure := credentialFailure(err); failure != nil {
		return failure
	}
	var e *devcontract.Error
	if errors.As(err, &e) {
		switch e.Code {
		case "unauthorized":
			return devcontract.Fail(6, "unauthorized", "operation is not authorized")
		case "invalid_request", "invalid_params", "unknown_operation", "stale_target", "setting_not_found", "operation_not_found", "operation_capacity", "shutting_down", "timeout", "conflict", "not_found", "validation_failed", "dependency_failed", "committed_cleanup_pending", "commit_uncertain":
			result := devcontract.Fail(e.Exit, e.Code, safeMessage(e.Code))
			if e.Code == "committed_cleanup_pending" {
				result.Details = map[string]any{"category": e.Code, "committed": true, "recoveryRequired": true}
			}
			if e.Code == "commit_uncertain" {
				result.Details = map[string]any{"category": e.Code, "commitUncertain": true, "recoveryRequired": true}
			}
			return result
		}
	}
	var app *apperror.AppError
	if errors.As(err, &app) {
		code, exit := "dependency_failed", 5
		switch app.Type {
		case apperror.TypePluginNotFound, apperror.TypePluginNotLoaded:
			code, exit = "not_found", 3
		case apperror.TypePluginAlreadyLoaded, apperror.TypeResourceConflict:
			code, exit = "conflict", 4
		case apperror.TypeValidation, apperror.TypeSettingsInvalidConfig:
			code, exit = "validation_failed", 2
		case apperror.TypeResourceTimeout:
			code, exit = "timeout", 7
		case apperror.TypePluginCommittedCleanupPending:
			code = "committed_cleanup_pending"
		case apperror.TypePluginCommitUncertain:
			code = "commit_uncertain"
		}
		result := devcontract.Fail(exit, code, safeMessage(code))
		result.Details = map[string]any{"category": code}
		if code == "committed_cleanup_pending" {
			result.Details["committed"] = true
			result.Details["recoveryRequired"] = true
		}
		if code == "commit_uncertain" {
			result.Details["commitUncertain"] = true
			result.Details["recoveryRequired"] = true
		}
		switch app.Type {
		case apperror.TypePluginNotFound, apperror.TypePluginNotLoaded, apperror.TypePluginAlreadyLoaded, apperror.TypePluginInstallFailed, apperror.TypePluginLoadFailed, apperror.TypePluginBuildFailed, apperror.TypeResourceConflict, apperror.TypeValidation, apperror.TypeSettingsInvalidConfig, apperror.TypeResourceTimeout, apperror.TypePluginCommittedCleanupPending, apperror.TypePluginCommitUncertain:
			result.Details["type"] = app.Type
		}
		if app.Status >= 100 && app.Status <= 599 {
			result.Details["status"] = app.Status
		}
		return result
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return devcontract.Fail(7, "timeout", "operation did not complete before the wait deadline")
	}
	if errors.Is(err, context.Canceled) {
		return devcontract.Fail(5, "cancelled", "operation was cancelled by host shutdown")
	}
	return devcontract.Fail(5, "operation_failed", "operation failed; inspect the local host diagnostics")
}

func selectionFailure(selection *devcontract.PluginSelectionError) *devcontract.Error {
	var reason, message string
	switch selection.Reason {
	case devcontract.PluginNotSelected:
		reason, message = "plugin_not_selected", "plugin is not selected; select it with workspace edit --add-plugin before linking"
	case devcontract.PluginSourceMissing:
		reason, message = "source_missing", "development source is missing; link the source selected by this workspace"
	case devcontract.PluginSourceMismatch:
		reason, message = "source_mismatch", "development source differs from workspace selection; check workspace inspect before relinking"
	case devcontract.PluginInstalledMode:
		reason, message = "installed_mode", "plugin is installed, not linked to managed source; use a separate consumer workspace for installed versions"
	default:
		return nil
	}
	// Keep the existing install dependency and installed-mode conflict exits.
	var result *devcontract.Error
	if selection.Reason == devcontract.PluginInstalledMode {
		result = devcontract.Fail(4, "conflict", message)
	} else {
		result = devcontract.Fail(5, "dependency_failed", message)
	}
	result.Details = map[string]any{"reason": reason}
	if len(selection.ID) <= 64 && publicIdentifier.MatchString(selection.ID) {
		result.Details["pluginID"] = selection.ID
		result.Message = selection.ID + ": " + message
	}
	return result
}

// credentialFailure is what control says of a refusal of the credential service: its code and its sentence, as the service gave them, which
// hold nothing of the failure behind them. It is nil for any other error, which is told as every other operation's is.
func credentialFailure(err error) *devcontract.Error {
	var refusal *CredentialError
	switch {
	case errors.As(err, &refusal):
		return credentialError(refusal.Code, refusal.Message)
	case errors.Is(err, ErrCredentialsUnavailable):
		return credentialError("credentials_unavailable", "credential operations are not available on this host")
	}
	return nil
}

// credentialError is an error of the credential operations, with the exit status of its class. Its code is the service's, and not one of
// control's typed codes that a supervisor restores from a status (the scan of typed constructors in internal/devworkspace), so it is made
// as a value and not with devcontract.Fail.
func credentialError(code, message string) *devcontract.Error {
	return &devcontract.Error{Code: code, Message: message, Details: nil, Exit: credentialExit(code)}
}
func safeMessage(code string) string {
	switch code {
	case "stale_target":
		return "workspace or generation does not match"
	case "timeout":
		return "operation did not complete before the wait deadline"
	case "operation_not_found":
		return "operation is not retained by this generation"
	case "invalid_params":
		return "parameters do not match the operation schema"
	case "setting_not_found":
		return "setting is not registered"
	case "unknown_operation":
		return "operation is not allowed"
	case "operation_capacity":
		return "too many active operations"
	case "shutting_down":
		return "host is shutting down"
	case "validation_failed":
		return "provider rejected the requested value"
	case "not_found":
		return "requested plugin was not found"
	case "conflict":
		return "operation conflicts with current state"
	case "dependency_failed":
		return "plugin build or readiness failed"
	case "committed_cleanup_pending":
		return "plugin installation committed; owned backup cleanup requires recovery"
	case "commit_uncertain":
		return "plugin installation commit could not be confirmed; recovery is required"
	default:
		return "request was rejected"
	}
}
func (s *Server) result(request devcontract.Request, value any, err error) devcontract.Response {
	response := s.base(request)
	if err != nil {
		response.Status = "failed"
		response.Error = safeError(err)
		return response
	}
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil || len(data) > maxResultBytes {
			response.Status = "failed"
			response.Error = devcontract.Fail(5, "result_too_large", "result could not be safely encoded")
			return response
		}
		response.Result = data
	}
	return response
}
func (s *Server) accept(request devcontract.Request, run func(context.Context) (any, error)) devcontract.Response {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return s.result(request, nil, devcontract.Fail(4, "shutting_down", ""))
	}
	if len(s.operations) >= maxOperations {
		for id, op := range s.operations {
			select {
			case <-op.done:
				delete(s.operations, id)
			default:
			}
			if len(s.operations) < maxOperations {
				break
			}
		}
	}
	if len(s.operations) >= maxOperations {
		s.mu.Unlock()
		return s.result(request, nil, devcontract.Fail(4, "operation_capacity", ""))
	}
	id := uuid.NewString()
	response := s.base(request)
	response.OperationID = id
	response.Status = "accepted"
	op := &operation{response: response, done: make(chan struct{})}
	s.operations[id] = op
	s.mu.Unlock()
	go func() {
		s.mu.Lock()
		op.response.Status = "running"
		s.mu.Unlock()
		var value any
		err := s.ctx.Err()
		if err == nil {
			value, err = run(s.ctx)
		}
		finished := s.result(request, value, err)
		finished.OperationID = id
		var diagnostic string
		if err != nil && finished.Error.Code != "setting_not_found" && finished.Error.Details["reason"] == nil {
			diagnostic = operationDiagnostic(err)
			if finished.Error.Details == nil {
				finished.Error.Details = map[string]any{}
			}
			finished.Error.Details["diagnosticsOperationID"] = id
			finished.Error.Details["diagnosticsCommand"] = "operation get " + id + " --unsafe-output --workspace " + s.workspaceID
			finished.Error.Details["diagnosticsWorkspace"] = "Select the original workspace; use --root COLLECTION for UUID selection outside its collection, or --workspace /absolute/path/to/workspace.json."
		}
		if errors.Is(err, context.Canceled) {
			finished.Status = "cancelled"
		}
		s.mu.Lock()
		op.diagnostic = diagnostic
		op.response = finished
		close(op.done)
		s.mu.Unlock()
	}()
	return response
}
func (s *Server) getOperation(ctx context.Context, request devcontract.Request, p OperationParams, wait bool) devcontract.Response {
	s.mu.Lock()
	op := s.operations[p.OperationID]
	s.mu.Unlock()
	if op == nil {
		return s.result(request, nil, devcontract.Fail(3, "operation_not_found", ""))
	}
	if wait {
		timeout := p.TimeoutMS
		if timeout == 0 {
			timeout = 30000
		}
		timer := time.NewTimer(time.Duration(timeout) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-op.done:
		case <-timer.C:
			s.mu.Lock()
			response := op.response
			s.mu.Unlock()
			response.RequestID = request.RequestID
			response.Error = safeError(context.DeadlineExceeded)
			return response
		case <-ctx.Done():
			s.mu.Lock()
			response := op.response
			s.mu.Unlock()
			response.RequestID = request.RequestID
			response.Error = safeError(ctx.Err())
			return response
		}
	}
	s.mu.Lock()
	response := op.response
	if p.IncludeOutput && op.diagnostic != "" && response.Error != nil {
		copyError := *response.Error
		copyError.Details = make(map[string]any, len(response.Error.Details)+1)
		for key, value := range response.Error.Details {
			copyError.Details[key] = value
		}
		copyError.Details["unsafeDiagnostic"] = op.diagnostic
		response.Error = &copyError
	}
	s.mu.Unlock()
	response.RequestID = request.RequestID
	return response
}

// operationDiagnostic keeps bounded distinct messages, visiting causes before
// wrappers so repeated build output cannot hide a later persistence failure.
func operationDiagnostic(err error) string {
	var messages [16]string
	count, visited := 0, 0
	var visit func(error, int)
	visit = func(cause error, depth int) {
		if cause == nil || depth >= 16 || visited >= 16 {
			return
		}
		visited++
		if joined, ok := cause.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				if visited >= 16 {
					break
				}
				visit(child, depth+1)
			}
			return // Joined Error repeats its children and may allocate huge output.
		}
		firstChild := count
		visit(errors.Unwrap(cause), depth+1)
		message := cause.Error()
		for i, previous := range messages[:count] {
			if message == previous || (i >= firstChild && previous != "" && strings.Contains(message, previous)) {
				return
			}
		}
		if message != "" {
			messages[count] = message
			count++
		}
	}
	visit(err, 0)
	var text strings.Builder
	for i, message := range messages[:count] {
		if i > 0 {
			text.WriteByte('\n')
		}
		// Reserve a fair share for each remaining distinct cause.
		budget := (8192 - text.Len() - (count - i - 1)) / (count - i)
		if len(message) > budget {
			end := budget
			for end > 0 && !utf8.RuneStart(message[end]) {
				end--
			}
			message = message[:end]
		}
		text.WriteString(message)
	}
	return text.String()
}
