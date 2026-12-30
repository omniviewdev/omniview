//go:build race

package checks_test

// paritySeeds is how many seeds the long parity runs. The detector makes each about eleven times slower, and looks for a
// race that a few seeds of the same size reach: the many are for differences of what is found.
const paritySeeds = 8
