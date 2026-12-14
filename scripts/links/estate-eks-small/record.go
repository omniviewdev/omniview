package main

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

// A scrub is the list of values that the emulator made up, each with the value that the fixture has in its place. The recorded exchanges
// keep none of the first: the account, the identifiers, the host names and the keys of the emulator are replaced in the requests and in
// the responses alike, so that a request that the plugin makes of the fixture's values finds the exchange that was recorded for it.
//
// The file is text, one pair on each line: the word `replace`, the emulator's value and the fixture's value, separated by tabs. A line that
// starts with `#` is a comment. The longest value is replaced first, so that a name that holds an identifier is replaced as a whole.
type scrub struct {
	replacer *strings.Replacer
	pairs    int
}

var (
	timestamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`)
	requestID = regexp.MustCompile(`(<[Rr]equest[Ii]d>)[^<]*(</[Rr]equest[Ii]d>)`)
)

// fixedRequestID is what the request id of every recorded XML response is made: it names a call and no resource.
const fixedRequestID = "11111111-1111-4111-8111-111111111111"

// fixedTime is the instant that every timestamp of the recorded exchanges is given, so that two recordings differ in what the estate is and
// not in when they were made.
const fixedTime = "2026-12-01T09:00:00.000Z"

func loadScrub(path string) (*scrub, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var pairs [][2]string
	scanner := bufio.NewScanner(file)
	for number := 1; scanner.Scan(); number++ {
		line := scanner.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || fields[0] != "replace" || fields[1] == "" {
			return nil, fmt.Errorf("%s:%d: want `replace<TAB>from<TAB>to`", path, number)
		}
		pairs = append(pairs, [2]string{fields[1], fields[2]})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(pairs, func(a, b [2]string) int { return len(b[0]) - len(a[0]) })
	arguments := make([]string, 0, 2*len(pairs))
	for _, pair := range pairs {
		arguments = append(arguments, pair[0], pair[1])
	}
	return &scrub{replacer: strings.NewReplacer(arguments...), pairs: len(pairs)}, nil
}

// scrubbed scrubs the exchanges that the proxy kept, one for each request: a request that was made twice keeps its first exchange, and a
// second that differs is a warning, since a replay can answer a request only one way.
func scrubbed(captured []exchange, replacements *scrub, identity clusterIdentity) ([]exchange, []string) {
	kept := make([]exchange, 0, len(captured))
	seen := make(map[string]int)
	var warnings []string
	for i := range captured {
		e := captured[i]
		replacements.apply(&e)
		handwrite(&e, identity)
		exact, _ := e.keys()
		if at, again := seen[exact]; again {
			if !slices.Equal(kept[at].Response.Body, e.Response.Body) {
				warnings = append(warnings, "the plugin made one request twice and was answered differently: "+exact)
			}
			continue
		}
		seen[exact] = len(kept)
		kept = append(kept, e)
	}
	return kept, warnings
}

// What the fixture of the graph queries holds, which the estate keeps: the web listener refers to both certificates, and the load balancer
// of that listener is the one its Ingresses share.
const (
	sharedBalancerARN = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/k8s-shared-0a1b2c3d4e/50dc6c495c0c9188"
	certificateRSA    = "arn:aws:acm:eu-west-1:111122223333:certificate/11111111-2222-3333-4444-555555555555"
	certificateECDSA  = "arn:aws:acm:eu-west-1:111122223333:certificate/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	// clusterEndpoint stands in the scrub table for the API server that the emulator gives the cluster.
	clusterEndpoint = "@cluster-endpoint@"
)

// handwrite puts the identity of the cluster into the exchanges, and changes the two that the emulator cannot answer as the fixture
// needs. Each change says what it is in the Note of the exchange and marks it handwritten, so that nothing handwritten passes for a
// recording.
//
//   - The emulator gives a cluster no certificate authority, and an endpoint of its own. The endpoint is a value like any other the scrub
//     replaces. The authority is the one of the connection record, so that the cluster and the connection hold the same one.
//   - AWS lists the default certificate of a listener, and the others through DescribeListenerCertificates, which the plugin does not read.
//     The emulator does the same. The web listener of the fixture of the graph queries refers to both of its certificates in its own list,
//     so its response is given the second as a second member.
func handwrite(e *exchange, identity clusterIdentity) {
	body := joinBody(e.Response.ContentType, e.Response.Body)
	body = strings.ReplaceAll(body, clusterEndpoint, identity.Server)
	changed := false
	switch {
	case e.Service == "eks" && e.Request.Path == "/clusters/estate-eks-small":
		const empty = `"data": ""`
		if strings.Contains(body, empty) {
			body = strings.Replace(body, empty, `"data": "`+identity.CertificateAuthorityData+`"`, 1)
			e.Note = "certificateAuthority.data is the authority of the connection record: the emulator answers an empty string"
			changed = true
		}
	case e.Service == "elasticloadbalancing" && e.Operation == "DescribeListeners" && strings.Contains(e.Request.Path+joinBody(e.Request.ContentType, e.Request.Body), url.QueryEscape(sharedBalancerARN)):
		const first = "<CertificateArn>" + certificateRSA + "</CertificateArn></member></Certificates>"
		if strings.Contains(body, first) {
			body = strings.Replace(body, first, "<CertificateArn>"+certificateRSA+"</CertificateArn></member><member><CertificateArn>"+certificateECDSA+"</CertificateArn></member></Certificates>", 1)
			e.Note = "the Certificates of the listener hold the ECDSA certificate as a second member: AWS and the emulator list the default certificate alone"
			changed = true
		}
	}
	e.Response.Body = splitBody(e.Response.ContentType, []byte(body))
	if changed {
		e.Origin = originHandwritten
	}
}

// apply scrubs the text of an exchange.
func (s *scrub) apply(e *exchange) {
	text := func(value string) string {
		return requestID.ReplaceAllString(timestamp.ReplaceAllString(s.replacer.Replace(value), fixedTime), "${1}"+fixedRequestID+"${2}")
	}
	e.Request.Path = s.replacer.Replace(e.Request.Path)
	e.Request.Query = s.replacer.Replace(e.Request.Query)
	e.Request.Target = s.replacer.Replace(e.Request.Target)
	e.Request.Body = splitBody(e.Request.ContentType, []byte(text(joinBody(e.Request.ContentType, e.Request.Body))))
	e.Response.Body = splitBody(e.Response.ContentType, []byte(text(joinBody(e.Response.ContentType, e.Response.Body))))
}
