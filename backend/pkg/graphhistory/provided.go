package graphhistory

import "sync"

// This file holds the registration a build that includes a graph history makes, and the backend a build without one gets.
// The reason that backend gives, ReasonNotInBuild, is declared with the other reasons in info.go. The history provider is
// private and is linked into a build from outside the tree, so a build without it is permanent: nothing here waits for a
// build in which every host has a history.

// Opener opens the graph history that a build includes.
type Opener func(Config) (Backend, error)

// registration is the one opener a build provides.
type registration struct {
	mu   sync.Mutex
	open Opener
}

//nolint:gochecknoglobals // the one registration of a build, made from an init function before main runs.
var provided registration

// Provide registers the function that opens the graph history a build includes. A build that includes one links a
// package that calls Provide from an init function: the build adds a blank import of that package to package main from
// outside the tree (scripts/hostmod and docs/development-native-toolchain.md), and a build without one never calls it. It
// panics when called twice or with nil, because either is a mistake of the build and no run of the host can recover from it.
func Provide(open Opener) {
	if open == nil {
		panic("graphhistory: Provide needs an opener")
	}
	provided.mu.Lock()
	defer provided.mu.Unlock()
	if provided.open != nil {
		panic("graphhistory: Provide called twice")
	}
	provided.open = open
}

// Open opens the graph history this build provides, and returns the backend that says it is not in this build when the
// build provides none. It never returns a nil backend: when the provided history cannot be opened, it returns an
// unavailable backend with [ReasonFile] together with the error, which the host logs as a class.
func Open(config Config) (Backend, error) {
	provided.mu.Lock()
	open := provided.open
	provided.mu.Unlock()
	if open == nil {
		return NewUnavailable(ReasonNotInBuild), nil
	}
	backend, err := open(config)
	if err != nil {
		return NewUnavailable(ReasonFile), err
	}
	return backend, nil
}

// InBuild reports whether this build provides a graph history: it is false exactly when [Open] says [ReasonNotInBuild].
// The host asks before it has a logger to open the history with, to leave out what a build without one cannot draw.
func InBuild() bool {
	provided.mu.Lock()
	defer provided.mu.Unlock()
	return provided.open != nil
}
