package graphhistory

// ShareRoom keeps `room` of the items of an ordered list, sharing the room between their kinds, so that a kind with few items does not vanish behind one with many. A kind that fits its even share is
// kept whole, and what it leaves is shared again between the others; what does not divide goes to the first kinds, one each. The first items of each kind are kept, in the order of the list. A list
// that fits is returned as it is.
//
// The cut of a neighbourhood follows it wherever it cuts: the steps followed from one resource, the resources that one sweep takes at a level (both by the type at the far end), and the resources of
// the answer, where the nearest level that does not fit is shared by direction and type and nothing further out is kept.
func ShareRoom[T any, K comparable](ordered []T, room int, kind func(T) K) []T {
	if len(ordered) <= room {
		return ordered
	}
	if room <= 0 {
		return ordered[:0]
	}
	share := sharesOf(ordered, room, kind)
	kept := make([]T, 0, len(ordered))
	for _, item := range ordered {
		if of := kind(item); share[of] > 0 {
			share[of]--
			kept = append(kept, item)
		}
	}
	return kept
}

// sharesOf says how many of each kind of a list that does not fit are kept.
func sharesOf[T any, K comparable](ordered []T, room int, kind func(T) K) map[K]int {
	left := make(map[K]int)
	var open []K
	for _, item := range ordered {
		of := kind(item)
		if left[of] == 0 {
			open = append(open, of)
		}
		left[of]++
	}
	share := make(map[K]int, len(open))
	for {
		each, over := room/len(open), room%len(open)
		var larger []K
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
