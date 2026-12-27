package problemsource

// Flush rebuilds what was told to have changed now, without the wait for more.
func Flush(s *Source) { s.flush() }
