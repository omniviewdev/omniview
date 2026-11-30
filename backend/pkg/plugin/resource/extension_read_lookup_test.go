package resource

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// serviceNeighborPage is the page the owner of a Service returns for one with `pods` Pods behind one EndpointSlice and
// one Ingress, in the shape the Kubernetes plugin returns: the slice, the Ingress, then one row for each Pod that cites
// the slice that proves it and the Pod itself. Slices and Ingresses are the sibling family, Pods the related one.
func serviceNeighborPage(in extensionread.Request, pods int) extensionread.Page {
	related, sibling := in.Sources[1], in.Sources[2]
	ref := func(target resourcev2.ReadTarget, id string) resourcev2.ResourceReference {
		return sourceTestRecord(target, id, id+"-uid").Reference
	}
	slice, ingress := ref(sibling, "slice"), ref(sibling, "ingress")
	rows := []extensionread.Candidate{readCandidate("slice", slice, slice), readCandidate("ingress", ingress, ingress)}
	for i := range pods {
		name := "pod-" + strconv.Itoa(i)
		rows = append(rows, readCandidate(name, slice, ref(related, name)))
	}
	return extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType, brokerSiblingType}, Coverage: "complete", Rows: rows}
}

func serviceNeighbors(pods int, omitted ...string) func(extensionread.Request) extensionread.Page {
	return func(in extensionread.Request) extensionread.Page {
		page := serviceNeighborPage(in, pods)
		page.Rows = slices.DeleteFunc(page.Rows, func(row extensionread.Candidate) bool {
			label, _ := row.Row["label"].(string)
			return slices.Contains(omitted, label)
		})
		return page
	}
}

// newServiceFixture serves such pages. Its policy certifies every Get in a family's scope, as the local UI's policy does,
// so only the owner's own rights and the host's bounds can make a read partial.
func newServiceFixture(t *testing.T, page func(extensionread.Request) extensionread.Page) *brokerFixture {
	t.Helper()
	f := newBrokerFixture(t)
	f.policy.all.Store(true)
	f.provider.families = []string{brokerRootType, brokerRelatedType, brokerSiblingType}
	f.provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		return page(in), nil
	}
	return f
}

func rowLabels(page *ExtensionReadPage) []string {
	labels := make([]string, 0, len(page.Rows))
	for _, row := range page.Rows {
		label, _ := row["label"].(string)
		labels = append(labels, label)
	}
	return labels
}

func podLabels(from, to int) []string {
	labels := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		labels = append(labels, "pod-"+strconv.Itoa(i))
	}
	return labels
}

func TestExtensionReadVerifiesEveryNeighborOfAnOrdinaryRead(t *testing.T) {
	for _, pods := range []int{10, 60, 120} {
		t.Run(strconv.Itoa(pods)+" Pods", func(t *testing.T) {
			f := newServiceFixture(t, serviceNeighbors(pods))
			result := f.read()
			require.Equal(t, "ready", result.State)
			require.NotNil(t, result.Page)
			require.Len(t, result.Page.Rows, pods+2)
			require.Equal(t, append([]string{"slice", "ingress"}, podLabels(0, pods)...), rowLabels(result.Page))
			require.Equal(t, "complete", result.Page.Coverage)
			require.False(t, result.Page.Truncated)
			require.Equal(t, pods, f.provider.getsOf(brokerRelatedType), "one Get for each Pod")
			require.Equal(t, 2, f.provider.getsOf(brokerSiblingType), "one Get for the slice and one for the Ingress, however many rows cite the slice")
		})
	}
}

// A page that holds one row too many proves the cut only with a neighbor that was verified as well.
func TestExtensionReadProvesTheRowCapWithAVerifiedNeighbor(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(maxRelatedRows-1)) // the slice, the Ingress and 127 Pods: 129 candidates
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Len(t, result.Page.Rows, maxRelatedRows)
	require.True(t, result.Page.Truncated)
	require.Equal(t, "complete", result.Page.Coverage, "the cut is the row cap, not work that ran out")
	require.Equal(t, maxRelatedRows+1, f.provider.getsOf(brokerRelatedType)+f.provider.getsOf(brokerSiblingType))
}

func TestExtensionReadOmitsADeniedNeighborAmongMany(t *testing.T) {
	const pods = 60
	refused := []string{"pod-7", "pod-8", "pod-9", "pod-10"}
	control := newServiceFixture(t, serviceNeighbors(pods, refused...)).read()
	require.Equal(t, "ready", control.State)
	require.Len(t, control.Page.Rows, pods+2-len(refused))
	require.Equal(t, "complete", control.Page.Coverage)

	t.Run("the owner's own rights refuse it", func(t *testing.T) {
		f := newServiceFixture(t, serviceNeighbors(pods))
		f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
			a := get.Reference.Address
			switch a.ID {
			case "pod-7":
				return resourcev2.Record{}, true, resourcev2.NewError("PERMISSION_DENIED", "private denial reason")
			case "pod-8":
				return resourcev2.Record{}, true, resourcev2.NewError("UNAUTHENTICATED", "private denial reason")
			case "pod-9":
				return resourcev2.Record{}, true, resourcev2.NewError("NOT_FOUND", "gone")
			case "pod-10": // the name now belongs to another object
				replacement := "replacement"
				record := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
				record.Reference.Incarnation = &replacement
				return record, true, nil
			}
			return resourcev2.Record{}, false, nil
		}
		require.Equal(t, control, f.read(), "every other neighbor is returned, in order, with the coverage of a read that never saw them")
		require.Equal(t, pods, f.provider.getsOf(brokerRelatedType), "a refused neighbor was asked for like any other")
	})

	t.Run("the host's own policy refuses it", func(t *testing.T) {
		// Without a policy that covers the family, no read is complete: the denial changes nothing else a contributor sees.
		partial := newServiceFixture(t, serviceNeighbors(pods))
		partial.policy.all.Store(false)
		partialControl := partial.read()
		require.Equal(t, "partial", partialControl.Page.Coverage)

		f := newServiceFixture(t, func(in extensionread.Request) extensionread.Page {
			page := serviceNeighborPage(in, pods)
			secret := sourceTestRecord(in.Sources[1], "secret", "secret-uid").Reference
			page.Rows = slices.Insert(page.Rows, 30, readCandidate("secret", page.Rows[0].Evidence[0], secret))
			return page
		})
		f.policy.all.Store(false)
		require.Equal(t, partialControl, f.read())
		require.Zero(t, f.provider.deniedLookups.Load(), "an object the policy refuses is never asked for")
	})
}

// An answer that is not the cited object is acquisition that failed, not a denial: coverage says so.
func TestExtensionReadAnAnswerThatIsNotTheObjectLeavesCoveragePartial(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(60))
	f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		if get.Reference.Address.ID != "pod-11" {
			return resourcev2.Record{}, false, nil
		}
		record := canonicalTestRecord("another", "west", get.Reference.Address.Type, "pod-11")
		record.Reference.Incarnation = get.Reference.Incarnation
		return record, true, nil
	}
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, append([]string{"slice", "ingress"}, slices.Concat(podLabels(0, 11), podLabels(12, 60))...), rowLabels(result.Page))
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated)
}

func TestExtensionReadDeniedFamilyIsPartialAndNeverLookedUp(t *testing.T) {
	f := newBrokerFixture(t)
	f.policy.all.Store(true)
	f.provider.families = []string{brokerRootType, brokerSiblingType, brokerRestrictedType}
	f.provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		sibling := in.Sources[1]
		slice := sourceTestRecord(sibling, "slice", "slice-uid").Reference
		ingress := sourceTestRecord(sibling, "ingress", "ingress-uid").Reference
		rows := []extensionread.Candidate{readCandidate("slice", slice, slice), readCandidate("ingress", ingress, ingress)}
		// An owner that cites the family it was refused anyway, without declaring it as examined.
		for i := range 60 {
			uid := "uid"
			name := "pod-" + strconv.Itoa(i)
			pod := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: brokerOwnerID, Authority: "west", Type: brokerRestrictedType, ID: name, Scope: []resourcev2.ScopeEntry{}}, Incarnation: &uid}
			rows = append(rows, readCandidate(name, slice, pod))
		}
		return extensionread.Page{Sources: []string{brokerRootType, brokerSiblingType}, Coverage: "complete", Rows: rows}, nil
	}
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, []string{"slice", "ingress"}, rowLabels(result.Page))
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated)
	require.Zero(t, f.provider.getsOf(brokerRestrictedType))
}

// The bound holds however the owner cites: rows that each need two objects the window does not observe are verified in
// order until the budget is spent, and the read says it stopped.
func TestExtensionReadStopsVerifyingAtTheBudgetAndSaysSo(t *testing.T) {
	f := newServiceFixture(t, func(in extensionread.Request) extensionread.Page {
		related, sibling := in.Sources[1], in.Sources[2]
		rows := make([]extensionread.Candidate, 0, maxRelatedRows+1)
		for i := range maxRelatedRows + 1 {
			name := strconv.Itoa(i)
			rows = append(rows, readCandidate("row-"+name, sourceTestRecord(related, "pod-"+name, "uid").Reference, sourceTestRecord(sibling, "slice-"+name, "uid").Reference))
		}
		return extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType, brokerSiblingType}, Coverage: "complete", Rows: rows}
	})
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, maxEvidenceLookups, f.provider.getsOf(brokerRelatedType)+f.provider.getsOf(brokerSiblingType), "no more Gets than the budget")
	require.Len(t, result.Page.Rows, maxEvidenceLookups/2, "a row whose second object was not verified is not disclosed")
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated, "work that ran out cannot prove an extra authorized row")
}
