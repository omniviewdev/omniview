package query

import (
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// maxShown bounds the rows that one open list is remembered to have had. Past it a row that came later can still go
// under a cause that arrives.
const maxShown = 10_000

// Shown is what one open list has had as rows of their own since it was first asked for. A link that is made after a row
// was listed does not move it.
type Shown struct {
	mu   sync.Mutex
	rows map[shownRow]struct{}
}

type shownRow struct {
	source problems.Source
	key    string
}

func (s *Shown) has(r *problems.Record) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, held := s.rows[shownRow{r.Source, r.Key}]
	return held
}

// forget drops the rows of problems that are gone, once there is no room left: they are on no screen.
func (s *Shown) forget(records []*problems.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rows) < maxShown {
		return
	}
	held := make(map[shownRow]struct{}, len(s.rows))
	for _, record := range records {
		row := shownRow{record.Source, record.Key}
		if _, ok := s.rows[row]; ok {
			held[row] = struct{}{}
		}
	}
	s.rows = held
}

func (s *Shown) add(r *problems.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rows) >= maxShown {
		return
	}
	if s.rows == nil {
		s.rows = map[shownRow]struct{}{}
	}
	s.rows[shownRow{r.Source, r.Key}] = struct{}{}
}
