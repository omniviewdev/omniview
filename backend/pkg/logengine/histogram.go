package logengine

import "time"

// Counts is how many lines there are of each level, by [severity.Severity.Rank]. The first count is of the lines that have none.
type Counts [7]int

// Histogram is how many of the lines of a log were written in each step of a time.
type Histogram struct {
	// From is the start of the first step, and a multiple of Step. Both are in microseconds, From since the Unix epoch.
	From, Step int64
	// Steps go from the oldest to the newest of the lines, and are none when no line has a time.
	Steps []Counts
}

// Histogram counts the lines held from the number on by when they were written, in the shortest steps of a round length of which the given number, at least one, is enough. The
// lines of the sources with the ids are left out, and so are those without a time.
func (l *Log) Histogram(from uint64, without []string, steps int) (Histogram, error) {
	l.mu.Lock()
	if l.refused != nil {
		l.mu.Unlock()
		return Histogram{}, l.refused
	}
	blocks := make([]block, 0, len(l.blocks))
	for _, held := range l.blocks[min(l.blockOfLocked(from), len(l.blocks)):] {
		blocks = append(blocks, *held)
	}
	hidden := make([]bool, l.numbered+1) // By the number of a source.
	for _, id := range without {
		if s := l.byID[id]; s != nil {
			hidden[s.Number] = true
		}
	}
	l.mu.Unlock()

	first, last := int64(0), int64(0)
	for i := range blocks {
		blocks[i].eachTime(from, hidden, func(written int64, _ uint8) {
			if first == 0 {
				first, last = written, written
			}
			first, last = min(first, written), max(last, written)
		})
	}
	if first == 0 {
		return Histogram{From: 0, Step: 0, Steps: nil}, nil
	}
	step := stepOf(first, last, steps)
	out := Histogram{From: floor(first, step) * step, Step: step, Steps: make([]Counts, floor(last, step)-floor(first, step)+1)}
	for i := range blocks {
		blocks[i].eachTime(from, hidden, func(written int64, level uint8) {
			out.Steps[(written-out.From)/step][level]++
		})
	}
	return out, nil
}

// eachTime gives the time and the level of each line from the number on that has a time and whose source is not hidden.
func (b *block) eachTime(from uint64, hidden []bool, each func(written int64, level uint8)) {
	for at := b.offset(from); at < b.len(); at++ {
		if b.times[at] != 0 && b.flags[at]&FlagJoined == 0 && !hidden[b.sources[at]] {
			each(b.times[at], b.levels[at])
		}
	}
}

// stepOf is the shortest round step of which so many reach from the first time to the last.
func stepOf(first, last int64, steps int) int64 {
	const day = 24 * time.Hour
	enough := func(step int64) bool { return floor(last, step)-floor(first, step) < int64(steps) }
	for _, round := range [...]time.Duration{
		100 * time.Millisecond, 200 * time.Millisecond, 500 * time.Millisecond,
		time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
		time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
		time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, day, 2 * day, 7 * day, 30 * day, 90 * day,
	} {
		if step := round.Microseconds(); enough(step) {
			return step
		}
	}
	// A log of years, or one with a line whose time is wrong.
	const year = 365 * 24 * int64(time.Hour/time.Microsecond)
	step := year
	for !enough(step) {
		step *= 2
	}
	return step
}

// floor is how many whole steps lie before the time, which is negative for one before the epoch.
func floor(at, step int64) int64 {
	n := at / step
	if at%step < 0 {
		n--
	}
	return n
}
