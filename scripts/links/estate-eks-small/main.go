// Command estate-eks-small lists the estate of the `estate-eks-small` fixture through the real AWS plugin. It serves the AWS responses that the
// fixture recorded from the AWS emulator (floci) on a local port, starts the plugin built from the checkout that -aws-plugin names, and reads
// it as the host does, through its resource RPC: it starts the connection, reads the catalog and lists each type of the fixture.
//
//	go run ./scripts/links/estate-eks-small -aws-plugin <checkout> -kubernetes-plugin <checkout> -check
//
// -check compares what the plugin listed, what its catalog declares of keys and the declaration golden of the Kubernetes plugin (-kubernetes-plugin)
// with the captures that the proof of the hub reads (-captures, see capture.go), and exits non-zero on a difference. It prints the commit of each
// plugin it ran on. It may be given one plugin alone, and then compares what that plugin makes: a workflow that cannot read one of the two
// repositories checks the other half. -update rewrites the captures from both plugins, and records in their manifest the commit of each plugin that
// made them. That commit is a note of what was captured and no pin: -check does not compare it. The captures are what the plugins give and never a body or a path written
// by hand, so that the key declarations of the links phases are tested against the shape the plugins really give. The fixture is only read.
//
// -proof is the capture of the connection proof (backend/pkg/plugin/resource/testdata/connection-proof): what the AWS plugin says of its connections, of the keys its catalog declares and of the EKS
// cluster of the estate, and what the Kubernetes plugin (-kubernetes-plugin) wrote as the keys of the estate's kubeconfig, once the script has checked that the plugin's copy of the kubeconfig is the
// fixture's, byte for byte. With -check it compares the capture with the files, with -update it rewrites them. It never writes to the fixture, and it lists the cluster alone, so that it needs only the
// exchanges of the cluster and of the account.
//
// The script needs no Docker, no account and no AWS credentials: every AWS client of the plugin is sent to the local port, and the plugin runs
// in a home directory of its own. The CI of each plugin runs -check on its own half, with this script and the captures at the head of `main`.
//
// -record is how the exchanges were made: it sends what the plugin asks to an emulator that seed.sh filled, keeps the exchanges, replaces the
// emulator's values with the fixture's (-scrub) and writes them to the fixture. It refuses an endpoint that is not on this machine.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// exitUsage is the status of a call that the flags do not allow, as flag.ExitOnError gives it.
	exitUsage = 2
	// headerTimeout bounds how long the local server waits for the headers of a request.
	headerTimeout = 10 * time.Second
)

const (
	defaultFixture  = "backend/pkg/graphhistory/graphhistorytest/testdata/estate-eks-small"
	defaultProofDir = "backend/pkg/plugin/resource/testdata/connection-proof"
)

type options struct {
	awsPlugin, kubernetesPlugin, fixture, captures, record, scrubFile, proofDir string
	check, update, verbose, proof                                               bool
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("estate-eks-small", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var o options
	flags.StringVar(&o.awsPlugin, "aws-plugin", "", "a checkout of the AWS plugin to build and run (never written to)")
	flags.StringVar(&o.kubernetesPlugin, "kubernetes-plugin", "", "a checkout of the Kubernetes plugin: its declaration golden is captured (with -check or -update), or with -proof its golden file of connection keys is copied (never written to)")
	flags.StringVar(&o.fixture, "fixture", defaultFixture, "the directory of the fixture")
	flags.StringVar(&o.captures, "captures", defaultCaptures, "the directory of the captures that -check compares and -update writes")
	flags.BoolVar(&o.proof, "proof", false, "capture the connection proof instead of the estate captures: with -check compare it with its files, with -update write them")
	flags.StringVar(&o.proofDir, "proof-dir", defaultProofDir, "with -proof, the directory of the capture")
	flags.BoolVar(&o.check, "check", false, "compare what the plugins give with the captures, and fail on a difference")
	flags.BoolVar(&o.update, "update", false, "rewrite the captures and the commits that made them in their manifest")
	flags.StringVar(&o.record, "record", "", "the URL of a local emulator to record from instead of replaying (needs -scrub)")
	flags.StringVar(&o.scrubFile, "scrub", "", "the values that the emulator made up, each with the fixture's value, as seed.sh writes them")
	flags.BoolVar(&o.verbose, "v", false, "show the log of the plugin")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	modes := 0
	for _, set := range []bool{o.check, o.update, o.record != ""} {
		if set {
			modes++
		}
	}
	// A check may be of one plugin's half alone; everything else runs the AWS plugin, and an update writes what both make.
	lacksPlugin := o.awsPlugin == "" && (!o.check || o.kubernetesPlugin == "") || o.update && o.kubernetesPlugin == ""
	if flags.NArg() != 0 || lacksPlugin || modes > 1 || (o.record != "") != (o.scrubFile != "") || (o.proof && o.record != "") || (o.proof && modes == 0) {
		fmt.Fprintln(diagnostics, "usage: estate-eks-small -aws-plugin <checkout> -kubernetes-plugin <checkout> (-check | -update)")
		fmt.Fprintln(diagnostics, "       estate-eks-small -aws-plugin <checkout> -kubernetes-plugin <checkout> -proof (-check | -update)")
		fmt.Fprintln(diagnostics, "       (-check takes one of -aws-plugin and -kubernetes-plugin too, and compares that plugin's half)")
		fmt.Fprintln(diagnostics, "       estate-eks-small -aws-plugin <checkout> -record <url> -scrub <file>")
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := execute(ctx, o, output, diagnostics); err != nil {
		fmt.Fprintf(diagnostics, "estate-eks-small: %v\n", err)
		return 1
	}
	return 0
}

// source is what answers the plugin: the replay of the recorded exchanges, or the recorder that forwards to an emulator. One of the two is set.
type source struct {
	handler  http.Handler
	replayed *replay
	recorded *recorder
}

func newSource(o options) (source, error) {
	if o.record != "" {
		upstream, err := localURL(o.record)
		if err != nil {
			return source{}, err
		}
		recorded := newRecorder(upstream)
		return source{handler: recorded, replayed: nil, recorded: recorded}, nil
	}
	// The estate captures add three exchanges to the fixture's (see capture.go). The connection proof lists the cluster alone, from the fixture's exchanges as they are recorded, so it reads none of them.
	directories := []string{o.fixture, o.captures}
	if o.proof {
		directories = directories[:1]
	}
	exchanges, err := loadExchanges(directories...)
	if err != nil {
		return source{}, err
	}
	if len(exchanges) == 0 {
		return source{}, fmt.Errorf("the fixture %s holds no recorded exchange", o.fixture)
	}
	replayed := newReplay(exchanges)
	return source{handler: replayed, replayed: replayed, recorded: nil}, nil
}

// serveLocal serves a handler on a free port of this machine, and returns its address and the function that stops it.
func serveLocal(ctx context.Context, handler http.Handler) (string, func(), error) {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: headerTimeout}
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().String(), func() { _ = server.Close() }, nil
}

// reportCaptured says what a failed recording had kept, to find what the emulator did not answer.
func reportCaptured(recorded *recorder, diagnostics io.Writer) {
	for _, captured := range recorded.captured {
		fmt.Fprintf(diagnostics, "  %s %s %s -> %d\n", captured.Service, captured.Request.Method, captured.Request.Path, captured.Response.Status)
	}
	for _, failure := range recorded.failures {
		fmt.Fprintf(diagnostics, "  %s\n", failure)
	}
}

// checkKubernetes compares what the Kubernetes plugin alone makes of the captures, or with -proof of the connection proof.
func checkKubernetes(ctx context.Context, o options, output, diagnostics io.Writer) error {
	if err := reportRevision(ctx, output, pluginKubernetes, o.kubernetesPlugin); err != nil {
		return err
	}
	if o.proof {
		golden, err := copiedKubernetesKeys(ctx, o.fixture, o.kubernetesPlugin)
		if err != nil {
			return err
		}
		return checkCaptures(o.proofDir, proofFiles{proofKubernetesKeys: golden}, "-proof -update", diagnostics)
	}
	keys, err := kubernetesDeclarations(ctx, o.kubernetesPlugin)
	if err != nil {
		return err
	}
	return checkCaptures(o.captures, map[string][]byte{filepath.Join(pluginKubernetes, "keys.json"): keys}, "-update", diagnostics)
}

func execute(ctx context.Context, o options, output, diagnostics io.Writer) error {
	if o.awsPlugin == "" {
		return checkKubernetes(ctx, o, output, diagnostics)
	}
	manifest, err := readManifest(o.fixture)
	if err != nil {
		return err
	}
	types, err := manifest.awsTypes()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "estate-eks-small-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	binary, err := buildPlugin(ctx, o.awsPlugin, work)
	if err != nil {
		return err
	}
	answers, err := newSource(o)
	if err != nil {
		return err
	}
	address, stop, err := serveLocal(ctx, answers.handler)
	if err != nil {
		return err
	}
	defer stop()

	extraConfig := ""
	if o.proof {
		extraConfig = proofProfile(manifest)
	}
	started, err := startPlugin(ctx, binary, filepath.Join(o.awsPlugin, "plugin.yaml"), "http://"+address, work, extraConfig, o.verbose)
	if err != nil {
		return err
	}
	defer started.kill()
	if o.proof {
		return runProof(ctx, o, proofRun{binary: binary, work: work, extraConfig: extraConfig, plugin: started, replayed: answers.replayed}, output, diagnostics)
	}
	catalog, listings, err := started.list(ctx, types)
	if err != nil {
		if answers.recorded != nil {
			reportCaptured(answers.recorded, diagnostics)
		}
		return err
	}
	for _, listed := range listings {
		fmt.Fprintf(output, "%-28s %2d records, %s\n", listed.Type, len(listed.Records), listed.Coverage)
	}

	if answers.recorded != nil {
		return finishRecording(o, manifest, answers.recorded, output)
	}
	if unmatched := answers.replayed.unmatched; len(unmatched) > 0 {
		return fmt.Errorf("the plugin made %d requests that no recorded exchange answers:\n  %s", len(unmatched), strings.Join(unmatched, "\n  "))
	}
	if !o.update && !o.check {
		return nil
	}
	var kubernetesKeys []byte
	if o.kubernetesPlugin != "" {
		if kubernetesKeys, err = kubernetesDeclarations(ctx, o.kubernetesPlugin); err != nil {
			return err
		}
	}
	files, err := captureFiles(catalog, listings, kubernetesKeys)
	if err != nil {
		return err
	}
	if o.update {
		if files["manifest.json"], err = captureManifest(ctx, o, types, output); err != nil {
			return err
		}
		return updateCaptures(o, files, output)
	}
	if err = reportRevisions(ctx, o, output); err != nil {
		return err
	}
	return checkCaptures(o.captures, files, "-update", diagnostics)
}

// localURL parses the URL of the emulator, and refuses one that is not on this machine: the script never sends a request to AWS.
func localURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("%q is not a URL", raw)
	}
	switch parsed.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return parsed, nil
	}
	return nil, fmt.Errorf("the emulator must be on this machine, and %s is not", parsed.Hostname())
}

// encodeListing writes a listing as the golden file holds it.
func encodeListing(listed listing) ([]byte, error) {
	var out bytes.Buffer
	if err := writeJSONTo(&out, listed); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// firstDifference says where two texts first differ, by line.
func firstDifference(want, got string) string {
	wantLines, gotLines := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(wantLines), len(gotLines)) {
		var w, g string
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if w != g {
			return fmt.Sprintf("line %d: golden %q, listed %q", i+1, strings.TrimSpace(w), strings.TrimSpace(g))
		}
	}
	return "the files are the same"
}

// finishRecording scrubs what the proxy kept, and writes it to the fixture.
func finishRecording(o options, manifest manifest, recorded *recorder, output io.Writer) error {
	if len(recorded.failures) > 0 {
		return fmt.Errorf("the emulator did not answer %d requests:\n  %s", len(recorded.failures), strings.Join(recorded.failures, "\n  "))
	}
	replacements, err := loadScrub(o.scrubFile)
	if err != nil {
		return err
	}
	identity, err := manifest.connection(o.fixture)
	if err != nil {
		return err
	}
	kept, warnings := scrubbed(recorded.captured, replacements, identity)
	for _, warning := range warnings {
		fmt.Fprintln(output, "warning:", warning)
	}
	if err = writeExchanges(o.fixture, kept); err != nil {
		return err
	}
	summary := make(map[string]int)
	for _, e := range kept {
		name := e.Service + " " + e.Operation
		if e.Operation == "" {
			name = e.Service + " " + e.Request.Method + " " + e.Request.Path
		}
		summary[name+" ("+e.Origin+")"]++
	}
	names := make([]string, 0, len(summary))
	for name, count := range summary {
		names = append(names, fmt.Sprintf("%s x%d", name, count))
	}
	slices.Sort(names)
	manifest.set(names, "aws", "recording", "operations")
	manifest.set(replacements.pairs, "aws", "recording", "scrubbedValues")
	fmt.Fprintf(output, "recorded %d exchanges, %d values scrubbed\n", len(kept), replacements.pairs)
	return writeJSON(manifestFile(o.fixture), manifest)
}
