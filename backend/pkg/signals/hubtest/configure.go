package hubtest

import (
	"context"
	"slices"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ConfigFake is a [Fake] that serves datasource settings too. Without a script it answers the form and the datasources that it was given, saves and removes nothing, and
// answers every other operation with its empty success.
type ConfigFake struct {
	*Fake
	configMu    sync.Mutex
	form        signals.Form
	datasources []signals.Datasource
	configure   func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error)
	requests    []signals.ConfigureRequest
}

var _ signals.Configurer = (*ConfigFake)(nil)

// NewConfigFake returns a provider with the form and the datasources.
func NewConfigFake(form signals.Form, datasources ...signals.Datasource) *ConfigFake {
	fake := NewFake()
	// The SDK's server declares it of every provider that serves settings.
	fake.catalog.Configure = true
	return &ConfigFake{Fake: fake, configMu: sync.Mutex{}, form: form, datasources: datasources, configure: nil, requests: nil}
}

// OnConfigure sets the script of Configure, which replaces the answers without one. A script that answers with an empty response and no error leaves the answer to the
// fake.
func (f *ConfigFake) OnConfigure(script func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error)) {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	f.configure = script
}

// Requests returns the requests of the calls to Configure, in order.
func (f *ConfigFake) Requests() []signals.ConfigureRequest {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	return slices.Clone(f.requests)
}

// Configure logs the request and answers with the script or with what the fake holds.
func (f *ConfigFake) Configure(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	f.configMu.Lock()
	f.requests = append(f.requests, request)
	script, form, datasources := f.configure, f.form, slices.Clone(f.datasources)
	f.configMu.Unlock()
	var response signals.ConfigureResponse
	if script != nil {
		scripted, err := script(ctx, request)
		if err != nil || scripted != response {
			return scripted, err
		}
	}
	switch {
	case request.Settings != nil:
		response.Settings = &form
	case request.List != nil:
		response.List = &signals.DatasourceList{Datasources: datasources}
	case request.Save != nil:
		saved := *request.Save
		response.Saved = &saved
	case request.Delete != nil:
		response.Deleted = &signals.Deleted{}
	case request.Test != nil:
		response.Test = &signals.TestResult{OK: true, Issues: nil, Checks: nil, Sample: nil, Choices: nil}
	case request.Discover != nil:
		response.Discover = &signals.DiscoverResult{Values: nil, Truncated: false}
	case request.Preview != nil:
		response.Preview = &signals.QueryResponse{Frames: nil, NextCursor: ""}
	}
	return response, nil
}

// Datasources replaces the datasources that the fake holds.
func (f *ConfigFake) Datasources(datasources ...signals.Datasource) {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	f.datasources = datasources
}
