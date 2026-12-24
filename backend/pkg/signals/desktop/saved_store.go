package desktop

import hub "github.com/omniviewdev/omniview/backend/pkg/signals"

// Documents keeps named documents: the host's settings store (internal/settings/store).
type Documents interface {
	LoadSignalDocument(name string, limit int) ([]byte, error)
	SaveSignalDocument(name string, document []byte) error
}

// SavedStore is the hub's store of saved routes over the documents.
func SavedStore(documents Documents) hub.SavedStore { return savedStore{documents} }

type savedStore struct{ documents Documents }

func (s savedStore) Load(name string, limit int) ([]byte, error) {
	return s.documents.LoadSignalDocument(name, limit)
}

func (s savedStore) Save(name string, document []byte) error {
	return s.documents.SaveSignalDocument(name, document)
}
