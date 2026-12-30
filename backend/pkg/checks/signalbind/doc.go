// Package signalbind answers what the checks of an engine read of the signals of a subject: it is the engine's
// checks.Bindings over the signals hub.
//
// The engine asks for one binding of one subject while it evaluates, and is answered from memory. What is in memory is
// read in rounds, by one goroutine that runs only while a check that is on reads a signal: a round plans its reads from
// what Engine.Reads says of each connection and from the objects of the adapter as they are, reads them in batches under
// a budget, and has the checks judge their objects again. Nothing is read that a check does not ask for, and the hub is
// asked as the host.
//
// What is not known for certain is a reason and never a value: a read that is old, partial or cut, a sample that is
// behind, a window with gaps. The words of a provider are kept nowhere.
package signalbind
