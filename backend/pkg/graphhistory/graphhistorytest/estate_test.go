package graphhistorytest

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The relationships of the links plan that the estate uses. Graph G5 closes the vocabulary, and G5b renames them in the data in the same change.
func estateRelationships() []string {
	return []string{"runs_on", "backed_by", "authenticates_with", "uses", "same_resource", "member_of"}
}

// estateIngressTypes maps the type names of the fixture of the Ingress proof to the ids of the real plugins that the estate uses.
func estateIngressTypes() map[string]string {
	return map[string]string{
		"ingresses": "k8s:networking.k8s.io/ingresses", "services": "k8s:/services",
		"securitygroups": "vpc::v1::SecurityGroup", "certificates": "acm::v1::Certificate",
		"loadbalancers": "elbv2::v1::LoadBalancer", "listeners": "elbv2::v1::Listener",
	}
}

func loadEstate(t *testing.T) *Estate {
	t.Helper()
	estate, err := LoadEstate()
	require.NoError(t, err)
	return estate
}

func countOf(estate *Estate, plugin, typeID string) int {
	count := 0
	for _, resource := range estate.Resources {
		if resource.Plugin == plugin && resource.Type == typeID {
			count++
		}
	}
	return count
}

// recordedExchange is the part of an exchange file that the tests read.
type recordedExchange struct {
	Origin    string `json:"origin"`
	Note      string `json:"note"`
	Operation string `json:"operation"`
	Response  struct {
		Body []string `json:"body"`
	} `json:"response"`
}

func TestEstateHoldsWhatTheKubernetesPluginHasAndWhatTheAWSPluginListed(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	assert.Equal(t, "111122223333", estate.Account)
	assert.Equal(t, "eu-west-1", estate.Region)
	for typeID, want := range map[string]int{
		"k8s:/nodes": 3, "k8s:/persistentvolumes": 1, "k8s:/serviceaccounts": 1, "k8s:/pods": 1, "k8s:elbv2.k8s.aws/targetgroupbindings": 1,
		"k8s:networking.k8s.io/ingresses": 3, "k8s:/services": 2,
	} {
		assert.Equal(t, want, countOf(estate, pluginKubernetes, typeID), typeID)
	}
	// The types that the plan lists, under the ids of the AWS plugin, and none of the synthetic names of the fixture of the Ingress proof.
	assert.Equal(t, []string{
		"ec2::v1::Instance", "ec2::v1::Volume", "vpc::v1::SecurityGroup", "elbv2::v1::LoadBalancer", "elbv2::v1::TargetGroup", "elbv2::v1::Listener",
		"acm::v1::Certificate", "iam::v1::Role", "ecr::v1::Repository", "cloudwatch::v1::LogGroup", "eks::v1::Cluster", "eks::v1::Nodegroup",
	}, estate.AWSTypes)
	for _, typeID := range estate.AWSTypes {
		assert.Positive(t, countOf(estate, pluginAWS, typeID), typeID)
		assert.NotContains(t, []string{"securitygroups", "loadbalancers", "listeners", "certificates"}, typeID)
	}
	assert.Equal(t, 3, countOf(estate, pluginAWS, "ec2::v1::Instance"))
	assert.Equal(t, 2, countOf(estate, pluginAWS, "acm::v1::Certificate"))
	assert.Equal(t, 3, countOf(estate, pluginAWS, "elbv2::v1::LoadBalancer"))
	for _, resource := range estate.Resources {
		found, ok := estate.Resource(resource.ID())
		require.True(t, ok, resource.ID())
		assert.Equal(t, resource.Name, found.Name)
		assert.True(t, json.Valid(resource.Body), resource.ID())
	}
}

// bodyKeyValue reads a value that a path of a body holds as the normalizer of its kind gives it, which is how the data of the estate says what each
// end of a link holds. The normalizers of the SDK (graph G5b) replace these, and the data does not change: these are what the values were made with.
func bodyKeyValue(kind, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	switch kind {
	case KeyARN, KeyVPCID, KeyELBDNS:
		return normalize(kind, raw)
	case "aws.ec2.instance":
		id := raw[strings.LastIndex(raw, "/")+1:]
		return id, regexp.MustCompile(`^i-[0-9a-f]{8,17}$`).MatchString(id)
	case "aws.ebs.volume":
		return raw, regexp.MustCompile(`^vol-[0-9a-f]{8,17}$`).MatchString(raw)
	case "oci.repository":
		reference, _, _ := strings.Cut(raw, "@")
		if colon := strings.LastIndex(reference, ":"); colon > strings.LastIndex(reference, "/") {
			reference = reference[:colon]
		}
		return strings.ToLower(reference), strings.Contains(reference, "/")
	case "oci.digest":
		_, digest, found := strings.Cut(raw, "@")
		return digest, found && regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(digest)
	case "aws.account":
		// The account is written as it is, or is the fifth part of an ARN.
		if parts := strings.Split(raw, ":"); len(parts) > 4 && parts[0] == "arn" {
			raw = parts[4]
		}
		return raw, regexp.MustCompile(`^[0-9]{12}$`).MatchString(raw)
	case "x509.spki":
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return "", false
		}
		block, _ := pem.Decode(decoded)
		if block == nil {
			return "", false
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", false
		}
		sum := sha256.Sum256(certificate.RawSubjectPublicKeyInfo)
		return hex.EncodeToString(sum[:]), true
	case "http.origin":
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			return "", false
		}
		host := strings.ToLower(parsed.Hostname())
		port := parsed.Port()
		if port == "" || (parsed.Scheme == "https" && port == "443") || (parsed.Scheme == "http" && port == "80") {
			return parsed.Scheme + "://" + host, true
		}
		return parsed.Scheme + "://" + host + ":" + port, true
	}
	return "", false
}

// readKeys returns the values of a kind that a resource holds at a path, normalized.
func readKeys(t *testing.T, estate *Estate, id, kind, fieldPath, split string) []string {
	t.Helper()
	resource, found := estate.Resource(id)
	require.True(t, found, id)
	var body any
	require.NoError(t, json.Unmarshal(resource.Body, &body), id)
	var values []string
	for _, raw := range fieldValues(body, KeyField{Plugin: resource.Plugin, Type: resource.Type, Path: fieldPath, Kind: kind, Relationship: "", Split: split}) {
		if value, ok := bodyKeyValue(kind, raw); ok {
			values = append(values, value)
		}
	}
	return values
}

func TestEstateLinksNameAPlanRowAKindAndTheValueThatEachEndHolds(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	require.NotEmpty(t, estate.Links)
	phases := make(map[string]int)
	relationships := estateRelationships()
	for _, link := range estate.Links {
		name := link.From + " -> " + link.To
		assert.NotEmpty(t, link.Plan, name)
		assert.NotEmpty(t, link.Phase, name)
		assert.Contains(t, relationships, link.Relationship, name)
		assert.Contains(t, []string{"strong", "weak"}, link.Strength, name)
		require.NotEmpty(t, link.Via, name)
		kinds := make([]string, 0, len(link.Keys))
		for _, key := range link.Keys {
			kinds = append(kinds, key.Kind)
			// Each end reads the value at its own path of its own body, and both read the one value that the data says.
			assert.Contains(t, readKeys(t, estate, link.From, key.Kind, key.FromPath, key.Split), key.Value, name+" at "+key.FromPath)
			assert.Contains(t, readKeys(t, estate, link.To, key.Kind, key.ToPath, ""), key.Value, name+" at "+key.ToPath)
		}
		assert.Equal(t, link.Via, kinds, name)
		assert.NotEqual(t, link.From, link.To, "a resource never links to itself")
		phases[link.Phase]++
	}
	// The Ingress proof is graph G5b's, the declarations of the types are L3's, and the connections of the cluster and the account are L5's.
	assert.Equal(t, map[string]int{"G5b": 20, "L3": 7, "L5": 4}, phases)
}

// ingressHalf is the fixture of the Ingress proof run over the resources of the estate: its own engine, given the types of the real plugins.
func ingressHalf(estate *Estate) *IngressFixture {
	ingressTypes := estateIngressTypes()
	var fields []KeyField
	for _, field := range NewIngressFixture().Fields() {
		field.Type = ingressTypes[field.Type]
		fields = append(fields, field)
	}
	typeIDs := make([]string, 0, len(ingressTypes))
	for _, typeID := range ingressTypes {
		typeIDs = append(typeIDs, typeID)
	}
	var resources []IngressResource
	for _, resource := range estate.Resources {
		if slices.Contains(typeIDs, resource.Type) {
			resources = append(resources, resource)
		}
	}
	return &IngressFixture{resources: resources, fields: fields}
}

func TestEstateIngressHalfGivesTheLinksOfTheFixtureOfTheIngressProof(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	fixture := NewIngressFixture()
	ingressTypes := estateIngressTypes()

	// The Ingresses and Services are those of the fixture, with the ids of the real Kubernetes plugin.
	for _, want := range fixture.Resources() {
		if want.Plugin != pluginKubernetes {
			continue
		}
		got, ok := estate.Resource(want.Plugin + "/" + ingressTypes[want.Type] + "/" + want.Name)
		require.True(t, ok, want.ID())
		assert.Equal(t, want.Scope, got.Scope, want.ID())
		assert.Equal(t, want.Labels, got.Labels, want.ID())
		assert.JSONEq(t, string(want.Body), string(got.Body), want.ID())
	}

	// The AWS side is what the plugin listed, so the key paths of the fixture read it: the same links come out, and the same references stay
	// unresolved, from the estate as from the fixture.
	engine := ingressHalf(estate)
	toEstate := func(id string) string {
		resource, _ := fixture.Resource(id)
		return resource.Plugin + "/" + ingressTypes[resource.Type] + "/" + resource.Name
	}
	type triple struct{ from, to, kind string }
	var want, got, listed []triple
	for _, link := range fixture.Links() {
		want = append(want, triple{toEstate(link.From), toEstate(link.To), link.Kind})
	}
	for _, link := range engine.Links() {
		got = append(got, triple{link.From, link.To, link.Kind})
	}
	for _, link := range estate.Links {
		if link.Phase == "G5b" {
			listed = append(listed, triple{link.From, link.To, link.Via[0]})
		}
	}
	less := func(a, b triple) int {
		return strings.Compare(a.from+"\x00"+a.to+"\x00"+a.kind, b.from+"\x00"+b.to+"\x00"+b.kind)
	}
	slices.SortFunc(want, less)
	slices.SortFunc(listed, less)
	assert.Equal(t, want, got, "the estate's AWS bodies give the links that the fixture of the Ingress proof gives")
	assert.Equal(t, want, listed, "the expected links of the Ingress proof are the links of the fixture")

	wantDangling := make(map[string][]string)
	for id, values := range fixture.Dangling() {
		wantDangling[toEstate(id)] = values
	}
	gotDangling := make(map[string][]string)
	for id, values := range engine.Dangling() {
		gotDangling[id] = values
	}
	assert.Equal(t, wantDangling, gotDangling)
	listedDangling := make(map[string][]string)
	for _, reference := range estate.Unmatched {
		if reference.Kind != "oci.digest" {
			listedDangling[reference.From] = append(listedDangling[reference.From], reference.Value)
		}
	}
	assert.Equal(t, wantDangling, listedDangling)
}

func TestEstateAWSSideIsWhatTheRealPluginListedFromRecordedResponses(t *testing.T) {
	t.Parallel()
	var manifest struct {
		Goldens struct {
			AWSCommit string   `json:"awsCommit"`
			SDK       string   `json:"sdk"`
			Types     []string `json:"types"`
		} `json:"goldens"`
		AWS struct {
			Types     []string `json:"types"`
			Recording struct {
				Operations []string `json:"operations"`
			} `json:"recording"`
		} `json:"aws"`
	}
	raw, err := fs.ReadFile(estateFiles, path.Join(estateRoot, "manifest.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &manifest))
	assert.Regexp(t, `^[0-9a-f]{40}$`, manifest.Goldens.AWSCommit, "the manifest says which AWS commit made the goldens")
	assert.NotEmpty(t, manifest.Goldens.SDK)
	assert.Equal(t, manifest.AWS.Types, manifest.Goldens.Types)

	exchanges := map[string][]recordedExchange{}
	files, err := fs.Glob(estateFiles, path.Join(estateRoot, "aws/exchanges/*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	handwritten := 0
	for _, file := range files {
		contents, readErr := fs.ReadFile(estateFiles, file)
		require.NoError(t, readErr)
		var list []recordedExchange
		require.NoError(t, json.Unmarshal(contents, &list), file)
		exchanges[path.Base(file)] = list
		for _, exchange := range list {
			assert.Contains(t, []string{"floci", "handwritten"}, exchange.Origin, file)
			if exchange.Origin == "handwritten" {
				handwritten++
				assert.NotEmpty(t, exchange.Note, "a handwritten response says what was written: "+file)
			}
		}
		// Nothing the emulator made up is left in what was recorded.
		for _, forbidden := range []string{"000000000000", "localhost", "floci.io"} {
			assert.NotContains(t, string(contents), forbidden, file)
		}
	}
	// Two responses are handwritten: the web listener lists both of its certificates, and the cluster has the authority of the connection. The
	// manifest names them, so that nothing handwritten passes for a recording.
	assert.Equal(t, 2, handwritten)
	named := 0
	for _, operation := range manifest.AWS.Recording.Operations {
		if strings.Contains(operation, "(handwritten)") {
			named++
		}
	}
	assert.Equal(t, 2, named)

	// The reservations of DescribeInstances keep the account that owns them, and the list of the plugin drops it: the gap that L3 closes.
	var owners []string
	for _, exchange := range exchanges["ec2.json"] {
		if exchange.Operation == "DescribeInstances" {
			for _, match := range regexp.MustCompile(`<reservationId>[^<]*</reservationId><ownerId>([^<]*)</ownerId>`).FindAllStringSubmatch(strings.Join(exchange.Response.Body, ""), -1) {
				owners = append(owners, match[1])
			}
		}
	}
	assert.Equal(t, []string{"111122223333", "111122223333", "111122223333"}, owners)
	estate := loadEstate(t)
	for _, resource := range estate.Resources {
		if resource.Type == "ec2::v1::Instance" {
			var body map[string]any
			require.NoError(t, json.Unmarshal(resource.Body, &body))
			assert.NotContains(t, body, "OwnerId", "the plugin lists an instance without the owner of its reservation")
			assert.Contains(t, body, "InstanceId")
		}
	}
}

func TestEstateConnectionAndClusterHoldTheSameServerAndAuthority(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	var record struct {
		Kubeconfig struct {
			CurrentContext string `json:"current-context"`
			Clusters       []struct {
				Cluster struct {
					Server string `json:"server"`
					CA     string `json:"certificate-authority-data"`
				} `json:"cluster"`
			} `json:"clusters"`
			Users []struct {
				User struct {
					Exec struct {
						Command string   `json:"command"`
						Args    []string `json:"args"`
					} `json:"exec"`
				} `json:"user"`
			} `json:"users"`
		} `json:"kubeconfig"`
	}
	require.NoError(t, json.Unmarshal(estate.Connection.Body, &record))
	require.Len(t, record.Kubeconfig.Clusters, 1)
	require.Len(t, record.Kubeconfig.Users, 1)
	exec := record.Kubeconfig.Users[0].User.Exec
	assert.Equal(t, "aws", exec.Command)
	assert.Equal(t, []string{"eks", "get-token", "--cluster-name", "estate-eks-small"}, slices.DeleteFunc(slices.Clone(exec.Args), func(arg string) bool {
		return arg == "--region" || arg == "eu-west-1" || arg == "--output" || arg == "json"
	}))
	assert.Equal(t, "arn:aws:eks:eu-west-1:111122223333:cluster/estate-eks-small", record.Kubeconfig.CurrentContext)

	cluster, found := estate.Resource("aws/eks::v1::Cluster/estate-eks-small")
	require.True(t, found)
	var listed struct {
		Endpoint             string `json:"endpoint"`
		CertificateAuthority struct {
			Data string `json:"data"`
		} `json:"certificateAuthority"`
		Arn string `json:"arn"`
	}
	require.NoError(t, json.Unmarshal(cluster.Body, &listed))
	assert.Equal(t, record.Kubeconfig.Clusters[0].Cluster.Server, listed.Endpoint, "the connection's server is the endpoint of the cluster")
	assert.Equal(t, record.Kubeconfig.Clusters[0].Cluster.CA, listed.CertificateAuthority.Data, "the connection's authority is the authority of the cluster")
	assert.Equal(t, estate.Connection.ID, listed.Arn)

	// The authority is a certificate authority that was made for the fixture, and the data holds no private key.
	decoded, err := base64.StdEncoding.DecodeString(listed.CertificateAuthority.Data)
	require.NoError(t, err)
	assert.NotContains(t, string(decoded), "PRIVATE KEY")
	block, _ := pem.Decode(decoded)
	require.NotNil(t, block)
	certificate, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.True(t, certificate.IsCA)
	assert.Equal(t, "estate-eks-small-ca", certificate.Subject.CommonName)
}

// The second connection is another context on the very cluster entry of the first, with another user, and the connection of the account says the
// account of the estate.
func TestEstateConnectionsAreTwoContextsOfOneClusterAndItsAccount(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	type kubeconfig struct {
		Kubeconfig struct {
			Clusters []any `json:"clusters"`
			Users    []any `json:"users"`
		} `json:"kubeconfig"`
	}
	var first, second kubeconfig
	require.NoError(t, json.Unmarshal(estate.Connection.Body, &first))
	require.NoError(t, json.Unmarshal(estate.SecondConnection.Body, &second))
	require.Len(t, second.Kubeconfig.Clusters, 1)
	assert.Equal(t, first.Kubeconfig.Clusters, second.Kubeconfig.Clusters, "one cluster entry")
	assert.NotEqual(t, first.Kubeconfig.Users, second.Kubeconfig.Users, "another user")
	assert.NotEqual(t, estate.Connection.ID, estate.SecondConnection.ID)

	var cloud struct {
		Account string `json:"account"`
	}
	require.NoError(t, json.Unmarshal(estate.CloudConnection.Body, &cloud))
	assert.Equal(t, estate.Account, cloud.Account)
	for _, connection := range estate.Connections() {
		node, found := estate.Resource(connection.ResourceID())
		require.True(t, found, connection.ResourceID())
		assert.Equal(t, connection.Plugin+"/"+connection.ID, node.Name)
	}
}

func TestEstateNamesTheReferencesThatNothingHoldsAndTheLinksThatAreUndecided(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	held := make(map[string]bool)
	for _, link := range estate.Links {
		for _, key := range link.Keys {
			held[key.Kind+"\x00"+key.Value] = true
		}
	}
	for _, reference := range estate.Unmatched {
		_, found := estate.Resource(reference.From)
		assert.True(t, found, reference.From)
		assert.NotEmpty(t, reference.Note, reference.From)
		assert.False(t, held[reference.Kind+"\x00"+reference.Value], "an unmatched reference is held by nothing: "+reference.Value)
	}
	// The Pod refers to the digest of its image, and nothing of the estate holds it: it lists no ECR image.
	digests := 0
	for _, reference := range estate.Unmatched {
		if reference.Kind == "oci.digest" {
			digests++
			assert.Equal(t, "kubernetes/k8s:/pods/web-5d8f7c9b6d-x2k4p", reference.From)
			assert.Contains(t, readKeys(t, estate, reference.From, reference.Kind, reference.FromPath, ""), reference.Value)
		}
	}
	assert.Equal(t, 1, digests)
	assert.Zero(t, countOf(estate, pluginAWS, "ecr::v1::Image"))

	// The node group and the log group are recorded, and the links to them are no expected link.
	require.Len(t, estate.Undecided, 2)
	for _, pair := range estate.Undecided {
		_, fromFound := estate.Resource(pair.From)
		_, toFound := estate.Resource(pair.To)
		assert.True(t, fromFound && toFound, pair.From+" "+pair.To)
		assert.Contains(t, pair.Note, "undecided, L3 settles")
		for _, link := range estate.Links {
			assert.False(t, link.From == pair.From && link.To == pair.To, "an undecided link is not an expected one")
		}
	}
}

func TestEstateNamesFiveResourcesAndTheTwoWaysOfRecordingThem(t *testing.T) {
	t.Parallel()
	estate := loadEstate(t)
	require.Len(t, estate.Relationships.Resources, 5)
	for _, id := range estate.Relationships.Resources {
		_, found := estate.Resource(id)
		require.True(t, found, id)
		linked := slices.ContainsFunc(estate.Links, func(link EstateLink) bool { return link.From == id || link.To == id })
		assert.True(t, linked, "a resource whose Relationships section is asserted makes a link: "+id)
	}
	assert.Equal(t, "kubernetes/k8s:networking.k8s.io/ingresses/web", estate.Relationships.Resources[2], "the Ingress shop/web")

	live, err := estate.Populations("aws-live-only")
	require.NoError(t, err)
	recorded, err := estate.Populations("aws-recorded")
	require.NoError(t, err)
	for _, population := range live {
		assert.Equal(t, pluginKubernetes, population.Plugin, "nothing of AWS is listed to the seam in this mode")
	}
	awsTypes := make(map[string]bool)
	for _, population := range recorded {
		if population.Plugin == pluginAWS {
			awsTypes[population.Type] = true
		}
	}
	assert.Len(t, awsTypes, len(estate.AWSTypes), "every AWS type of the estate is listed in this mode")
	assert.Len(t, recorded, len(live)+len(awsTypes))
	_, err = estate.Populations("nothing")
	assert.Error(t, err)
}
