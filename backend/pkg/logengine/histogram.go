package logengine

import "errors"

// MaxSteps is the most steps of a [Log.Histogram].
const MaxSteps = 2000

// ErrRange is the answer to a histogram of no time, of steps of none, or of more than [MaxSteps].
var ErrRange = errors.New("the histogram has no steps or too many")

// Counts is how many lines there are of each level, by [severity.Severity.Rank]. The first count is of the lines that have none.
type Counts [7]int

// Histogram counts the lines held that were written from from up to to, in steps of step, all in microseconds. The last step is cut at to. Lines without a time are in none.
func (l *Log) Histogram(from, to, step int64) ([]Counts, error) {
	span := to - from
	// A span that is out of the range of an int64 is negative.
	if step <= 0 || to <= from || span <= 0 || (span-1)/step >= MaxSteps {
		return nil, ErrRange
	}
	l.mu.Lock()
	if l.refused != nil {
		l.mu.Unlock()
		return nil, l.refused
	}
	blocks := make([]block, len(l.blocks))
	for i, held := range l.blocks {
		blocks[i] = *held
	}
	l.mu.Unlock()

	steps := make([]Counts, (span-1)/step+1)
	for i := range blocks {
		part := &blocks[i]
		for at, written := range part.times {
			if written >= from && written < to && written != 0 && part.flags[at]&FlagJoined == 0 {
				steps[(written-from)/step][part.levels[at]]++
			}
		}
	}
	return steps, nil
}
