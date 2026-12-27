package graphhistory

// A neighbourhood that holds more than it may shares the room between the kinds, so that a kind with few resources does not vanish behind one with many: a kind that fits its even share is kept whole,
// and what it leaves is shared again between the others; what does not divide goes to the first kinds, one each. The first resources of each kind are kept, in the order of the list. It holds wherever
// a walk cuts: [ShareFarEnds] where it follows a resource and where it takes a level, and [ShareNodes] in the answer. [CutExtra] cuts the links.

type farKind struct {
	environment Environment
	typ         string
	up          bool
}

// ShareFarEnds keeps the steps to `room` of the resources at their far ends, shared between the types of those. The steps are in the order of the far ends, and all the steps to one that is kept are.
// Steps to no more far ends than that are returned as they are.
func ShareFarEnds[T any](steps []T, room int, far func(T) Ref) []T {
	if len(steps) <= room {
		return steps
	}
	var ends []Ref
	for _, step := range steps {
		if ref := far(step); len(ends) == 0 || ends[len(ends)-1] != ref {
			ends = append(ends, ref)
		}
	}
	if len(ends) <= room {
		return steps
	}
	keep := make(map[Ref]bool, room)
	for _, ref := range shareRoom(ends, room, func(ref Ref) farKind { return farKind{environment: ref.Environment, typ: ref.Type, up: false} }) {
		keep[ref] = true
	}
	kept := make([]T, 0, len(steps))
	for _, step := range steps {
		if keep[far(step)] {
			kept = append(kept, step)
		}
	}
	return kept
}

// ShareNodes keeps `room` of the nodes of an answer, which are in the order of their distance from the root: the nearest level that does not fit is shared between the types of its two directions, and
// nothing further out is kept. at gives the resource of a node and its signed distance, below zero for one that the walk up reached.
func ShareNodes[T any](nodes []T, room int, at func(T) (Ref, int)) []T {
	if len(nodes) <= room {
		return nodes
	}
	distance := func(node T) int {
		_, depth := at(node)
		return max(depth, -depth)
	}
	last, from, to := distance(nodes[room]), room, room
	for from > 0 && distance(nodes[from-1]) == last {
		from--
	}
	for to < len(nodes) && distance(nodes[to]) == last {
		to++
	}
	shared := shareRoom(nodes[from:to], room-from, func(node T) farKind {
		ref, depth := at(node)
		return farKind{environment: ref.Environment, typ: ref.Type, up: depth < 0}
	})
	return append(nodes[:from:from], shared...)
}

// CutExtra keeps `room` of the links of an answer, in their order. A link that is the first by which a sweep of the walk reached a resource is needed, and is kept before any that is not, so that no
// resource of the answer stands without a link.
func CutExtra[T any](links []T, room int, needed func(T) bool) []T {
	for _, link := range links {
		if needed(link) {
			room--
		}
	}
	kept := make([]T, 0, len(links))
	for _, link := range links {
		switch {
		case needed(link):
			kept = append(kept, link)
		case room > 0:
			kept = append(kept, link)
			room--
		}
	}
	return kept
}

func shareRoom[T any](ordered []T, room int, kind func(T) farKind) []T {
	if len(ordered) <= room {
		return ordered
	}
	if room <= 0 {
		return nil
	}
	share := sharesOf(ordered, room, kind)
	kept := make([]T, 0, room)
	for _, item := range ordered {
		if of := kind(item); share[of] > 0 {
			share[of]--
			kept = append(kept, item)
		}
	}
	return kept
}

// sharesOf says how many of each kind of a list that does not fit are kept.
func sharesOf[T any](ordered []T, room int, kind func(T) farKind) map[farKind]int {
	left := make(map[farKind]int)
	var open []farKind
	for _, item := range ordered {
		of := kind(item)
		if left[of] == 0 {
			open = append(open, of)
		}
		left[of]++
	}
	share := make(map[farKind]int, len(open))
	for {
		each, over := room/len(open), room%len(open)
		var larger []farKind
		for _, of := range open {
			if left[of] <= each {
				share[of] = left[of]
				room -= left[of]
			} else {
				larger = append(larger, of)
			}
		}
		if len(larger) < len(open) {
			open = larger
			continue
		}
		for i, of := range open {
			share[of] = each
			if i < over {
				share[of]++
			}
		}
		return share
	}
}
