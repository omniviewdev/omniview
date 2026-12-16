package graphquery

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The answers of a history to a path, an explanation, a diff and a find by labels, a key or a name that the hub must refuse, and the ones it must show. The history lies here as it
// does for every other read (see lying_test.go): the reads are held to what they asked and to what the caller may read, and an answer that goes outside either is the fault of the
// history.

func askPath(request PathRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.From, request.To = f.pod("web-0"), f.pod("web-1")
		_, err := f.hub.Path(agentRead(f.ctx, f.t, OperationPath), f.principal, request)
		return err
	}
}

func askExplain(request ExplainRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.From, request.To = f.pod("web-0"), f.pod("web-1")
		_, err := f.hub.Explain(agentRead(f.ctx, f.t, OperationExplain), f.principal, request)
		return err
	}
}

func askDiff(request DiffRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target, request.From = f.pod("web-0"), Instant(f.began)
		_, err := f.hub.Diff(agentRead(f.ctx, f.t, OperationDiff), f.principal, request)
		return err
	}
}

func askFindBy(request FindRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target = f.connection()
		_, err := f.hub.Find(f.ctx, f.principal, request)
		return err
	}
}

func setRef(f *fixture) graphhistory.Ref {
	return graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
}

func nodeRef(f *fixture) graphhistory.Ref {
	return graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}
}

func liveNode(ref graphhistory.Ref, depth int) graphhistory.Node {
	return graphhistory.Node{Ref: ref, Depth: depth, State: graphhistory.NodeLive}
}

// storedOn is a relationship that its holder stores towards its target: the replica set owns the pod, so the pod holds it in the inverse sense.
func storedOn(holder, target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Link {
	return graphhistory.Link{Source: holder, Target: target, Relationship: relationship, Sense: sense, Label: "", From: "1700000000000002"}
}

// throughTheSet is the chain from the first pod to the second through the replica set that owns both, as the history answers a path of two relationships: each pod holds the
// relationship in the inverse sense, so that it is crossed against the way it was stored, and in its sense only from the set.
func throughTheSet(f *fixture) graphhistory.PathResult {
	return graphhistory.PathResult{
		Found: true,
		Nodes: []graphhistory.Node{liveNode(podOf(f, "web-0"), 0), liveNode(setRef(f), 1), liveNode(podOf(f, "web-1"), 2)},
		Links: []graphhistory.Link{
			storedOn(podOf(f, "web-0"), setRef(f), "owns", graphhistory.SenseInverse),
			storedOn(podOf(f, "web-1"), setRef(f), "owns", graphhistory.SenseInverse),
		},
	}
}

func pathAnswer(change func(*fixture, *graphhistory.PathResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.path = func(graphhistory.PathQuery) (graphhistory.PathResult, error) {
			answered := throughTheSet(f)
			change(f, &answered)
			return answered, nil
		}
	}
}

func pathCase(name string, request PathRequest, code string, change func(*fixture, *graphhistory.PathResult)) lie {
	return lie{name: name, answer: pathAnswer(change), call: askPath(request), code: code}
}

func pathLies() []lie {
	any2 := PathRequest{Direction: PathAny, Hops: 2}
	return []lie{
		pathCase("a path that is within what was asked", any2, showsAnswer, func(*fixture, *graphhistory.PathResult) {}),
		pathCase("a path that begins at another resource", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Nodes[0] = liveNode(nodeRef(f), 0)
		}),
		pathCase("a path that ends at another resource", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Nodes[2] = liveNode(nodeRef(f), 2)
		}),
		pathCase("a path that crosses more relationships than the hops", PathRequest{Direction: PathAny, Hops: 1}, internalFault, func(*fixture, *graphhistory.PathResult) {}),
		pathCase("a path whose nodes are not in the places of its crossings", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) {
			out.Nodes[1].Depth = 2
		}),
		pathCase("a path that visits a resource twice", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Nodes[1] = liveNode(podOf(f, "web-0"), 1)
			out.Links[0] = storedOn(podOf(f, "web-0"), podOf(f, "web-0"), "owns", graphhistory.SenseForward)
		}),
		pathCase("a path with a relationship that does not join its resources", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Links[1] = storedOn(podOf(f, "web-1"), nodeRef(f), "runs_on", graphhistory.SenseForward)
		}),
		pathCase("a path that crosses a relationship against its sense when it was to go down", PathRequest{Direction: PathDown, Hops: 2}, internalFault,
			func(*fixture, *graphhistory.PathResult) {}),
		pathCase("a path that crosses a relationship that was not asked for", PathRequest{Direction: PathAny, Hops: 2, Relationships: []string{"runs_on"}}, internalFault,
			func(*fixture, *graphhistory.PathResult) {}),
		pathCase("a path that crosses a relationship with a sense that is none", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) {
			out.Links[0].Sense = "sideways"
		}),
		pathCase("a path that crosses a link that keys made", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) {
			out.Links[0].Via = &graphhistory.LinkVia{Kind: "id", Rule: "rule", Strength: graphhistory.KeyStrong}
		}),
		pathCase("a path with links that keys could have made", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) {
			out.LinkCuts = []graphhistory.LinkCut{{Rule: "rule", Count: 1}}
		}),
		pathCase("a path through a resource the caller may not read", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Nodes[1] = liveNode(outsideRef(f), 1)
		}),
		pathCase("a path through a resource of another environment", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Nodes[1] = liveNode(elsewhereRef(f), 1)
		}),
		pathCase("a path that names a population the caller may not read in its coverage", any2, internalFault, func(f *fixture, out *graphhistory.PathResult) {
			out.Coverage = unobserved(secretsPopulation(f))
		}),
		pathCase("a path with a link beyond the reach that was not asked for", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) {
			out.Nodes[1].Beyond = []graphhistory.BeyondLink{{Kind: "id", Rule: "rule", Strength: graphhistory.KeyStrong, Environment: "", Type: "secrets"}}
		}),
		pathCase("a path that is not found and holds resources", any2, internalFault, func(_ *fixture, out *graphhistory.PathResult) { out.Found = false }),
		pathCase("a path that is not found and holds nothing", any2, showsAnswer, func(_ *fixture, out *graphhistory.PathResult) {
			*out = graphhistory.PathResult{Found: false}
		}),
	}
}

func explainAnswer(answer func(*fixture) (graphhistory.PathResult, error)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.path = func(graphhistory.PathQuery) (graphhistory.PathResult, error) { return answer(f) }
	}
}

func explainLies() []lie {
	return []lie{
		{
			name: "a chain that is longer than the hops of an explanation",
			answer: explainAnswer(func(f *fixture) (graphhistory.PathResult, error) {
				return throughTheSet(f), nil
			}),
			call: askExplain(ExplainRequest{}),
			code: internalFault,
		},
		{
			name: "a chain that is within the hops of an explanation",
			answer: explainAnswer(func(f *fixture) (graphhistory.PathResult, error) {
				return throughTheSet(f), nil
			}),
			call: askExplain(ExplainRequest{Hops: 2}),
			code: showsAnswer,
		},
		{
			name: "an explanation of two resources of which the history knows none",
			answer: explainAnswer(func(*fixture) (graphhistory.PathResult, error) {
				return graphhistory.PathResult{}, graphhistory.ErrNotFound
			}),
			call: askExplain(ExplainRequest{}),
			code: showsAnswer,
		},
		{
			name: "an explanation whose search found no chain and names a population the caller may not read",
			answer: explainAnswer(func(f *fixture) (graphhistory.PathResult, error) {
				return graphhistory.PathResult{Coverage: unobserved(secretsPopulation(f))}, nil
			}),
			call: askExplain(ExplainRequest{}),
			code: internalFault,
		},
	}
}

// afterBegan is an instant of a number of microseconds after the instant a difference of the fixture is read from.
func afterBegan(f *fixture, microseconds int64) graphhistory.Instant {
	began, err := f.began.Micros()
	if err != nil {
		panic(err)
	}
	return graphhistory.InstantFromMicros(began + microseconds)
}

func diffAnswer(nodes func(*fixture) []graphhistory.NodeChange, links func(*fixture) []graphhistory.LinkChange) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.diff = func(graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
			return graphhistory.DiffResult{Nodes: nodes(f), Links: links(f)}, nil
		}
	}
}

func modifiedAt(ref func(*fixture) graphhistory.Ref, at func(*fixture) graphhistory.Instant, depth int) func(*fixture) []graphhistory.NodeChange {
	return func(f *fixture) []graphhistory.NodeChange {
		return []graphhistory.NodeChange{{Kind: graphhistory.ChangeModified, At: at(f), Ref: ref(f), Depth: depth}}
	}
}

func web0(f *fixture) graphhistory.Ref { return podOf(f, "web-0") }

func soon(f *fixture) graphhistory.Instant { return afterBegan(f, 10) }

func linkChange(kind graphhistory.ChangeKind, link graphhistory.Link, depth int) func(*fixture) []graphhistory.LinkChange {
	return func(f *fixture) []graphhistory.LinkChange {
		return []graphhistory.LinkChange{{Kind: kind, At: soon(f), Link: link, Depth: depth}}
	}
}

func diffLies() []lie {
	walk := DiffRequest{Up: 1, Down: 1}
	return []lie{
		{name: "a difference that is within what was asked", answer: diffAnswer(modifiedAt(web0, soon, 0), noLinkChanges), call: askDiff(walk), code: showsAnswer},
		{
			name:   "a difference at or before the instant it is read from",
			answer: diffAnswer(modifiedAt(web0, func(f *fixture) graphhistory.Instant { return f.began }, 0), noLinkChanges), call: askDiff(walk), code: internalFault,
		},
		{
			name:   "a difference after the instant it is read to",
			answer: diffAnswer(modifiedAt(web0, func(f *fixture) graphhistory.Instant { return afterBegan(f, 20) }, 0), noLinkChanges),
			call: func(f *fixture) error {
				_, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began), To: Instant(afterBegan(f, 10))})
				return err
			},
			code: internalFault,
		},
		{name: "a difference further down than the walk goes", answer: diffAnswer(modifiedAt(nodeRef, soon, 2), noLinkChanges), call: askDiff(walk), code: internalFault},
		{name: "a difference further up than the walk goes", answer: diffAnswer(modifiedAt(setRef, soon, -1), noLinkChanges), call: askDiff(DiffRequest{Down: 1}), code: internalFault},
		{name: "a difference of another readable resource at the root", answer: diffAnswer(modifiedAt(nodeRef, soon, 0), noLinkChanges), call: askDiff(DiffRequest{}), code: internalFault},
		{name: "a difference of the root at another depth", answer: diffAnswer(modifiedAt(web0, soon, 1), noLinkChanges), call: askDiff(walk), code: internalFault},
		{
			name: "a difference of a key of another resource on a root-only read",
			answer: func(f *fixture, l *liar) {
				l.diff = func(graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
					return graphhistory.DiffResult{Keys: []graphhistory.KeyChange{{Kind: graphhistory.ChangeAdded, At: soon(f), Ref: nodeRef(f), Key: graphhistory.Key{Kind: "id", Value: "one"}}}}, nil
				}
			},
			call: askDiff(DiffRequest{}), code: internalFault,
		},
		{
			name: "a difference of a link to another resource on a root-only read",
			answer: func(f *fixture, l *liar) {
				diffAnswer(noNodeChanges, linkChange(graphhistory.ChangeAdded, storedOn(web0(f), nodeRef(f), "runs_on", graphhistory.SenseForward), 0))(f, l)
			},
			call: askDiff(DiffRequest{}), code: internalFault,
		},
		{
			name: "a difference of a link at zero with neither end at the root",
			answer: func(f *fixture, l *liar) {
				diffAnswer(noNodeChanges, linkChange(graphhistory.ChangeAdded, storedOn(setRef(f), nodeRef(f), "uses", graphhistory.SenseForward), 0))(f, l)
			},
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a difference of an unrequested relationship after a requested one",
			answer: diffAnswer(noNodeChanges, func(f *fixture) []graphhistory.LinkChange {
				return []graphhistory.LinkChange{
					{Kind: graphhistory.ChangeAdded, At: soon(f), Link: storedOn(web0(f), setRef(f), "owns", graphhistory.SenseInverse)},
					{Kind: graphhistory.ChangeRemoved, At: soon(f), Link: storedOn(web0(f), nodeRef(f), "runs_on", graphhistory.SenseForward)},
				}
			}),
			call: askDiff(DiffRequest{Up: 1, Down: 1, Relationships: []string{"owns"}}), code: internalFault,
		},
		{
			name:   "a difference of a resource the caller may not read",
			answer: diffAnswer(modifiedAt(outsideRef, soon, 0), noLinkChanges), call: askDiff(walk), code: internalFault,
		},
		{
			name:   "a difference of a resource of another environment",
			answer: diffAnswer(modifiedAt(elsewhereRef, soon, 0), noLinkChanges), call: askDiff(walk), code: internalFault,
		},
		{
			name: "a difference that is of no kind",
			answer: diffAnswer(func(f *fixture) []graphhistory.NodeChange {
				return []graphhistory.NodeChange{{Kind: "renamed", At: soon(f), Ref: web0(f)}}
			}, noLinkChanges),
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a relationship that is modified",
			answer: func(f *fixture, l *liar) {
				diffAnswer(noNodeChanges, linkChange(graphhistory.ChangeModified, storedOn(web0(f), setRef(f), "owns", graphhistory.SenseInverse), 0))(f, l)
			},
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a relationship that keys made",
			answer: func(f *fixture, l *liar) {
				link := storedOn(web0(f), setRef(f), "owns", graphhistory.SenseInverse)
				link.Via = &graphhistory.LinkVia{Kind: "id", Rule: "rule", Strength: graphhistory.KeyStrong}
				diffAnswer(noNodeChanges, linkChange(graphhistory.ChangeAdded, link, 0))(f, l)
			},
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a relationship that is within what was asked",
			answer: func(f *fixture, l *liar) {
				diffAnswer(noNodeChanges, linkChange(graphhistory.ChangeRemoved, storedOn(web0(f), setRef(f), "owns", graphhistory.SenseInverse), 0))(f, l)
			},
			call: askDiff(DiffRequest{Up: 1, Relationships: []string{"owns"}}), code: showsAnswer,
		},
		{
			name: "more differences than a diff holds",
			answer: diffAnswer(func(f *fixture) []graphhistory.NodeChange {
				changes := make([]graphhistory.NodeChange, MaxChangeEntries+1)
				for i := range changes {
					changes[i] = graphhistory.NodeChange{Kind: graphhistory.ChangeModified, At: soon(f), Ref: web0(f)}
				}
				return changes
			}, noLinkChanges),
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a diff that counts the links that keys could have made",
			answer: func(_ *fixture, l *liar) {
				l.diff = func(graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
					return graphhistory.DiffResult{LinkCuts: []graphhistory.LinkCut{{Rule: "rule", Count: 1}}}, nil
				}
			},
			call: askDiff(walk), code: internalFault,
		},
		{
			name: "a diff that names a population the caller may not read in its coverage",
			answer: func(f *fixture, l *liar) {
				l.diff = func(graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
					return graphhistory.DiffResult{Coverage: unobserved(secretsPopulation(f))}, nil
				}
			},
			call: askDiff(walk), code: internalFault,
		},
	}
}

func findByLies() []lie {
	byLabels := FindRequest{Labels: map[string]string{"rev": "1"}}
	return []lie{
		{name: "a find by labels that answers what was asked", answer: foundAnswer(liveMatch("web-1")), call: askFindBy(byLabels), code: showsAnswer},
		{
			name: "a find by labels of a type that answers a resource of another",
			answer: foundAnswer(func(f *fixture) graphhistory.Match {
				return graphhistory.Match{Ref: nodeRef(f), State: graphhistory.NodeLive}
			}),
			call: askFindBy(FindRequest{Type: "pods", Labels: map[string]string{"rev": "1"}}), code: internalFault,
		},
		{
			name:   "a find by a name that answers a resource with another name",
			answer: foundAnswer(liveMatch("web-0")), call: askFindBy(FindRequest{Name: "web-1"}), code: internalFault,
		},
		{
			name:   "a find by a name that answers a resource with the name",
			answer: foundAnswer(liveMatch("web-1")), call: askFindBy(FindRequest{Name: "web-1"}), code: showsAnswer,
		},
		{
			name:   "a find by a prefix and a name that answers a name that does not begin with the prefix",
			answer: foundAnswer(liveMatch("web-1")), call: askFindBy(FindRequest{Name: "web-1", Prefix: "db-"}), code: internalFault,
		},
		{
			name: "a find by labels that answers a resource the caller may not read",
			answer: foundAnswer(func(f *fixture) graphhistory.Match {
				return graphhistory.Match{Ref: outsideRef(f), State: graphhistory.NodeLive}
			}),
			call: askFindBy(byLabels), code: internalFault,
		},
		{
			name: "a find by labels that answers a resource of another environment",
			answer: foundAnswer(func(f *fixture) graphhistory.Match {
				return graphhistory.Match{Ref: elsewhereRef(f), State: graphhistory.NodeLive}
			}),
			call: askFindBy(byLabels), code: internalFault,
		},
		{
			name: "a find by labels that answers more resources than a page holds",
			answer: func(f *fixture, l *liar) {
				l.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
					matches := make([]graphhistory.Match, query.Limit+1)
					for i := range matches {
						matches[i] = liveMatch("web-1")(f)
					}
					return graphhistory.FindResult{Matches: matches}, nil
				}
			},
			call: askFindBy(byLabels), code: internalFault,
		},
		{
			name: "a find by labels that answers a name that has no removal and says it was removed",
			answer: foundAnswer(func(f *fixture) graphhistory.Match {
				return graphhistory.Match{Ref: podOf(f, "web-1"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)}
			}),
			call: askFindBy(byLabels), code: internalFault,
		},
		{
			name: "a find by labels that names a population the caller may not read in its coverage",
			answer: func(f *fixture, l *liar) {
				l.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
					return graphhistory.FindResult{Coverage: unobserved(secretsPopulation(f))}, nil
				}
			},
			call: askFindBy(byLabels), code: internalFault,
		},
		{
			name: "a find by labels that gives back the cursor it was asked from",
			answer: func(f *fixture, l *liar) {
				l.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
					return graphhistory.FindResult{Matches: matchesOf(f, []func(*fixture) graphhistory.Match{liveMatch("web-1")}), Next: "next-page"}, nil
				}
			},
			call: func(f *fixture) error {
				request := FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1}
				page, err := f.hub.Find(f.ctx, f.principal, request)
				if err != nil {
					return err
				}
				request.Cursor = page.Next
				_, err = f.hub.Find(f.ctx, f.principal, request)
				return err
			},
			code: internalFault,
		},
		{
			name: "a find by labels that gives a cursor longer than the history gives",
			answer: func(_ *fixture, l *liar) {
				l.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
					return graphhistory.FindResult{Next: strings.Repeat("x", graphhistory.MaxCursorBytes+1)}, nil
				}
			},
			call: askFindBy(byLabels), code: internalFault,
		},
	}
}
