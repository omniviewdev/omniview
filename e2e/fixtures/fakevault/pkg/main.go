// Fakevault is a test-only issuer of fake bearer tokens, shaped as the token backend of a secrets vault is: its tokens expire, and it renews
// them in place when the candidate that a recipe names says that they can be. They authenticate nowhere but at the verification endpoint that
// it serves on the loopback interface (endpoint.go), which says whether it issued a token that is presented to it, and which one, so that a
// person or a test can confirm which credential a consumer presented. It contacts no service, logs the ID of a token and never the token, and is
// never part of a release (docs/development-cli.md, "Trying issued credentials").
package main

import (
	"context"
	"crypto/rand"
	"os"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/state"
)

const (
	pluginID = "fakevault"
	// portEnvironment names the port that the endpoint listens on, at 127.0.0.1, and defaultPort is the port when it is not set.
	portEnvironment = "FAKEVAULT_PORT"
	defaultPort     = 18200
	// caFileEnvironment names a file that the certificate of the endpoint is written to at every start, so that a client can be told to trust
	// it by the path of a file that stays where it is.
	caFileEnvironment = "FAKEVAULT_CA_FILE"
)

func main() {
	// Refuse a profile that is not an isolated development workspace, including during discovery, before the SDK starts.
	if os.Getenv(state.WorkspaceFileEnvironment) == "" || os.Getenv(state.StateDirectoryEnvironment) == "" {
		panic("fakevault requires an isolated development workspace and state root")
	}
	port, err := listenPort(os.Getenv(portEnvironment))
	if err != nil {
		panic(err)
	}
	plugin := sdk.NewPlugin(sdk.PluginOpts{ID: pluginID, Settings: nil, Debug: false})
	v := newVault(time.Now, rand.Reader, func(message string, keyValues ...any) {
		plugin.Log.Infow(context.Background(), message, keyValues...)
	})
	endpoint, err := serveEndpoint(v, port, os.Getenv(caFileEnvironment))
	if err != nil {
		panic(err)
	}
	defer endpoint.Close()
	if err = credential.RegisterPlugin(plugin, credential.PluginOpts{Types: types(), Issuers: []credential.Issuer{v.issuer(), v.typedIssuer(), v.explicitIssuer()}, Slots: slots()}); err != nil {
		panic(err)
	}
	plugin.Serve()
}
